package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"
)

// A legacy-era host (no modern _meta on its requests) opens a stdio session
// and probes it with server/discover before it trusts the server. mcp-go's
// modern gate answers that probe with METHOD_NOT_FOUND on a session
// transport; the bridge must turn that line into a discovery document, so the
// host negotiates down and stays connected. initialize and tools/list on the
// same session must be unaffected.
func TestServeStdio_DiscoverAnsweredForLegacyClient(t *testing.T) {
	server := NewServer(&Config{BaseURL: "http://127.0.0.1:1", Username: "u", Password: "p", Client: "001", Language: "EN"})

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer func() { _ = inW.Close(); _ = outW.Close() }()
	go func() { _ = server.serveStdio(ctx, inR, outW) }()

	answers := make(chan map[string]any, 8)
	go func() {
		sc := bufio.NewScanner(outR)
		sc.Buffer(make([]byte, 1<<20), 1<<24)
		for sc.Scan() {
			var m map[string]any
			if json.Unmarshal(sc.Bytes(), &m) == nil && m["id"] != nil {
				answers <- m
			}
		}
	}()

	line := func(id int, method string) []byte {
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": map[string]any{}})
		return append(b, '\n')
	}
	go func() {
		for _, b := range [][]byte{
			line(0, "initialize"),
			line(1, "server/discover"),
			line(2, "tools/list"),
		} {
			if _, err := inW.Write(b); err != nil {
				return
			}
		}
	}()

	deadline := time.After(10 * time.Second)
	got := map[float64]bool{}
	for {
		select {
		case m := <-answers:
			id, _ := m["id"].(float64)
			got[id] = true
			if m["error"] != nil {
				t.Fatalf("id %v answered with an error: %v", id, m["error"])
			}
			if id == 1 {
				result, _ := m["result"].(map[string]any)
				versions, _ := result["supportedVersions"].([]any)
				if len(versions) == 0 {
					t.Fatalf("discovery document carries no supportedVersions: %v", m["result"])
				}
				for _, v := range versions {
					if s, _ := v.(string); s == "2026-07-28" {
						t.Fatalf("a session transport must not advertise the modern era: %v", versions)
					}
				}
			}
		case <-deadline:
			for _, want := range []float64{0, 1, 2} {
				if !got[want] {
					t.Fatalf("no answer for request id %v", want)
				}
			}
			return
		}
		if got[0] && got[1] && got[2] {
			return
		}
	}
}

// The bridge only rewrites the modern gate's server/discover rejection; any
// other error line, and every non-error line, passes through byte for byte.
func TestRewriteDiscoverRejectionLeavesOtherLines(t *testing.T) {
	pass := []string{
		`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","id":2,"error":{"code":-32601,"message":"\"subscriptions/listen\" requires protocol version 2026-07-28 or later"}}`,
		`{"jsonrpc":"2.0","id":3,"error":{"code":-32602,"message":"invalid params"}}`,
		`not json at all`,
	}
	for _, in := range pass {
		if got := rewriteDiscoverRejection([]byte(in)); string(got) != in {
			t.Fatalf("rewrote a line it must pass through:\n in: %s\nout: %s", in, got)
		}
	}

	rejected := `{"jsonrpc":"2.0","id":7,"error":{"code":-32601,"message":"\"server/discover\" requires protocol version 2026-07-28 or later"}}`
	out := rewriteDiscoverRejection([]byte(rejected))
	var m struct {
		ID     any `json:"id"`
		Result *struct {
			SupportedVersions []string `json:"supportedVersions"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("rewritten line is not JSON: %v", err)
	}
	if id, _ := m.ID.(float64); id != 7 {
		t.Fatalf("rewritten answer lost the request id: %v", m.ID)
	}
	if m.Result == nil || len(m.Result.SupportedVersions) == 0 {
		t.Fatalf("rewritten answer carries no discovery document: %s", out)
	}
}
