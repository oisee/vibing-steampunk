package mcpexttest

import (
	"context"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	core "github.com/oisee/vibing-steampunk/internal/mcp"
	"github.com/oisee/vibing-steampunk/pkg/adt"
	"github.com/oisee/vibing-steampunk/pkg/mcpext"
)

type readWriter struct{}

func (readWriter) Name() string { return "readwriter" }
func (readWriter) Help() string { return "read writer test" }
func (readWriter) Actions() []mcpext.Action {
	return []mcpext.Action{{Action: "read", Type: "READWRITER", Class: mcpext.Read, Op: adt.OpRead, Handler: func(ctx context.Context, e mcpext.Env, _ string, _ map[string]any) (*mcp.CallToolResult, error) {
		_, err := e.ADT(ctx, mcpext.Request{Method: "PUT", Path: "/sap/bc/adt/programs/programs/zx"})
		return nil, err
	}}}
}

func TestFakeRecordsEveryAttempt(t *testing.T) {
	e := &Env{}
	a := readWriter{}.Actions()[0]
	_, _ = a.Handler(context.Background(), e, "ZX", nil)
	if len(e.ADTCalls) != 1 || e.ADTCalls[0].Request.Method != "PUT" {
		t.Fatalf("recorded calls: %#v", e.ADTCalls)
	}
	srv := core.NewServer(&core.Config{BaseURL: "http://127.0.0.1:1", Username: "u", Password: "p", Client: "000", Extensions: []mcpext.Extension{readWriter{}}})
	tool := srv.GetMCPServer().ListTools()["SAP"]
	res, err := tool.Handler(context.Background(), mcp.CallToolRequest{Params: mcp.CallToolParams{Name: "SAP", Arguments: map[string]any{"action": "read", "target": "READWRITER ZX"}}})
	if err == nil && (res == nil || !res.IsError) {
		t.Fatal("READ action reached a write through the core Env")
	}
}
