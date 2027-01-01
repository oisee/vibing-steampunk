package adt

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

// The browser, the token endpoint and a SAP system that redirects to another
// host: one logon, a refresh when the token runs out, a new logon when the
// refresh is refused, and no token for the other host.
func TestServiceKeyLogon(t *testing.T) {
	var challenge, foreignAuth string
	var grants []string
	expiresIn, refuseRefresh := 30, false
	uaa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, secret, _ := r.BasicAuth()
		grant := r.FormValue("grant_type")
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		badCode := grant == "authorization_code" && (r.FormValue("code") != "c1" || base64.RawURLEncoding.EncodeToString(sum[:]) != challenge)
		badRefresh := grant == "refresh_token" && (refuseRefresh || r.FormValue("refresh_token") != "r1")
		if r.URL.Path != "/oauth/token" || id != "demo-client" || secret != "unused" || badCode || badRefresh {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = fmt.Fprint(w, `{"error":"invalid_grant"}`)
			return
		}
		grants = append(grants, grant)
		_, _ = fmt.Fprintf(w, `{"access_token":"t%d","refresh_token":"r1","expires_in":%d}`, len(grants), expiresIn)
	}))
	defer uaa.Close()
	foreign := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { foreignAuth = r.Header.Get("Authorization") }))
	defer foreign.Close()
	foreignURL, _ := url.Parse(foreign.URL)
	var sapAuth string
	sap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sapAuth = r.Header.Get("Authorization")
		if r.URL.Path == "/away" {
			http.Redirect(w, r, "http://localhost:"+foreignURL.Port()+"/", http.StatusFound)
		}
	}))
	defer sap.Close()

	path := filepath.Join(t.TempDir(), "key.json")
	key := fmt.Sprintf(`{"url":%q,"uaa":{"url":%q,"clientid":"demo-client","clientsecret":"unused"}}`, sap.URL, uaa.URL+"/")
	if err := os.WriteFile(path, []byte(key), 0o600); err != nil {
		t.Fatal(err)
	}
	k, err := ReadServiceKey(path)
	if err != nil {
		t.Fatal(err)
	}
	logon := &ServiceKeyLogon{Key: k, Open: func(page string) error {
		u, _ := url.Parse(page)
		q := u.Query()
		challenge = q.Get("code_challenge")
		for state, want := range map[string]int{"forged": http.StatusNotFound, q.Get("state"): http.StatusOK} {
			resp, err := http.Get(q.Get("redirect_uri") + "?code=c1&state=" + url.QueryEscape(state))
			if err != nil {
				return err
			}
			_ = resp.Body.Close()
			if resp.StatusCode != want {
				t.Errorf("callback with state %q: %d, want %d", state, resp.StatusCode, want)
			}
		}
		return nil
	}}
	client := NewConfig(sap.URL, "", "", WithBearerToken(logon.Token)).NewHTTPClient()
	get := func(path, want string) {
		t.Helper()
		resp, err := client.Get(sap.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if sapAuth != want {
			t.Errorf("SAP got %q, want %q", sapAuth, want)
		}
	}

	get("/", "Bearer t1") // expires within the minute, so the next call refreshes
	expiresIn = 3600
	get("/", "Bearer t2")
	get("/away", "Bearer t2")
	if foreignAuth != "" {
		t.Errorf("another host got %q", foreignAuth)
	}
	logon.expires, refuseRefresh = logon.expires.AddDate(-1, 0, 0), true
	get("/", "Bearer t3")
	if got, want := fmt.Sprint(grants), "[authorization_code refresh_token authorization_code]"; got != want {
		t.Errorf("grants %s, want %s", got, want)
	}

	logon.Open = func(string) error { return nil }
	logon.expires = logon.expires.AddDate(-1, 0, 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := logon.Token(ctx); err == nil {
		t.Error("want an error when nobody signs in")
	}
}

func TestReadServiceKeyNeedsTheOAuthClient(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key.json")
	for _, content := range []string{`{"url":"https://sap.example.com"}`, `not json`} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadServiceKey(path); err == nil {
			t.Errorf("%s: want an error", content)
		}
	}
}
