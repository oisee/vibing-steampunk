package adt

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

// SAP cuts a line after 255 characters without an error, so a literal that
// cannot be broken must not be sent.
func TestRunQueryRefusesATokenSAPWouldCut(t *testing.T) {
	var posts atomic.Int32
	client := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
		}
		w.WriteHeader(http.StatusOK)
	})
	_, err := client.RunQuery(context.Background(), "SELECT a FROM t WHERE x = '"+strings.Repeat("a b ", 70)+"'", 10)
	if err == nil || !strings.Contains(err.Error(), "255 characters") {
		t.Fatalf("want a refusal that names the limit, got %v", err)
	}
	if posts.Load() != 0 {
		t.Errorf("the statement was sent %d times", posts.Load())
	}
	if _, err = client.RunQuery(context.Background(), "SELECT a FROM t WHERE x = '"+strings.Repeat("a", 240)+"'", 10); posts.Load() != 1 {
		t.Errorf("a literal within the limit was not sent: %v", err)
	}
}
