package mcp

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestExplicitQueryUsesFreestyle(t *testing.T) {
	for _, target := range []string{"", "SQL EKKO", "TABL_CONTENTS EKKO", "TABL EKKO", "EKKO"} {
		t.Run(target, func(t *testing.T) {
			paths := make(chan string, 10)
			sap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-CSRF-Token", "TOKEN")
				if r.URL.Query().Has("rowNumber") {
					paths <- r.URL.Path
				}
				w.Header().Set("Content-Type", "application/xml")
				_, _ = w.Write([]byte(`<dataPreview:tableData xmlns:dataPreview="http://www.sap.com/adt/dataPreview"></dataPreview:tableData>`))
			}))
			defer sap.Close()
			s := NewServer(&Config{BaseURL: sap.URL, Mode: "hyperfocused"})
			result, err := s.handleUniversalTool(t.Context(), newRequest(map[string]any{"action": "query", "target": target, "params": map[string]any{"sql": "SELECT COUNT(*) FROM ekko"}}))
			if err != nil || result == nil || result.IsError {
				t.Fatalf("query failed: %v %v", result, err)
			}
			select {
			case got := <-paths:
				if got != "/sap/bc/adt/datapreview/freestyle" {
					t.Errorf("endpoint = %q", got)
				}
			default:
				t.Fatal("no query request sent")
			}
		})
	}
}
