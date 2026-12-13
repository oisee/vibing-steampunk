// Package mcpexttest supplies a recording fake Env and checks extensions
// against the same registration and read-only routing as vsp.Run.
package mcpexttest

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/oisee/vibing-steampunk/internal/mcp"
	"github.com/oisee/vibing-steampunk/pkg/mcpext"
)

// ADTCall and RFCCall record every attempted request, including ones a test
// handler later rejects. They never perform network I/O.
type ADTCall struct{ Request mcpext.Request }
type RFCCall struct {
	FM     string
	Params map[string]any
}

type Env struct {
	ADTFunc    func(context.Context, mcpext.Request) (*mcpext.Response, error)
	RFCFunc    func(context.Context, string, map[string]any) (map[string]any, error)
	JobFunc    func(context.Context, mcpext.JobRequest) (*mcpext.JobResult, error)
	SystemInfo mcpext.SystemInfo
	Settings   map[string]json.RawMessage
	mu         sync.Mutex
	ADTCalls   []ADTCall
	RFCCalls   []RFCCall
	Jobs       []mcpext.JobRequest
	Logs       []string
}

func (e *Env) ADT(ctx context.Context, req mcpext.Request) (*mcpext.Response, error) {
	e.mu.Lock()
	e.ADTCalls = append(e.ADTCalls, ADTCall{req})
	e.mu.Unlock()
	if e.ADTFunc == nil {
		return nil, fmt.Errorf("mcpexttest: no ADT configured")
	}
	return e.ADTFunc(ctx, req)
}
func (e *Env) RFC(ctx context.Context, fm string, params map[string]any) (map[string]any, error) {
	e.mu.Lock()
	e.RFCCalls = append(e.RFCCalls, RFCCall{fm, params})
	e.mu.Unlock()
	if e.RFCFunc == nil {
		return nil, fmt.Errorf("mcpexttest: no RFC configured")
	}
	return e.RFCFunc(ctx, fm, params)
}
func (e *Env) RunJob(ctx context.Context, job mcpext.JobRequest) (*mcpext.JobResult, error) {
	e.mu.Lock()
	e.Jobs = append(e.Jobs, job)
	e.mu.Unlock()
	if e.JobFunc == nil {
		return nil, fmt.Errorf("mcpexttest: no job configured")
	}
	return e.JobFunc(ctx, job)
}
func (e *Env) System() mcpext.SystemInfo { return e.SystemInfo }
func (e *Env) Setting(key string) (json.RawMessage, bool) {
	v, ok := e.Settings[key]
	return append(json.RawMessage(nil), v...), ok
}
func (e *Env) Logf(format string, args ...any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.Logs = append(e.Logs, fmt.Sprintf(format, args...))
}

// Check puts extensions through the core's rules:
//   - they are accepted by vsp.Run: complete actions, no conflict with each
//     other or with a built-in action or type;
//   - under --read-only every Mutate and Execute action is refused before its
//     handler runs;
//   - SAP(action="help", target=<name>) answers with each action;
//   - SAP(action="help") lists them.
//
// No SAP system is needed: nothing reaches one.
func Check(t testing.TB, exts ...mcpext.Extension) {
	t.Helper()
	if err := mcp.ValidateExtensions(exts); err != nil {
		t.Fatalf("vsp.Run would refuse these extensions: %v", err)
	}

	calls := map[string]int{}
	var mu sync.Mutex
	counted := make([]mcpext.Extension, len(exts))
	for i, ext := range exts {
		counted[i] = countingExtension{Extension: ext, count: func(key string) {
			mu.Lock()
			defer mu.Unlock()
			calls[key]++
		}}
	}
	// No SAP behind this address: a request that got out would fail, not
	// change anything.
	srv := mcp.NewServer(&mcp.Config{BaseURL: "http://127.0.0.1:1", Username: "u", Password: "p", Client: "000",
		Mode: "hyperfocused", ReadOnly: true, Extensions: counted})
	call := func(args map[string]any) *mcpgo.CallToolResult {
		tool, ok := srv.GetMCPServer().ListTools()["SAP"]
		if !ok {
			t.Fatal("mcpexttest: the server has no SAP tool")
		}
		res, err := tool.Handler(context.Background(), mcpgo.CallToolRequest{Params: mcpgo.CallToolParams{Name: "SAP", Arguments: args}})
		if err != nil {
			t.Fatalf("SAP %v: %v", args, err)
		}
		return res
	}

	for _, ext := range exts {
		for _, a := range ext.Actions() {
			if a.Class == mcpext.Read {
				continue
			}
			args := map[string]any{"action": a.Action}
			if a.Type != "" {
				args["target"] = a.Type + " ZMCPEXTTEST"
			}
			res := call(args)
			mu.Lock()
			n := calls[ext.Name()+" "+a.Key()]
			mu.Unlock()
			if !res.IsError || n != 0 {
				t.Errorf("%s %s (%s): under --read-only it must be refused before the handler runs; error=%t, handler ran %d times",
					ext.Name(), a.Key(), a.Class, res.IsError, n)
			}
		}
		help := text(call(map[string]any{"action": "help", "target": ext.Name()}))
		for _, a := range ext.Actions() {
			if !strings.Contains(help, fmt.Sprintf(`SAP(action="%s"`, a.Action)) {
				t.Errorf("%s: SAP(action=\"help\", target=%q) does not show %s", ext.Name(), ext.Name(), a.Key())
			}
		}
	}
	general := text(call(map[string]any{"action": "help"}))
	for _, ext := range exts {
		if !strings.Contains(general, ext.Name()) {
			t.Errorf("SAP(action=\"help\") does not list extension %s", ext.Name())
		}
	}
}

// countingExtension is an extension whose handlers only count their calls.
type countingExtension struct {
	mcpext.Extension
	count func(key string)
}

func (c countingExtension) Actions() []mcpext.Action {
	actions := c.Extension.Actions()
	out := make([]mcpext.Action, len(actions))
	for i, a := range actions {
		key := c.Extension.Name() + " " + a.Key()
		a.Handler = func(context.Context, mcpext.Env, string, map[string]any) (*mcpgo.CallToolResult, error) {
			c.count(key)
			return mcpgo.NewToolResultText("called"), nil
		}
		out[i] = a
	}
	return out
}

func text(res *mcpgo.CallToolResult) string {
	var sb strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(mcpgo.TextContent); ok {
			sb.WriteString(tc.Text)
		}
	}
	return sb.String()
}
