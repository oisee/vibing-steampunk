package adt

import (
	"context"
	"io"
	"net/http"
	"testing"
)

func TestListMemorySnapshots(t *testing.T) {
	c := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method != "GET" || r.URL.Path != "/sap/bc/adt/runtime/memory/snapshots" || r.Header.Get("Accept") != "application/vnd.sap.adt.runtime.memory.snapshots.v1+xml" || q.Get("user") != "TESTUSER" || q.Get("originalUser") != "TESTUSER" || q.Get("sap-client") != "001" || q.Get("sap-language") != "EN" {
			t.Errorf("unexpected request %v %v", r.URL, r.Header.Get("Accept"))
		}
		_, _ = io.WriteString(w, `<mi:snapshotsList xmlns:mi="http://www.sap.com/adt/runtime/memory/snapshots">
 <mi:snapshots><mi:snapshot><mi:id>ABC123</mi:id><mi:user>TESTUSER</mi:user>
 <mi:timestamp>2026-10-09T19:01:29Z</mi:timestamp><mi:size>168015</mi:size>
 <mi:originalUser>TESTUSER</mi:originalUser><mi:programName>ZDEMO_MEMORY</mi:programName>
 <mi:zipSize>34572</mi:zipSize></mi:snapshot></mi:snapshots>
 <mi:jobErrorCode/><mi:jobErrorText/></mi:snapshotsList>`)
	})
	got, err := c.ListMemorySnapshots(context.Background(), "testuser", "TestUser")
	want := MemorySnapshot{ID: "ABC123", User: "TESTUSER", OriginalUser: "TESTUSER", Timestamp: "2026-10-09T19:01:29Z", Size: 168015, ZipSize: 34572, ProgramName: "ZDEMO_MEMORY"}
	if err != nil || len(got) != 1 || got[0] != want {
		t.Fatalf("snapshots = %+v, %v", got, err)
	}
}

func TestMemorySnapshotListEmpty(t *testing.T) {
	c := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("user") || r.URL.Query().Has("originalUser") {
			t.Errorf("unexpected filters %v", r.URL)
		}
		_, _ = io.WriteString(w, `<mi:snapshotsList xmlns:mi="http://www.sap.com/adt/runtime/memory/snapshots"><mi:snapshots/><mi:jobErrorCode/><mi:jobErrorText/></mi:snapshotsList>`)
	})
	got, err := c.ListMemorySnapshots(context.Background(), "", "")
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("expected empty list, got %+v, %v", got, err)
	}
}

func TestMemorySnapshotReadDenied(t *testing.T) {
	c := newStubbedClient(t, &adtRecorder{}, func(http.ResponseWriter, *http.Request) { t.Error("blocked read reached transport") }, WithSafety(SafetyConfig{DisallowedOps: "R"}))
	if _, err := c.ListMemorySnapshots(context.Background(), "", ""); err == nil {
		t.Fatal("expected read refusal")
	}
}

func TestMemorySnapshotJobError(t *testing.T) {
	c := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `<mi:snapshotsList xmlns:mi="http://www.sap.com/adt/runtime/memory/snapshots"><mi:snapshots/><mi:jobErrorCode>1</mi:jobErrorCode><mi:jobErrorText>Job failed</mi:jobErrorText></mi:snapshotsList>`)
	})
	if _, err := c.ListMemorySnapshots(context.Background(), "", ""); err == nil {
		t.Fatal("expected a job error")
	}
}
