package adt

import (
	"context"
	"io"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

func TestRetryAfter(t *testing.T) {
	const path = "/sap/bc/adt/programs/programs/zdemo"
	for _, tc := range []struct {
		name, method, header string
		status               int
		deadline             time.Duration
		wantCalls            int
		wantWait             time.Duration
	}{
		{"429 on a read", http.MethodGet, "7", 429, 0, 2, 7 * time.Second},
		{"429 on a write", http.MethodPost, "7", 429, 0, 2, 7 * time.Second},
		{"503 on a read", http.MethodGet, "7", 503, 0, 2, 7 * time.Second},
		{"503 on a write may have run", http.MethodPost, "7", 503, 0, 1, 0},
		{"HTTP date", http.MethodGet, "Sat, 01 Jan 2000 00:00:09 GMT", 429, 0, 2, 9 * time.Second}, // a synctest bubble starts at 2000-01-01
		{"no header", http.MethodGet, "", 429, 0, 1, 0},
		{"longer than a minute", http.MethodGet, "61", 429, 0, 1, 0},
		{"past the call deadline", http.MethodGet, "7", 429, 5 * time.Second, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var bodies []string
				c := newInMemoryClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("X-CSRF-Token", "token")
					if r.URL.Path != path {
						return
					}
					var body []byte
					if r.Body != nil {
						body, _ = io.ReadAll(r.Body)
					}
					bodies = append(bodies, string(body))
					if len(bodies) == 1 {
						if tc.header != "" {
							w.Header().Set("Retry-After", tc.header)
						}
						w.WriteHeader(tc.status)
					}
				}))
				ctx := context.Background()
				if tc.deadline > 0 {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, tc.deadline)
					defer cancel()
				}
				opts := &RequestOptions{Method: tc.method}
				if tc.method == http.MethodPost {
					opts.Body = []byte("payload")
				}

				start := time.Now()
				_, err := c.transport.Request(ctx, path, opts)
				if (err == nil) != (tc.wantCalls == 2) {
					t.Errorf("err = %v", err)
				}
				if len(bodies) != tc.wantCalls {
					t.Fatalf("sent %d times, want %d", len(bodies), tc.wantCalls)
				}
				if waited := time.Since(start); waited != tc.wantWait {
					t.Errorf("waited %v, want %v", waited, tc.wantWait)
				}
				if tc.wantCalls == 2 && bodies[1] != string(opts.Body) {
					t.Errorf("second body = %q, want %q", bodies[1], opts.Body)
				}
			})
		})
	}
}
