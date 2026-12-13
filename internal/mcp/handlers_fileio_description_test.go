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

// deployDescriptionRefusalServer is an existing program whose deploy is refused
// before any source is written; lockStatus != 0 fails the deploy's LOCK with
// it. Later LOCKs succeed, so a stray description update would get through.
func deployDescriptionRefusalServer(t *testing.T, lockStatus int, metadataPUTs *int) *httptest.Server {
	t.Helper()
	var locks int
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-CSRF-Token", "TOKEN")
		switch {
		case strings.Contains(r.URL.Path, "/checkruns"):
			_, _ = io.WriteString(w, `<chkl:messages xmlns:chkl="http://www.sap.com/adt/checklist"/>`)
		case r.URL.Query().Get("_action") == "LOCK":
			locks++
			if lockStatus != 0 && locks == 1 {
				w.WriteHeader(lockStatus)
				_, _ = io.WriteString(w, "locked by another user")
				return
			}
			_, _ = io.WriteString(w, `<asx:abap xmlns:asx="http://www.sap.com/abapxml"><asx:values><DATA><LOCK_HANDLE>HANDLE-1</LOCK_HANDLE></DATA></asx:values></asx:abap>`)
		case strings.HasSuffix(r.URL.Path, "/programs/programs/zdemo_report/source/main") && r.Method == http.MethodGet:
			_, _ = io.WriteString(w, "REPORT zdemo_report. \" changed by someone else\n")
		case strings.HasSuffix(r.URL.Path, "/programs/programs/zdemo_report/source/main") && r.Method == http.MethodPut:
			t.Errorf("source PUT sent despite the refusal")
		case strings.HasSuffix(r.URL.Path, "/programs/programs/zdemo_report") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, `<program adtcore:description="Old title" xmlns:adtcore="http://www.sap.com/adt/core"/>`)
		case strings.HasSuffix(r.URL.Path, "/programs/programs/zdemo_report") && r.Method == http.MethodPut:
			*metadataPUTs++
		}
	}))
}

func runRefusedDeployWithDescription(t *testing.T, sapURL string, extra map[string]any) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "zdemo_report.prog.abap")
	if err := os.WriteFile(file, []byte("REPORT zdemo_report.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"file_path": file, "package_name": "$TMP", "description": "Requested title"}
	for k, v := range extra {
		args[k] = v
	}
	s := NewServer(&Config{BaseURL: sapURL, Username: "TESTUSER", Password: "test", Client: "001", Language: "EN"})
	res, err := s.deployFromFile(context.Background(), newRequest(args))
	if err != nil {
		t.Fatal(err)
	}
	if res == nil {
		t.Fatal("nil result")
	}
}

func TestDeployFromFileSourceDriftSetsNoDescription(t *testing.T) {
	var metadataPUTs int
	sap := deployDescriptionRefusalServer(t, 0, &metadataPUTs)
	defer sap.Close()
	runRefusedDeployWithDescription(t, sap.URL, map[string]any{"expected_source_hash": "sha256:not-the-current-one"})
	if metadataPUTs != 0 {
		t.Fatalf("metadata PUTs = %d after SOURCE_DRIFT, want none", metadataPUTs)
	}
}

func TestDeployFromFileLockFailureSetsNoDescription(t *testing.T) {
	var metadataPUTs int
	sap := deployDescriptionRefusalServer(t, http.StatusConflict, &metadataPUTs)
	defer sap.Close()
	runRefusedDeployWithDescription(t, sap.URL, nil)
	if metadataPUTs != 0 {
		t.Fatalf("metadata PUTs = %d after a lock failure, want none", metadataPUTs)
	}
}
