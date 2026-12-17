package mcp

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
)

// A transport the move could not be recorded in refuses the move before the
// WebSocket is opened: nothing moves that cannot be recorded.
func TestHandleMoveObject_TransportCheckedBeforeTheMove(t *testing.T) {
	server := NewServer(&Config{BaseURL: "http://127.0.0.1:1", Username: "u", Password: "p", Client: "001", Language: "EN"})
	res, err := server.handleMoveObject(context.Background(), newRequest(map[string]any{
		"object_type": "CLAS", "object_name": "ZCL_DEMO", "new_package": "ZPACKAGE", "transport": "A4HK900001",
	}))
	if err != nil {
		t.Fatal(err)
	}
	text := res.Content[0].(mcp.TextContent).Text
	if !res.IsError || !strings.Contains(text, "transports not enabled") || strings.Contains(text, "WebSocket") {
		t.Errorf("result = %q, want the transport refusal before any WebSocket", text)
	}
}

func TestMoveTimeoutHint(t *testing.T) {
	if got := moveTimeoutHint(errors.New("request timeout")); !strings.Contains(got, "list_dumps") || !strings.Contains(got, "may have been rolled back") || !strings.Contains(got, "TADIR") {
		t.Errorf("timeout hint = %q", got)
	}
	if got := moveTimeoutHint(errors.New("not connected")); got != "" {
		t.Errorf("hint for another error: %q", got)
	}
}

// moveResult calls handleMoveObject against an unreachable system, so any
// refusal it returns was made before the WebSocket was opened.
func moveResult(t *testing.T, cfg *Config, args map[string]any) (string, bool) {
	t.Helper()
	cfg.BaseURL, cfg.Username, cfg.Password, cfg.Client, cfg.Language = "http://127.0.0.1:1", "u", "p", "001", "EN"
	res, err := NewServer(cfg).handleMoveObject(context.Background(), newRequest(args))
	if err != nil {
		t.Fatal(err)
	}
	return res.Content[0].(mcp.TextContent).Text, res.IsError
}

// A move with a transport changes a transportable object, so it needs
// --allow-transportable-edits like every other write with a transport.
func TestHandleMoveObject_TransportNeedsTransportableEdits(t *testing.T) {
	text, isErr := moveResult(t, &Config{EnableTransports: true}, map[string]any{
		"object_type": "CLAS", "object_name": "ZCL_DEMO", "new_package": "ZPACKAGE", "transport": "A4HK900001",
	})
	if !isErr || !strings.Contains(text, "editing transportable objects is disabled") || strings.Contains(text, "WebSocket") {
		t.Errorf("result = %q, want the transportable-edit refusal before any WebSocket", text)
	}
}

// A local ($) package cannot be recorded in a request. The move is refused
// before it happens, not reported as a failure after the object has moved.
func TestHandleMoveObject_TransportWithLocalPackageRefused(t *testing.T) {
	for _, pkg := range []string{"$TMP", "$zdemo"} {
		text, isErr := moveResult(t, &Config{EnableTransports: true, AllowTransportableEdits: true}, map[string]any{
			"object_type": "CLAS", "object_name": "ZCL_DEMO", "new_package": pkg, "transport": "A4HK900001",
		})
		if !isErr || !strings.Contains(text, "local package") || strings.Contains(text, "WebSocket") {
			t.Errorf("%s: result = %q, want the local-package refusal before any WebSocket", pkg, text)
		}
	}
}
