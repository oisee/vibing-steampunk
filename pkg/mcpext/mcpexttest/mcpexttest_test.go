package mcpexttest

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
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

type demo struct{}

func (demo) Name() string { return "demo" }
func (demo) Help() string { return "A demo extension." }
func (demo) Actions() []mcpext.Action {
	h := func(ctx context.Context, env mcpext.Env, name string, params map[string]any) (*mcp.CallToolResult, error) {
		if _, err := env.ADT(ctx, mcpext.Request{Path: "/sap/bc/adt/programs/programs/" + strings.ToLower(name)}); err != nil {
			return nil, err
		}
		if v, ok := env.Setting("greeting"); ok {
			var g string
			_ = json.Unmarshal(v, &g)
			return mcpext.Text(g + " " + name), nil
		}
		return mcpext.Text("hello " + name), nil
	}
	return []mcpext.Action{
		{Action: "read", Type: "DEMOX", Class: mcpext.Read, Op: adt.OpRead, Handler: h},
		{Action: "edit", Type: "DEMOX", Class: mcpext.Mutate, Op: adt.OpUpdate, Handler: h},
		{Action: "run", Type: "DEMOX", Class: mcpext.Execute, Op: adt.OpWorkflow, Handler: h},
	}
}

func TestCheckPassesAWellBehavedExtension(t *testing.T) {
	Check(t, demo{})
}

// Check must fail a Read action whose handler tries to write.
func TestCheckFailsAReadActionThatWrites(t *testing.T) {
	rec := &recordingTB{TB: t}
	checkReadHandler(rec, readWriter{}, readWriter{}.Actions()[0])
	if len(rec.errors) == 0 || !strings.Contains(rec.errors[0], "ADT PUT") {
		t.Fatalf("Check passed a Read action that sends PUT: %v", rec.errors)
	}
}

type recordingTB struct {
	testing.TB
	errors []string
}

func (r *recordingTB) Helper() {}
func (r *recordingTB) Errorf(format string, args ...any) {
	r.errors = append(r.errors, strings.TrimSpace(strings.ReplaceAll(fmt.Sprintf(format, args...), "\n", " ")))
}

func TestFakeRecordsEveryAttempt(t *testing.T) {
	e := &Env{}
	a := readWriter{}.Actions()[0]
	_, _ = a.Handler(context.Background(), e, "ZX", nil)
	if len(e.ADTCalls) != 1 || e.ADTCalls[0].Request.Method != "PUT" || e.ADTCalls[0].Refused != nil {
		t.Fatalf("ungated fake: recorded calls: %#v", e.ADTCalls)
	}
	// Gated: the same core class rules as the server's Env.
	g := &Env{Action: a}
	_, err := a.Handler(context.Background(), g, "ZX", nil)
	if err == nil || len(g.ADTCalls) != 1 || g.ADTCalls[0].Refused == nil {
		t.Fatalf("gated fake let a Read action PUT: %v %#v", err, g.ADTCalls)
	}
	if _, err := g.RFC(context.Background(), "BAPI_USER_CHANGE", nil); err == nil {
		t.Error("gated fake let a Read action call BAPI_USER_CHANGE")
	}
	if _, err := g.RunJob(context.Background(), mcpext.JobRequest{Report: "ZX"}); err == nil {
		t.Error("gated fake let a Read action run a job")
	}
	x := &Env{Action: mcpext.Action{Class: mcpext.Execute, Op: adt.OpWorkflow}}
	if _, err := x.RFC(context.Background(), "TMS_TP_IMPORT", nil); err == nil {
		t.Error("gated fake let an Execute action import a transport")
	}
	if err := g.CreateObject(context.Background(), mcpext.CreateRequest{Type: "PROG/P", Name: "ZX", Package: "$TMP"}); err == nil {
		t.Error("gated fake let a Read action create an object")
	}
	if n := len(g.Refusals()); n != 4 {
		t.Errorf("Refusals() = %d lines, want 4", n)
	}
	m := &Env{Action: mcpext.Action{Class: mcpext.Mutate, Op: adt.OpUpdate}, WriteFunc: func(context.Context, WriteCall) error { return nil }}
	if _, err := m.WriteSource(context.Background(), mcpext.WriteRequest{Type: "PROG", Name: "ZX", Source: "REPORT zx."}); err != nil {
		t.Errorf("gated fake refused a Mutate action's WriteSource: %v", err)
	}
	if _, err := m.ADT(context.Background(), mcpext.Request{Method: "PUT", Path: "/sap/bc/adt/programs/programs/zx/source/main"}); err == nil {
		t.Error("gated fake let a Mutate action PUT through raw ADT")
	}
	if len(m.WriteCalls) != 1 || m.WriteCalls[0].Kind != "WriteSource" {
		t.Errorf("WriteCalls = %+v", m.WriteCalls)
	}

	srv := core.NewServer(&core.Config{BaseURL: "http://127.0.0.1:1", Username: "u", Password: "p", Client: "000", Extensions: []mcpext.Extension{readWriter{}}})
	tool := srv.GetMCPServer().ListTools()["SAP"]
	res, err := tool.Handler(context.Background(), mcp.CallToolRequest{Params: mcp.CallToolParams{Name: "SAP", Arguments: map[string]any{"action": "read", "target": "READWRITER ZX"}}})
	if err == nil && (res == nil || !res.IsError) {
		t.Fatal("READ action reached a write through the core Env")
	}
}

func TestFakeEnvServesAHandler(t *testing.T) {
	env := &Env{Settings: map[string]json.RawMessage{"greeting": json.RawMessage(`"servus"`)},
		ADTFunc: func(context.Context, mcpext.Request) (*mcpext.Response, error) {
			return &mcpext.Response{StatusCode: 200}, nil
		}}
	res, err := demo{}.Actions()[0].Handler(context.Background(), env, "ZX", nil)
	if err != nil || res.IsError || !strings.Contains(textOf(res), "servus ZX") {
		t.Fatalf("handler: %v %v", res, err)
	}
	env.Logf("n=%d", 1)
	if len(env.Logs) != 1 || env.Logs[0] != "n=1" {
		t.Errorf("Logs = %v", env.Logs)
	}
}

func textOf(res *mcp.CallToolResult) string { return text(res) }
