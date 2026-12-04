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
