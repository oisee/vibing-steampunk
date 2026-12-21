package adt

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// A run that reached its end: the wrapper closes every completed run with the
// assertion that carries the result marker, so a success has that alert.
const successfulExecuteRunResult = `<?xml version="1.0" encoding="utf-8"?>
<aunit:runResult xmlns:aunit="http://www.sap.com/adt/aunit">
  <program name="ZTEMP_EXEC_TEST">
    <testClasses>
      <testClass name="LTC_EXECUTOR">
        <testMethods><testMethod name="EXECUTE_PAYLOAD" executionTime="0.01"><alerts><alert kind="failedAssertion" severity="critical"><title>Critical Assertion Error: 'EXEC_RESULT:'</title><details><detail text="EXEC_RESULT:"/></details></alert></alerts></testMethod></testMethods>
      </testClass>
    </testClasses>
  </program>
</aunit:runResult>`

// executeCleanupServer is a wire-level SAP stand-in for the ExecuteABAP path.
// Its independently configurable PUT, UNLOCK and DELETE responses let these
// tests prove which cleanup requests reach the transport after a failure.
type executeCleanupServer struct {
	putStatus    int
	unlockStatus int
	deleteStatus int
	lockStatus   int
	createStatus int
	cancelOnPut  context.CancelFunc

	mu    sync.Mutex
	calls map[string]int
	order []string
}

func (s *executeCleanupServer) start(t *testing.T) *Client {
	t.Helper()
	s.calls = make(map[string]int)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/discovery"):
			s.record("discovery")
			w.Header().Set("X-CSRF-Token", "TOKEN")
			w.WriteHeader(http.StatusOK)

		case strings.Contains(r.URL.Path, "/activation"):
			s.record("activate")
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusOK)

		case strings.Contains(r.URL.Path, "/abapunit/testruns"):
			s.record("testrun")
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(successfulExecuteRunResult))

		case r.Method == http.MethodPost && r.URL.Query().Get("_action") == "LOCK":
			s.record("lock")
			if s.lockStatus != 0 {
				w.WriteHeader(s.lockStatus)
				return
			}
			w.Header().Set("Content-Type", "application/vnd.sap.as+xml")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<asx:abap xmlns:asx="http://www.sap.com/abapxml"><asx:values><DATA>
<LOCK_HANDLE>HANDLE-1</LOCK_HANDLE><MODIFICATION_SUPPORT>Modification</MODIFICATION_SUPPORT>
</DATA></asx:values></asx:abap>`))

		case r.Method == http.MethodPost && r.URL.Query().Get("_action") == "UNLOCK":
			s.record("unlock")
			w.WriteHeader(s.statusOrOK(s.unlockStatus))

		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/source/main"):
			s.record("put")
			if s.cancelOnPut != nil {
				s.cancelOnPut()
			}
			w.WriteHeader(s.statusOrOK(s.putStatus))

		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/programs/programs"):
			s.record("create")
			w.WriteHeader(s.statusOrOK(s.createStatus))

		case r.Method == http.MethodDelete:
			s.record("delete")
			w.WriteHeader(s.statusOrOK(s.deleteStatus))

		default:
			s.record(r.Method + " " + r.URL.Path)
			w.WriteHeader(http.StatusOK)
		}
	}))
	t.Cleanup(srv.Close)

	cfg := NewConfig(srv.URL, "TESTUSER", "secret")
	return NewClientWithTransport(cfg, NewTransport(cfg))
}

func (s *executeCleanupServer) statusOrOK(status int) int {
	if status == 0 {
		return http.StatusOK
	}
	return status
}

func (s *executeCleanupServer) record(call string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[call]++
	s.order = append(s.order, call)
}

func (s *executeCleanupServer) count(call string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[call]
}

func (s *executeCleanupServer) sequence() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.order, ",")
}

// --- the lock taken for the DELETE is released ---
//
// The DELETE consumes the handle but not the ENQUEUE behind it. A lock left
// behind outlives the program, and a later create of the same name meets it
// with "User X is currently editing ZTEMP_EXEC_...".

func TestDeleteTemporaryProgramUnlocksAfterASuccessfulDelete(t *testing.T) {
	srv := &executeCleanupServer{}
	warnings := srv.start(t).deleteTemporaryProgram(context.Background(), "/sap/bc/adt/programs/programs/ztemp_exec_12345678", "ZTEMP_EXEC_12345678")
	if len(warnings) != 0 {
		t.Fatalf("warnings = %q, want none after a clean delete", warnings)
	}
	if got, want := srv.sequence(), "lock,delete,unlock"; !strings.HasSuffix(got, want) {
		t.Fatalf("requests = %s, want them to end with %s: the UNLOCK must follow the DELETE", got, want)
	}
	if got := srv.count("unlock"); got != 1 {
		t.Fatalf("UNLOCK requests = %d, want 1", got)
	}
}

func TestDeleteTemporaryProgramReportsAStrandedLockAfterTheDelete(t *testing.T) {
	srv := &executeCleanupServer{unlockStatus: http.StatusInternalServerError}
	warnings := srv.start(t).deleteTemporaryProgram(context.Background(), "/sap/bc/adt/programs/programs/ztemp_exec_12345678", "ZTEMP_EXEC_12345678")
	if got := srv.count("delete"); got != 1 {
		t.Fatalf("DELETE requests = %d, want exactly 1", got)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "ZTEMP_EXEC_12345678 was deleted") || !strings.Contains(warnings[0], "was left LOCKED") {
		t.Fatalf("warnings = %q, want one naming the program, deleted but left locked", warnings)
	}
}

func TestExecuteABAPReleasesTheCleanupLock(t *testing.T) {
	srv := &executeCleanupServer{}
	client := srv.start(t)
	for run := 1; run <= 2; run++ {
		result, err := client.ExecuteABAP(context.Background(), "lv_result = 'ok'.", nil)
		if err != nil {
			t.Fatalf("run %d: ExecuteABAP: %v", run, err)
		}
		if !result.Success || !result.CleanedUp || !strings.HasPrefix(result.ProgramName, "ZTEMP_EXEC_") {
			t.Fatalf("run %d: result = %+v, want success in a ZTEMP_EXEC_ program, cleaned up", run, result)
		}
		if got, want := srv.sequence(), "lock,delete,unlock"; !strings.HasSuffix(got, want) {
			t.Fatalf("run %d: requests = %s, want them to end with %s", run, got, want)
		}
	}
	// Each run: the UNLOCK after the source PUT, and the one after the DELETE.
	if got := srv.count("unlock"); got != 4 {
		t.Fatalf("UNLOCK requests = %d, want 4 for two runs", got)
	}
}

func TestExecuteABAPCleanupSurvivesCallerCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srv := &executeCleanupServer{putStatus: http.StatusInternalServerError, cancelOnPut: cancel}
	result, err := srv.start(t).ExecuteABAP(ctx, "lv_result = 'ok'.", nil)
	if err != nil {
		t.Fatalf("ExecuteABAP: %v", err)
	}
	if ctx.Err() == nil {
		t.Fatal("test setup did not cancel the caller context during PUT")
	}
	if !result.CleanedUp {
		t.Fatalf("CleanedUp = false after successful detached cleanup: %s", result.Message)
	}
	// One after the cancelled PUT, one after the cleanup's DELETE.
	if got := srv.count("unlock"); got != 2 {
		t.Fatalf("UNLOCK requests = %d, want 2 after the cancelled PUT and the cleanup", got)
	}
	if got := srv.count("delete"); got != 1 {
		t.Fatalf("DELETE requests = %d, want 1 after caller cancellation", got)
	}
}

func TestExecuteABAPPreservesPutFailureWhenUnlockFails(t *testing.T) {
	srv := &executeCleanupServer{
		putStatus:    http.StatusInternalServerError,
		unlockStatus: http.StatusInternalServerError,
	}
	result, err := srv.start(t).ExecuteABAP(context.Background(), "lv_result = 'ok'.", nil)
	if err != nil {
		t.Fatalf("ExecuteABAP: %v", err)
	}
	if !strings.Contains(result.Message, "Failed to update source") {
		t.Fatalf("primary PUT failure was lost: %q", result.Message)
	}
	if !strings.Contains(result.Message, "was left LOCKED") || !strings.Contains(result.Message, "500") {
		t.Fatalf("UNLOCK failure and operator advice are not visible: %q", result.Message)
	}
	// One after the failed PUT, one after the cleanup's DELETE.
	if got := srv.count("unlock"); got != 2 {
		t.Fatalf("UNLOCK requests = %d, want 2", got)
	}
}

func TestExecuteABAPDoesNotClaimCleanupAfterUnknownDelete(t *testing.T) {
	srv := &executeCleanupServer{deleteStatus: http.StatusInternalServerError}
	result, err := srv.start(t).ExecuteABAP(context.Background(), "lv_result = 'ok'.", nil)
	if err != nil {
		t.Fatalf("ExecuteABAP: %v", err)
	}
	if result.CleanedUp {
		t.Fatalf("CleanedUp = true after failed DELETE: %s", result.Message)
	}
	if got := srv.count("delete"); got != 1 {
		t.Fatalf("DELETE requests = %d, want exactly one for an unknown result", got)
	}
	if !strings.Contains(result.Message, "outcome is unknown and was not retried") {
		t.Fatalf("unknown DELETE result was not reported: %q", result.Message)
	}
}

func TestExecuteABAPCleanupAndKeepProgramRemainDistinct(t *testing.T) {
	t.Run("cleanup after normal execution", func(t *testing.T) {
		srv := &executeCleanupServer{}
		result, err := srv.start(t).ExecuteABAP(context.Background(), "lv_result = 'ok'.", nil)
		if err != nil {
			t.Fatalf("ExecuteABAP: %v", err)
		}
		if !result.Success || !result.CleanedUp {
			t.Fatalf("normal execution result = %+v, want success with successful DELETE", result)
		}
		if got := srv.count("delete"); got != 1 {
			t.Fatalf("DELETE requests = %d, want 1", got)
		}
	})

	t.Run("KeepProgram", func(t *testing.T) {
		srv := &executeCleanupServer{}
		result, err := srv.start(t).ExecuteABAP(context.Background(), "lv_result = 'ok'.", &ExecuteABAPOptions{KeepProgram: true})
		if err != nil {
			t.Fatalf("ExecuteABAP: %v", err)
		}
		if !result.Success || result.CleanedUp {
			t.Fatalf("KeepProgram result = %+v, want success without cleanup", result)
		}
		if got := srv.count("delete"); got != 0 {
			t.Fatalf("DELETE requests = %d, want none when KeepProgram is set", got)
		}
	})
}
