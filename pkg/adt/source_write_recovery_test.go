package adt

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWriteClassConfirmsDroppedPUTResponse(t *testing.T) {
	for _, match := range []bool{true, false} {
		t.Run(map[bool]string{true: "match", false: "mismatch"}[match], func(t *testing.T) {
			const source = "CLASS zcl_demo DEFINITION. ENDCLASS.\n"
			var saved string
			var puts, activations int
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.Contains(r.URL.Path, "/discovery"):
					w.Header().Set("X-CSRF-Token", "TOKEN")
				case strings.Contains(r.URL.Path, "/checkruns"):
					_, _ = w.Write([]byte(`<chkl:messages xmlns:chkl="http://www.sap.com/adt/checklist"/>`))
				case r.URL.Query().Get("_action") == "LOCK":
					_, _ = w.Write([]byte(`<asx:abap xmlns:asx="http://www.sap.com/abapxml"><asx:values><DATA><LOCK_HANDLE>HANDLE-1</LOCK_HANDLE></DATA></asx:values></asx:abap>`))
				case strings.Contains(r.URL.Path, "/activation"):
					activations++
					_, _ = w.Write([]byte(`<chkl:messages xmlns:chkl="http://www.sap.com/abapxml/checklist"><chkl:properties checkExecuted="true" activationExecuted="true" generationExecuted="true"/></chkl:messages>`))
				case r.Method == http.MethodPut:
					puts++
					body, _ := io.ReadAll(r.Body)
					saved = string(body)
					conn, _, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Errorf("hijack: %v", err)
						return
					}
					_ = conn.Close()
				case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/source/main"):
					if match {
						_, _ = w.Write([]byte(strings.ReplaceAll(saved, "\n", "\r\n")))
					} else {
						_, _ = w.Write([]byte("different"))
					}
				}
			}))
			defer srv.Close()
			cfg := NewConfig(srv.URL, "TESTUSER", "secret")
			client := NewClientWithTransport(cfg, NewTransport(cfg))
			result, err := client.WriteClass(context.Background(), "ZCL_DEMO", source, "")
			if err != nil {
				t.Fatal(err)
			}
			if puts != 1 {
				t.Fatalf("PUTs = %d, want one", puts)
			}
			if match {
				if !result.Success || activations != 1 || !strings.Contains(result.Message, sourceReadBackWarning) {
					t.Fatalf("result = %+v, activations = %d", result, activations)
				}
			} else if result.Success || activations != 0 || !strings.Contains(result.Message, "read-back source did not match") {
				t.Fatalf("result = %+v, activations = %d", result, activations)
			}
		})
	}
}
