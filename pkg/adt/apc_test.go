package adt

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// A missing APC application is created as an SAPC object in the sapc
// collection, its definition written under the lock, then activated.
func TestUpsertAPCApplicationCreatesWritesActivates(t *testing.T) {
	var mu sync.Mutex
	var created, written string
	route := func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/sap/bc/adt/uc_object_type_group/sapc/zdemo_apc":
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodPost && r.URL.Path == "/sap/bc/adt/uc_object_type_group/sapc":
			mu.Lock()
			created = string(body)
			mu.Unlock()
		case r.Method == http.MethodPost && r.URL.Query().Get("_action") == "LOCK":
			w.Header().Set("Content-Type", "application/vnd.sap.as+xml")
			_, _ = io.WriteString(w, testLockXML)
		case r.Method == http.MethodPut:
			mu.Lock()
			written = r.URL.Path + " " + string(body)
			mu.Unlock()
		default:
			w.WriteHeader(http.StatusOK)
		}
	}
	rec := &adtRecorder{}
	client := newStubbedClient(t, rec, route)
	_ = client.UpsertAPCApplication(context.Background(), "zdemo_apc", "Demo", "$TMP", "<asx:abap>DEF</asx:abap>")

	if !strings.Contains(created, `adtcore:type="SAPC"`) || !strings.Contains(created, `adtcore:name="ZDEMO_APC"`) ||
		!strings.Contains(created, `adtcore:name="$TMP"`) {
		t.Errorf("created with %s", created)
	}
	if written != "/sap/bc/adt/uc_object_type_group/sapc/zdemo_apc/source/main <asx:abap>DEF</asx:abap>" {
		t.Errorf("wrote %q", written)
	}
	activated := false
	for _, c := range rec.calls {
		if c.method == http.MethodPost && strings.HasSuffix(c.path, "/activation") {
			activated = true
		}
	}
	if !activated {
		t.Errorf("no activation; calls: %v", rec.calls)
	}
}

// With an allowlist, an existing APC application is written where it is, so
// its own package is checked: one outside the allowlist, or one that cannot be
// read, is refused before the LOCK.
func TestUpsertAPCApplicationChecksTheExistingObjectsPackage(t *testing.T) {
	for name, meta := range map[string]string{
		"outside":    `<blue:blueSource xmlns:blue="http://www.sap.com/wbobj/blue" xmlns:adtcore="http://www.sap.com/adt/core" adtcore:name="ZDEMO_APC"><adtcore:packageRef adtcore:name="ZFOREIGN"/></blue:blueSource>`,
		"unreadable": `<blue:blueSource xmlns:blue="http://www.sap.com/wbobj/blue" xmlns:adtcore="http://www.sap.com/adt/core" adtcore:name="ZDEMO_APC"/>`,
	} {
		t.Run(name, func(t *testing.T) {
			route := func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == "/sap/bc/adt/uc_object_type_group/sapc/zdemo_apc" {
					_, _ = io.WriteString(w, meta)
					return
				}
				w.WriteHeader(http.StatusOK)
			}
			rec := &adtRecorder{}
			client := newStubbedClient(t, rec, route)
			client.config.Safety.AllowedPackages = []string{"$TMP"}
			if err := client.UpsertAPCApplication(context.Background(), "zdemo_apc", "Demo", "$TMP", "<asx:abap>DEF</asx:abap>"); err == nil {
				t.Fatal("write into an existing object outside the allowlist was not refused")
			}
			for _, c := range rec.calls {
				if c.method != http.MethodGet && c.method != http.MethodHead {
					t.Errorf("sent %s %s after the refusal", c.method, c.path)
				}
			}
		})
	}
}

// The package is read again under the lock: an object that moved out of the
// allowlist between the first check and the LOCK is not written.
func TestUpsertAPCApplicationRechecksThePackageUnderTheLock(t *testing.T) {
	meta := func(pkg string) string {
		return `<blue:blueSource xmlns:blue="http://www.sap.com/wbobj/blue" xmlns:adtcore="http://www.sap.com/adt/core" adtcore:name="ZDEMO_APC"><adtcore:packageRef adtcore:name="` + pkg + `"/></blue:blueSource>`
	}
	var mu sync.Mutex
	gets, puts := 0, 0
	route := func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/sap/bc/adt/uc_object_type_group/sapc/zdemo_apc":
			gets++
			if gets == 1 {
				_, _ = io.WriteString(w, meta("$TMP"))
			} else {
				_, _ = io.WriteString(w, meta("ZFOREIGN"))
			}
		case r.Method == http.MethodPost && r.URL.Query().Get("_action") == "LOCK":
			w.Header().Set("Content-Type", "application/vnd.sap.as+xml")
			_, _ = io.WriteString(w, testLockXML)
		case r.Method == http.MethodPut:
			puts++
		default:
			w.WriteHeader(http.StatusOK)
		}
	}
	rec := &adtRecorder{}
	client := newStubbedClient(t, rec, route)
	client.config.Safety.AllowedPackages = []string{"$TMP"}
	if err := client.UpsertAPCApplication(context.Background(), "zdemo_apc", "Demo", "$TMP", "<asx:abap>DEF</asx:abap>"); err == nil {
		t.Fatal("a write after the object moved out of the allowlist was not refused")
	}
	mu.Lock()
	defer mu.Unlock()
	if gets < 2 {
		t.Errorf("package read %d times, want a second read under the lock", gets)
	}
	if puts != 0 {
		t.Errorf("%d PUTs after the refusal", puts)
	}
	unlocked := false
	for _, c := range rec.calls {
		if c.method == http.MethodPost && c.query.Get("_action") == "UNLOCK" {
			unlocked = true
		}
	}
	if !unlocked {
		t.Errorf("the lock was not released after the refusal; calls: %v", rec.calls)
	}
}
