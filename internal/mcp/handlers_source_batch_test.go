package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSourceBatch(t *testing.T) {
	server, seen := summarySAP(t)
	result, err := server.handleUniversalTool(t.Context(), newRequest(map[string]any{
		"action": "read", "target": "SOURCE_BATCH",
		"params": kv("objects", []any{
			kv("target", "PROG ZDEMO_SUM", "max_lines", 1),
			kv("target", "PROG ZDEMO_SUM", "start_line", 1.5),
			kv("target", "PROG ZMISSING"),
			kv("target", "TABL T000"),
			kv("target", "PROG ZDEMO_SUM", "start_line", 2),
		}),
	}))
	if err != nil || result.IsError {
		t.Fatalf("SOURCE_BATCH: %v, %v", result, err)
	}
	var payload struct{ Results []sourceBatchResult }
	if err := json.Unmarshal([]byte(resultText(result)), &payload); err != nil {
		t.Fatal(err)
	}
	items := payload.Results
	if len(items) != 5 {
		t.Fatalf("got %d results, want 5", len(items))
	}
	if item := items[0]; item.Source == nil || *item.Source != "REPORT zdemo_sum.\r\n" || item.TotalLines == nil || *item.TotalLines != 2 || item.NextLine != 2 {
		t.Errorf("first page = %+v", item)
	}
	if items[1].Error == "" || items[2].Error == "" || items[2].Target != "PROG ZMISSING" || items[3].Error == "" {
		t.Errorf("individual failures = %+v", items[1:4])
	}
	if item := items[4]; item.Source == nil || *item.Source != "DATA lo TYPE REF TO zcl_dep.\r\n" || item.StartLine != 2 || item.NextLine != 0 {
		t.Errorf("last page = %+v", item)
	}
	requests := seen()
	if len(requests) < 3 {
		t.Fatalf("SAP saw %v, expected successful and missing reads", requests)
	}
	for _, request := range requests {
		if !strings.HasPrefix(request, "GET /sap/bc/adt/programs/") {
			t.Errorf("unexpected SAP call %q", request)
		}
	}
}

func TestSourceBatchRejectsInvalidSizeBeforeReading(t *testing.T) {
	server, seen := summarySAP(t)
	for _, objects := range []any{nil, []any{}, make([]any, maxSourceBatchItems+1), "PROG ZDEMO_SUM"} {
		result, err := server.handleUniversalTool(t.Context(), newRequest(kv("action", "read", "target", "SOURCE_BATCH", "params", kv("objects", objects))))
		if err != nil || !result.IsError {
			t.Errorf("invalid objects accepted: %v, %v", result, err)
		}
	}
	if requests := seen(); len(requests) != 0 {
		t.Fatalf("invalid batch made SAP requests: %v", requests)
	}
}

func TestSourceBatchLimitsConcurrentReads(t *testing.T) {
	var inFlight, peak atomic.Int32
	started := make(chan struct{}, maxSourceBatchItems)
	release := make(chan struct{})
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		count := inFlight.Add(1)
		defer inFlight.Add(-1)
		for previous := peak.Load(); count > previous && !peak.CompareAndSwap(previous, count); previous = peak.Load() {
		}
		started <- struct{}{}
		select {
		case <-release:
			_, _ = w.Write([]byte("REPORT zbatch."))
		case <-req.Context().Done():
		}
	}))
	defer backend.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	server := NewServer(&Config{BaseURL: backend.URL, Username: "u", Password: "p", Client: "001", Mode: "hyperfocused"})
	objects := make([]any, maxSourceBatchItems)
	for index := range objects {
		objects[index] = kv("target", "PROG ZBATCH")
	}
	finished := make(chan error, 1)
	go func() {
		result, err := server.handleUniversalTool(ctx, newRequest(kv("action", "read", "target", "SOURCE_BATCH", "params", kv("objects", objects))))
		if err == nil && result.IsError {
			t.Error(resultText(result))
		}
		finished <- err
	}()
	for range sourceBatchWorkers {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("batch did not reach its concurrency limit")
		}
	}
	close(release)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if got := peak.Load(); got != sourceBatchWorkers {
		t.Errorf("peak reads = %d, want %d", got, sourceBatchWorkers)
	}
}
