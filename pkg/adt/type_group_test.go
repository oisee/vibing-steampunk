package adt

import (
	"context"
	"io"
	"net/http"
	"testing"
)

func TestGetTypeGroup(t *testing.T) {
	const source = "type-pool ABAP .\ntypes:\n  ABAP_BOOL type C length 1.\n"
	client := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/sap/bc/adt/ddic/typegroups/abap/source/main" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, source)
	})

	got, err := client.GetTypeGroup(context.Background(), "ABAP")
	if err != nil || got != source {
		t.Errorf("GetTypeGroup = %q, %v", got, err)
	}
	if _, err := client.GetTypeGroup(context.Background(), "ZNONE"); !IsNotFoundError(err) {
		t.Errorf("a missing type group must stay a 404, got %v", err)
	}
}
