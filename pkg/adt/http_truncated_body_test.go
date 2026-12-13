package adt

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// truncatedErrorServer answers every non-discovery request with status and a
// body cut short of its Content-Length, so io.ReadAll fails mid-body.
func truncatedErrorServer(t *testing.T, status int) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-CSRF-Token", "TOKEN")
		if strings.Contains(r.URL.Path, "/discovery") {
			return
		}
		w.Header().Set("Content-Length", "1000")
		w.WriteHeader(status)
		_, _ = w.Write([]byte("<exc:exception"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		hijackClose(t, w)
	}))
}

// A GET whose 404 arrives truncated is inconclusive, not not-found: the
// DeployFromFile existence probe would otherwise take the create path on a
// half-read answer.
func TestTruncatedGET404IsNotNotFound(t *testing.T) {
	srv := truncatedErrorServer(t, http.StatusNotFound)
	defer srv.Close()
	cfg := NewConfig(srv.URL, "TESTUSER", "secret")
	tr := NewTransport(cfg)
	_, err := tr.Request(context.Background(), "/sap/bc/adt/programs/programs/zdemo_report", &RequestOptions{Method: http.MethodGet})
	if err == nil {
		t.Fatal("want an error for a truncated body")
	}
	if IsNotFoundError(err) {
		t.Fatalf("truncated 404 on a GET read as not-found: %v", err)
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		t.Fatalf("truncated GET error became an APIError: %v", err)
	}
}

// A PUT whose error answer arrives truncated stays the server's refusal, so it
// is never taken for a dropped answer to a write that may have landed.
func TestTruncatedPUTErrorStaysAPIError(t *testing.T) {
	srv := truncatedErrorServer(t, http.StatusNotFound)
	defer srv.Close()
	cfg := NewConfig(srv.URL, "TESTUSER", "secret")
	tr := NewTransport(cfg)
	_, err := tr.Request(context.Background(), "/sap/bc/adt/programs/programs/zdemo_report/source/main", &RequestOptions{Method: http.MethodPut, Body: []byte("x")})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusNotFound {
		t.Fatalf("err = %v, want an APIError with 404", err)
	}
	var sentErr *sourcePUTSentError
	if errors.As(err, &sentErr) {
		t.Fatalf("a refused PUT was marked as sent: %v", err)
	}
}
