package mcp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeployFromFileUpdatesExistingDescriptionAfterActivationFailure(t *testing.T) {
	var metadataPUTs int
	sap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-CSRF-Token", "TOKEN")
		switch {
		case strings.Contains(r.URL.Path, "/checkruns"):
			_, _ = io.WriteString(w, `<chkl:messages xmlns:chkl="http://www.sap.com/adt/checklist"/>`)
		case strings.Contains(r.URL.Path, "/activation"):
			_, _ = io.WriteString(w, `<chkl:messages xmlns:chkl="http://www.sap.com/abapxml/checklist"><chkl:properties checkExecuted="true" activationExecuted="false" generationExecuted="false"/><msg type="E"><shortText><txt>Missing include</txt></shortText></msg></chkl:messages>`)
		case r.URL.Query().Get("_action") == "LOCK":
			_, _ = io.WriteString(w, `<asx:abap xmlns:asx="http://www.sap.com/abapxml"><asx:values><DATA><LOCK_HANDLE>HANDLE-1</LOCK_HANDLE></DATA></asx:values></asx:abap>`)
		case strings.HasSuffix(r.URL.Path, "/programs/programs/zdemo_report") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, `<program adtcore:description="Old title" xmlns:adtcore="http://www.sap.com/adt/core"/>`)
		case strings.HasSuffix(r.URL.Path, "/programs/programs/zdemo_report") && r.Method == http.MethodPut:
			metadataPUTs++
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), "Requested title") {
				t.Errorf("metadata PUT = %s", body)
			}
		}
	}))
	defer sap.Close()
	file := filepath.Join(t.TempDir(), "zdemo_report.prog.abap")
	if err := os.WriteFile(file, []byte("REPORT zdemo_report.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewServer(&Config{BaseURL: sap.URL, Username: "TESTUSER", Password: "test", Client: "001", Language: "EN"})
	_, err := s.deployFromFile(context.Background(), newRequest(map[string]any{
		"file_path": file, "package_name": "$TMP", "description": "Requested title",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if metadataPUTs != 1 {
		t.Fatalf("metadata PUTs = %d, want one despite activation failure", metadataPUTs)
	}
}
