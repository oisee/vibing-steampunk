package adt

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// classWithTestsServer answers CreateClassWithTests and records the writes.
// failPath makes the first write to a matching path fail.
func classWithTestsServer(t *testing.T, failPath string) (*Client, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var writes []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()

		w.Header().Set("X-CSRF-Token", "TOKEN")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writes = append(writes, r.Method+" "+r.URL.Path)
		}
		switch {
		case r.URL.Query().Get("_action") == "LOCK":
			_, _ = w.Write([]byte(`<asx:abap xmlns:asx="http://www.sap.com/abapxml" version="1.0"><asx:values><DATA>
<LOCK_HANDLE>HANDLE-1</LOCK_HANDLE></DATA></asx:values></asx:abap>`))
		case failPath != "" && r.Method != http.MethodGet && strings.HasSuffix(r.URL.Path, failPath):
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("The line 2 exceeds 255 characters"))
		}
	}))
	t.Cleanup(srv.Close)

	cfg := NewConfig(srv.URL, "TESTER", "secret")
	return NewClientWithTransport(cfg, NewTransport(cfg)), func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), writes...)
	}
}

func TestCreateClassWithTestsRefusesLongLineBeforeCreating(t *testing.T) {
	long := "\" " + strings.Repeat("x", 254) // 256 characters
	for _, tc := range []struct{ name, class, test, want string }{
		{"class_source", "a\r\n" + long, "a", "class_source line 2 is 256 characters"},
		{"test_source", "a", "a\nb\n" + long + "\r\n", "test_source line 3 is 256 characters"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, writes := classWithTestsServer(t, "")
			result, err := client.CreateClassWithTests(context.Background(), "ZCL_DEMO_LONG", "d", "$TMP", tc.class, tc.test, "")
			if err != nil {
				t.Fatalf("CreateClassWithTests: %v", err)
			}
			if result.Success || !strings.Contains(result.Message, tc.want) {
				t.Errorf("success=%v message=%q, want a refusal naming %q", result.Success, result.Message, tc.want)
			}
			if got := writes(); len(got) != 0 {
				t.Errorf("nothing may be written, got %v", got)
			}
		})
	}
}

func TestCreateClassWithTestsAcceptsLineAtLimit(t *testing.T) {
	// 255 characters, more than 255 bytes; line ending and trailing blanks
	// do not count.
	line := "\" " + strings.Repeat("ä", 253) + "  \r\n"
	client, writes := classWithTestsServer(t, "")
	result, err := client.CreateClassWithTests(context.Background(), "ZCL_DEMO_LIMIT", "d", "$TMP", line, line, "")
	if err != nil {
		t.Fatalf("CreateClassWithTests: %v", err)
	}
	if len(writes()) == 0 {
		t.Fatalf("a 255 character line was refused: %q", result.Message)
	}
}

func TestCreateClassWithTestsSaysClassExistsAfterFailure(t *testing.T) {
	client, _ := classWithTestsServer(t, "/includes/testclasses")
	result, err := client.CreateClassWithTests(context.Background(), "zcl_demo_half", "d", "$TMP", "class", "test", "")
	if err != nil {
		t.Fatalf("CreateClassWithTests: %v", err)
	}
	if result.Success {
		t.Fatalf("expected a failure, got %q", result.Message)
	}
	for _, want := range []string{
		"Failed to update test source",
		"class ZCL_DEMO_HALF was created and still exists",
		`SAP(action="edit", target="CLAS ZCL_DEMO_HALF", params={"source": <class_source>, "test_source": <test_source>})`,
	} {
		if !strings.Contains(result.Message, want) {
			t.Errorf("message %q does not contain %q", result.Message, want)
		}
	}
}
