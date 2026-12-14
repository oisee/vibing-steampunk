package adt

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// sourceWriteServer fakes the WriteClass chain. Its PUT reads the body and
// drops the connection without an answer, so the client cannot tell whether
// the write landed. The GET of the source answers with what the PUT saved,
// CRLF-terminated the way SAP does, or with something else when mismatch is set.
type sourceWriteServer struct {
	mu          sync.Mutex
	mismatch    bool
	csrfFirst   bool // answer the first PUT with 403, so the retry carries the write
	dropCSRF    bool // drop the connection on the CSRF probe
	saved       string
	puts        int
	readBacks   int
	statelessRB int // read-backs sent outside the lock's stateful session
	activations int
}

func (s *sourceWriteServer) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		switch {
		case strings.Contains(r.URL.Path, "/discovery"):
			if s.dropCSRF {
				hijackClose(t, w)
				return
			}
			w.Header().Set("X-CSRF-Token", "TOKEN")
		case strings.Contains(r.URL.Path, "/checkruns"):
			_, _ = w.Write([]byte(`<chkl:messages xmlns:chkl="http://www.sap.com/adt/checklist"/>`))
		case r.URL.Query().Get("_action") == "LOCK":
			_, _ = w.Write([]byte(`<asx:abap xmlns:asx="http://www.sap.com/abapxml"><asx:values><DATA><LOCK_HANDLE>HANDLE-1</LOCK_HANDLE></DATA></asx:values></asx:abap>`))
		case strings.Contains(r.URL.Path, "/activation"):
			s.activations++
			_, _ = w.Write([]byte(`<chkl:messages xmlns:chkl="http://www.sap.com/abapxml/checklist"><chkl:properties checkExecuted="true" activationExecuted="true" generationExecuted="true"/></chkl:messages>`))
		case r.Method == http.MethodPut:
			s.puts++
			body, _ := io.ReadAll(r.Body)
			if s.csrfFirst && s.puts == 1 {
				w.Header().Set("X-CSRF-Token", "Required")
				w.WriteHeader(http.StatusForbidden)
				return
			}
			s.saved = string(body)
			hijackClose(t, w)
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/source/main"):
			s.readBacks++
			if r.Header.Get("X-sap-adt-sessiontype") != "stateful" {
				s.statelessRB++
			}
			if s.mismatch {
				_, _ = w.Write([]byte("different"))
				return
			}
			_, _ = w.Write([]byte(strings.ReplaceAll(s.saved, "\n", "\r\n")))
		}
	}
}

func hijackClose(t *testing.T, w http.ResponseWriter) {
	conn, _, err := w.(http.Hijacker).Hijack()
	if err != nil {
		t.Errorf("hijack: %v", err)
		return
	}
	_ = conn.Close()
}

const recoverySource = "CLASS zcl_demo DEFINITION. ENDCLASS.\n"

// (a) The PUT body was written and the connection dropped before an answer:
// the source is read back once in the lock's session, and only a match lets
// the workflow go on to activation. The write is never sent twice.
func TestWriteClassConfirmsDroppedPUTResponse(t *testing.T) {
	for _, tc := range []struct {
		name      string
		mismatch  bool
		csrfFirst bool
		wantPUTs  int
	}{
		{name: "match", wantPUTs: 1},
		{name: "mismatch", mismatch: true, wantPUTs: 1},
		// The CSRF-refresh retry carries the write: the retry path must mark
		// the PUT as sent just as the first attempt does.
		{name: "match on the CSRF retry", csrfFirst: true, wantPUTs: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &sourceWriteServer{mismatch: tc.mismatch, csrfFirst: tc.csrfFirst}
			srv := httptest.NewServer(fake.handler(t))
			defer srv.Close()
			cfg := NewConfig(srv.URL, "TESTUSER", "secret")
			client := NewClientWithTransport(cfg, NewTransport(cfg))
			result, err := client.WriteClass(context.Background(), "ZCL_DEMO", recoverySource, "")
			if err != nil {
				t.Fatal(err)
			}
			if fake.statelessRB != 0 {
				t.Fatal("the read-back left the lock's stateful session")
			}
			if fake.puts != tc.wantPUTs || fake.readBacks != 1 {
				t.Fatalf("PUTs = %d (want %d), read-backs = %d (want 1)", fake.puts, tc.wantPUTs, fake.readBacks)
			}
			if !tc.mismatch {
				if !result.Success || fake.activations != 1 || !strings.Contains(result.Message, sourceReadBackWarning) {
					t.Fatalf("result = %+v, activations = %d", result, fake.activations)
				}
			} else if result.Success || fake.activations != 0 || !strings.Contains(result.Message, "read-back source did not match") {
				t.Fatalf("result = %+v, activations = %d", result, fake.activations)
			}
		})
	}
}

// refusePUT fails a PUT in the client before a byte of it is written, the way
// a dial error or a proxy refusal does. Every other request passes through.
type refusePUT struct {
	base http.RoundTripper
	err  error
	mu   sync.Mutex
	puts int
}

func (r *refusePUT) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == http.MethodPut {
		r.mu.Lock()
		r.puts++
		r.mu.Unlock()
		return nil, r.err
	}
	return r.base.RoundTrip(req)
}

// (b) A failure before the PUT was written proves nothing about the source:
// there is no read-back, no activation, and the original error is reported.
// A source that already matches on the server would otherwise be "confirmed"
// by a write that never left the client.
func TestWriteClassNoReadBackWhenPUTWasNotWritten(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "dial error", err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}},
		{name: "refused before the write", err: errors.New("proxy refused the request")},
		{name: "unexpected EOF before the write", err: io.ErrUnexpectedEOF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &sourceWriteServer{saved: recoverySource}
			srv := httptest.NewServer(fake.handler(t))
			defer srv.Close()
			cfg := NewConfig(srv.URL, "TESTUSER", "secret")
			httpClient := cfg.NewHTTPClient()
			base := httpClient.Transport
			if base == nil {
				base = http.DefaultTransport
			}
			refuse := &refusePUT{base: base, err: tc.err}
			httpClient.Transport = refuse
			client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, httpClient))
			result, err := client.WriteClass(context.Background(), "ZCL_DEMO", recoverySource, "")
			if err != nil {
				t.Fatal(err)
			}
			if refuse.puts != 1 || fake.puts != 0 {
				t.Fatalf("PUT attempts = %d, PUTs at the server = %d; want 1 and 0", refuse.puts, fake.puts)
			}
			if fake.readBacks != 0 || fake.activations != 0 || result.Success {
				t.Fatalf("read-backs = %d, activations = %d, result = %+v", fake.readBacks, fake.activations, result)
			}
			if strings.Contains(result.Message, sourceReadBackWarning) || !strings.Contains(result.Message, "Failed to update source") {
				t.Fatalf("message = %q", result.Message)
			}
		})
	}
}

// (b) The CSRF probe in front of the PUT failing is not a sent PUT either.
func TestUpdateSourceNoReadBackWhenCSRFFetchFails(t *testing.T) {
	fake := &sourceWriteServer{dropCSRF: true, saved: recoverySource}
	srv := httptest.NewServer(fake.handler(t))
	defer srv.Close()
	cfg := NewConfig(srv.URL, "TESTUSER", "secret")
	client := NewClientWithTransport(cfg, NewTransport(cfg))
	confirmed, err := client.updateSourceWithReadBack(context.Background(),
		"/sap/bc/adt/oo/classes/zcl_demo/source/main", recoverySource, "HANDLE-1", "")
	if confirmed || err == nil || !strings.Contains(err.Error(), "fetching CSRF token") {
		t.Fatalf("confirmed = %v, err = %v", confirmed, err)
	}
	if fake.puts != 0 || fake.readBacks != 0 {
		t.Fatalf("PUTs = %d, read-backs = %d; want none", fake.puts, fake.readBacks)
	}
}

func TestAmbiguousSourcePUTRequiresSentPUT(t *testing.T) {
	sent := &sourceRequestError{&sourcePUTSentError{io.ErrUnexpectedEOF}}
	if !ambiguousSourcePUT(sent) {
		t.Error("a written PUT whose answer was lost must be ambiguous")
	}
	for _, err := range []error{
		&sourceRequestError{io.ErrUnexpectedEOF},
		&sourceRequestError{errors.New("updating source: reading response body: unexpected EOF")},
		&sourcePUTSentError{io.ErrUnexpectedEOF}, // not from the PUT itself
		&sourceRequestError{&sourcePUTSentError{&APIError{StatusCode: 500}}},
		&sourceRequestError{&sourcePUTSentError{context.Canceled}},
	} {
		if ambiguousSourcePUT(err) {
			t.Errorf("%v must not be ambiguous", err)
		}
	}
}

// The PUT body lands, then the answer outlives the caller's deadline. The
// read-back must still run, detached from the expired ctx and inside the
// lock's stateful session, and confirm the write without resending it.
func TestUpdateSourceReadBackSurvivesPUTDeadline(t *testing.T) {
	var mu sync.Mutex
	var saved string
	var puts, readBacks, statelessRB int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-CSRF-Token", "TOKEN")
		switch {
		case r.Method == http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			puts++
			saved = string(body)
			mu.Unlock()
			select { // never answer before the client gives up
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/source/main"):
			mu.Lock()
			readBacks++
			if r.Header.Get("X-sap-adt-sessiontype") != "stateful" {
				statelessRB++
			}
			body := saved
			mu.Unlock()
			_, _ = w.Write([]byte(body))
		}
	}))
	defer srv.Close()
	cfg := NewConfig(srv.URL, "TESTUSER", "secret")
	client := NewClientWithTransport(cfg, NewTransport(cfg))
	// Fetch the CSRF token first so the deadline below is spent on the PUT.
	if _, err := client.transport.Request(context.Background(), "/sap/bc/adt/discovery", &RequestOptions{Method: http.MethodGet}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	confirmed, err := client.updateSourceWithReadBack(ctx,
		"/sap/bc/adt/oo/classes/zcl_demo/source/main", recoverySource, "HANDLE-1", "")
	if err != nil || !confirmed {
		t.Fatalf("confirmed = %v, err = %v; want the landed write confirmed", confirmed, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if puts != 1 || readBacks != 1 || statelessRB != 0 {
		t.Fatalf("PUTs = %d, read-backs = %d, stateless read-backs = %d; want 1, 1, 0", puts, readBacks, statelessRB)
	}
}
