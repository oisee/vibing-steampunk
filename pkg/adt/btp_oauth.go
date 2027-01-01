package adt

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// ServiceKey is the part of a BTP ABAP Environment service key that a logon
// needs: the system and its OAuth client.
type ServiceKey struct {
	URL string `json:"url"`
	UAA struct {
		URL          string `json:"url"`
		ClientID     string `json:"clientid"`
		ClientSecret string `json:"clientsecret"`
	} `json:"uaa"`
	ABAP struct {
		SAPClient string `json:"sapClient"`
	} `json:"abap"`
}

// ReadServiceKey reads a service key file downloaded from the BTP cockpit.
func ReadServiceKey(path string) (*ServiceKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading service key: %w", err)
	}
	var key ServiceKey
	if json.Unmarshal(data, &key) != nil {
		// The parser's own message can quote the content, which is a secret.
		return nil, fmt.Errorf("service key %s is not valid JSON", path)
	}
	if key.URL == "" || key.UAA.URL == "" || key.UAA.ClientID == "" || key.UAA.ClientSecret == "" {
		return nil, fmt.Errorf("service key %s needs url, uaa.url, uaa.clientid and uaa.clientsecret", path)
	}
	key.UAA.URL = strings.TrimSuffix(key.UAA.URL, "/")
	return &key, nil
}

// ServiceKeyLogon holds the token of a user who signed in through the
// browser, and renews it.
type ServiceKeyLogon struct {
	Key *ServiceKey
	// Open shows the logon page to the user.
	Open func(url string) error

	mu      sync.Mutex
	access  string
	refresh string
	expires time.Time
}

// Token returns a valid access token: the one it has, else a refreshed one,
// else a new one from a logon in the browser.
func (l *ServiceKeyLogon) Token(ctx context.Context) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.access != "" && time.Until(l.expires) > time.Minute {
		return l.access, nil
	}
	if l.refresh != "" {
		err := l.fetch(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {l.refresh}})
		if err == nil {
			return l.access, nil
		}
		var refused *tokenRefusedError
		if !errors.As(err, &refused) {
			return "", err // the server was not reached; a new logon would not help
		}
	}
	if err := l.login(ctx); err != nil {
		return "", fmt.Errorf("BTP logon: %w", err)
	}
	return l.access, nil
}

// login runs the authorization code flow with PKCE. The browser comes back to
// a listener that only this machine can reach.
func (l *ServiceKeyLogon) login(ctx context.Context) error {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		return err
	}
	redirect := "http://localhost:" + port + "/callback"
	state, verifier := rand.Text(), rand.Text()+rand.Text()
	challenge := sha256.Sum256([]byte(verifier))

	answers := make(chan url.Values, 1)
	server := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		// Any web page can call this port; only the logon started here knows the state.
		if r.URL.Path != "/callback" || q.Get("state") != state {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprintln(w, "vsp received the logon. You can close this window.")
		select {
		case answers <- q:
		default:
		}
	})}
	go func() { _ = server.Serve(listener) }()
	defer func() { _ = server.Shutdown(context.WithoutCancel(ctx)) }()

	if err := l.Open(l.Key.UAA.URL + "/oauth/authorize?" + url.Values{
		"response_type":         {"code"},
		"client_id":             {l.Key.UAA.ClientID},
		"redirect_uri":          {redirect},
		"state":                 {state},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
	}.Encode()); err != nil {
		return err
	}
	select {
	case q := <-answers:
		if q.Get("code") == "" {
			return fmt.Errorf("refused: %s %s", q.Get("error"), q.Get("error_description"))
		}
		return l.fetch(ctx, url.Values{
			"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "redirect_uri": {redirect},
			"client_id": {l.Key.UAA.ClientID}, "code_verifier": {verifier},
		})
	case <-ctx.Done():
		return fmt.Errorf("nobody signed in in time: %w", ctx.Err())
	}
}

// tokenRefusedError is an answer of the token endpoint that is not a token.
type tokenRefusedError struct {
	status int
	reason string
}

func (e *tokenRefusedError) Error() string {
	return fmt.Sprintf("the token endpoint answered %d %s", e.status, e.reason)
}

func (l *ServiceKeyLogon) fetch(ctx context.Context, form url.Values) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, l.Key.UAA.URL+"/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.SetBasicAuth(l.Key.UAA.ClientID, l.Key.UAA.ClientSecret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	var answer struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
		Error        string `json:"error"`
		Description  string `json:"error_description"`
	}
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&answer)
	if resp.StatusCode >= 500 {
		return fmt.Errorf("the token endpoint answered %d", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK || decodeErr != nil || answer.AccessToken == "" {
		return &tokenRefusedError{resp.StatusCode, strings.TrimSpace(answer.Error + " " + answer.Description)}
	}
	l.access = answer.AccessToken
	l.expires = time.Now().Add(time.Duration(answer.ExpiresIn) * time.Second)
	if answer.RefreshToken != "" {
		l.refresh = answer.RefreshToken
	}
	return nil
}

// WithBearerToken sends the token that f returns with every request to the
// SAP system.
func WithBearerToken(f func(ctx context.Context) (string, error)) Option {
	return func(c *Config) {
		c.BearerToken = f
	}
}

// bearerTransport adds the token to requests for the SAP host, and to no
// other host a redirect leads to.
type bearerTransport struct {
	base  http.RoundTripper
	sap   *url.URL
	token func(ctx context.Context) (string, error)
}

func (b *bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !keepsSAPCredentials(b.sap, req.URL) {
		return b.base.RoundTrip(req)
	}
	token, err := b.token(req.Context())
	if err != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, err
	}
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+token)
	return b.base.RoundTrip(req)
}
