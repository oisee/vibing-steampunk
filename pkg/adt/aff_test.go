package adt

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestGetAFFSource(t *testing.T) {
	const source = `{"formatVersion":"1","header":{"description":"Demo"}}`
	client := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() == "/sap/bc/adt/numberranges/objects/%2Fdemo%2Fnr/source/main" {
			_, _ = io.WriteString(w, source)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	if got, err := client.GetAFFSource(context.Background(), "NROB", "/DEMO/NR"); err != nil || got != source {
		t.Errorf("got %q, %v", got, err)
	}
	if _, err := client.GetAFFSource(context.Background(), "APLO", "ZDEMO"); err == nil || !strings.Contains(err.Error(), "release does not have the type") {
		t.Errorf("a 404 must name both causes, got %v", err)
	}
}
