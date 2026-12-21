package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/oisee/vibing-steampunk/pkg/adt"
)

func newTraceToolReq(args map[string]any) mcp.CallToolRequest {
	var r mcp.CallToolRequest
	r.Params.Arguments = args
	return r
}

func TestTraceRequestHandlers_LifecycleAndReadOnly(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join("..", "..", "pkg", "adt", "testdata", "abaptraces-requests.v758.xml"))
	if err != nil {
		t.Fatal(err)
	}

	var requests []string
	sap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Header.Get("X-CSRF-Token"), "fetch") {
			w.Header().Set("X-CSRF-Token", "tok")
			w.WriteHeader(http.StatusOK)
			return
		}
		requests = append(requests, r.Method+" "+r.URL.EscapedPath())
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/parameters"):
			w.Header().Set("Location", "/sap/bc/adt/runtime/traces/abaptraces/parameters/P1")
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/requests"):
			w.Header().Set("Content-Type", "application/atom+xml;type=feed")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write(fixture)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/requests"):
			w.Header().Set("Content-Type", "application/atom+xml;type=feed")
			_, _ = w.Write(fixture)
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer sap.Close()

	// 1. Read-only server must refuse mutating handlers before hitting SAP, while allowing ListTraceRequests.
	roSrv := NewServer(&Config{
		BaseURL: sap.URL, Username: "TESTUSER", Password: "pw", Client: "080", Language: "EN",
		Mode: "focused", ReadOnly: true,
	})
	for name, call := range map[string]func() (*mcp.CallToolResult, error){
		"CreateTraceRequest": func() (*mcp.CallToolResult, error) {
			return roSrv.handleCreateTraceRequest(context.Background(), newTraceToolReq(map[string]any{"object_name": "ZCL_X"}))
		},
		"DeleteTraceRequest": func() (*mcp.CallToolResult, error) {
			return roSrv.handleDeleteTraceRequest(context.Background(), newTraceToolReq(map[string]any{"request_id": "8,20261216104203"}))
		},
		"DeleteTrace": func() (*mcp.CallToolResult, error) {
			return roSrv.handleDeleteTrace(context.Background(), newTraceToolReq(map[string]any{"trace_id": "6B952F02C3D211F1B8A20242AC110011"}))
		},
	} {
		res, err := call()
		if err != nil {
			t.Fatalf("%s returned transport err: %v", name, err)
		}
		if !res.IsError {
			t.Fatalf("%s under ReadOnly must return IsError=true", name)
		}
	}
	if len(requests) != 0 {
		t.Fatalf("ReadOnly blocked calls leaked HTTP requests: %v", requests)
	}

	listRO, err := roSrv.handleListTraceRequests(context.Background(), newTraceToolReq(map[string]any{}))
	if err != nil || listRO.IsError {
		t.Fatalf("ListTraceRequests under ReadOnly failed: err=%v res=%+v", err, listRO)
	}

	// 2. Read-write server full lifecycle + validation errors.
	requests = nil
	rwSrv := NewServer(&Config{
		BaseURL: sap.URL, Username: "TESTUSER", Password: "pw", Client: "080", Language: "EN",
		Mode: "focused",
	})

	if res, _ := rwSrv.handleDeleteTraceRequest(context.Background(), newTraceToolReq(map[string]any{})); !res.IsError {
		t.Fatal("expected error when request_id is missing")
	}
	if res, _ := rwSrv.handleDeleteTrace(context.Background(), newTraceToolReq(map[string]any{})); !res.IsError {
		t.Fatal("expected error when trace_id is missing")
	}

	createdRes, err := rwSrv.handleCreateTraceRequest(context.Background(), newTraceToolReq(map[string]any{
		"object_type":     "url",
		"object_name":     "/sap/opu/odata/sap/ZDEMO_SRV",
		"process_type":    "http",
		"description":     "vsp odata & order",
		"max_runs":        float64(2),
		"expires_minutes": float64(5),
		"aggregate":       false,
	}))
	if err != nil || createdRes.IsError {
		t.Fatalf("CreateTraceRequest failed: err=%v res=%+v", err, createdRes)
	}
	var created adt.TraceRequestInfo
	if err := json.Unmarshal([]byte(createdRes.Content[0].(mcp.TextContent).Text), &created); err != nil {
		t.Fatalf("unmarshal CreateTraceRequest output: %v", err)
	}
	if created.ID != "8,20261216104203" || created.User != "TESTUSER" || created.MaxExecutions != 2 {
		t.Errorf("unexpected created info: %+v", created)
	}

	rawRes, err := rwSrv.handleListTraceRequests(context.Background(), newTraceToolReq(map[string]any{"raw": true}))
	if err != nil || rawRes.IsError || !strings.Contains(rawRes.Content[0].(mcp.TextContent).Text, "<trc:executions") {
		t.Fatalf("ListTraceRequests raw failed: err=%v res=%+v", err, rawRes)
	}

	delReqRes, err := rwSrv.handleDeleteTraceRequest(context.Background(), newTraceToolReq(map[string]any{"request_id": created.ID}))
	if err != nil || delReqRes.IsError {
		t.Fatalf("DeleteTraceRequest failed: err=%v res=%+v", err, delReqRes)
	}

	delTraceRes, err := rwSrv.handleDeleteTrace(context.Background(), newTraceToolReq(map[string]any{"trace_id": "6B952F02C3D211F1B8A20242AC110011"}))
	if err != nil || delTraceRes.IsError {
		t.Fatalf("DeleteTrace failed: err=%v res=%+v", err, delTraceRes)
	}

	// 3. AllowedPackages must refuse create/delete trace operations before hitting SAP,
	// while still allowing list_trace_requests.
	requests = nil
	pkgSrv := NewServer(&Config{
		BaseURL: sap.URL, Username: "TESTUSER", Password: "pw", Client: "080", Language: "EN",
		Mode: "focused", AllowedPackages: []string{"$TMP"},
	})
	for name, call := range map[string]func() (*mcp.CallToolResult, error){
		"CreateTraceRequest": func() (*mcp.CallToolResult, error) {
			return pkgSrv.handleCreateTraceRequest(context.Background(), newTraceToolReq(map[string]any{"object_name": "ZCL_X"}))
		},
		"DeleteTraceRequest": func() (*mcp.CallToolResult, error) {
			return pkgSrv.handleDeleteTraceRequest(context.Background(), newTraceToolReq(map[string]any{"request_id": "8,20261216104203"}))
		},
		"DeleteTrace": func() (*mcp.CallToolResult, error) {
			return pkgSrv.handleDeleteTrace(context.Background(), newTraceToolReq(map[string]any{"trace_id": "6B952F02C3D211F1B8A20242AC110011"}))
		},
	} {
		res, err := call()
		if err != nil {
			t.Fatalf("%s under AllowedPackages returned transport err: %v", name, err)
		}
		if !res.IsError {
			t.Fatalf("%s under AllowedPackages must return IsError=true", name)
		}
	}
	if len(requests) != 0 {
		t.Fatalf("AllowedPackages blocked calls leaked HTTP requests: %v", requests)
	}

	// 4. Hyperfocused mode (default) routes create TRACE_REQUEST, delete TRACE_REQUEST, and delete TRACE via SAP().
	hfSrv := NewServer(&Config{
		BaseURL: sap.URL, Username: "TESTUSER", Password: "pw", Client: "080", Language: "EN",
		Mode: "hyperfocused",
	})
	hfCreate, err := hfSrv.handleUniversalTool(context.Background(), newTraceToolReq(map[string]any{
		"action": "create",
		"target": "TRACE_REQUEST",
		"params": map[string]any{"object_type": "url", "object_name": "/sap/opu/odata/sap/ZDEMO_SRV", "process_type": "http"},
	}))
	if err != nil || hfCreate.IsError {
		t.Fatalf("hyperfocused create TRACE_REQUEST failed: err=%v res=%+v", err, hfCreate)
	}
	hfDelReq, err := hfSrv.handleUniversalTool(context.Background(), newTraceToolReq(map[string]any{
		"action": "delete",
		"target": "TRACE_REQUEST 8,20261216104203",
	}))
	if err != nil || hfDelReq.IsError {
		t.Fatalf("hyperfocused delete TRACE_REQUEST failed: err=%v res=%+v", err, hfDelReq)
	}
	hfDelTrace, err := hfSrv.handleUniversalTool(context.Background(), newTraceToolReq(map[string]any{
		"action": "delete",
		"target": "TRACE 6B952F02C3D211F1B8A20242AC110011",
	}))
	if err != nil || hfDelTrace.IsError {
		t.Fatalf("hyperfocused delete TRACE failed: err=%v res=%+v", err, hfDelTrace)
	}
}
