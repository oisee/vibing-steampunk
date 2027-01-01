package adt

import (
	"context"
	"io"
	"net/http"
	"testing"
)

func TestListCrossTraces(t *testing.T) {
	c := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/sap/bc/adt/crosstrace/traces" || r.Header.Get("Accept") != "application/xml" {
			t.Errorf("unexpected request %v %v", r.URL, r.Header.Get("Accept"))
		}
		q := r.URL.Query()
		if !q.Has("traceUser") {
			_, _ = io.WriteString(w, `<sxt:traces/>`)
			return
		}
		if q.Get("traceUser") != "TESTUSER" || q.Get("sap-client") != "001" || q.Get("sap-language") != "EN" {
			t.Errorf("unexpected query %v", q)
		}
		_, _ = io.WriteString(w, `<sxt:traces><sxt:trace><sxt:traceId>ABC123</sxt:traceId>
 <sxt:requestType>RFC</sxt:requestType><sxt:requestName>ZDEMO_READ</sxt:requestName>
 <sxt:numberOfRecords>3</sxt:numberOfRecords></sxt:trace></sxt:traces>`)
	})
	got, err := c.ListCrossTraces(context.Background(), "testuser")
	want := CrossTrace{TraceID: "ABC123", RequestType: "RFC", RequestName: "ZDEMO_READ", NumberOfRecords: 3}
	if err != nil || len(got) != 1 || got[0] != want {
		t.Fatalf("traces = %+v, %v", got, err)
	}
	got, err = c.ListCrossTraces(context.Background(), "")
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("expected empty list, got %+v, %v", got, err)
	}
}

func TestCrossTraceReadDenied(t *testing.T) {
	c := newStubbedClient(t, &adtRecorder{}, func(http.ResponseWriter, *http.Request) { t.Error("blocked read reached transport") }, WithSafety(SafetyConfig{DisallowedOps: "R"}))
	if _, err := c.ListCrossTraces(context.Background(), ""); err == nil {
		t.Fatal("expected read refusal")
	}
}
