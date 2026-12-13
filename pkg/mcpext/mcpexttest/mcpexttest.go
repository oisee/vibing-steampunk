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
	"time"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/oisee/vibing-steampunk/internal/mcp"
	"github.com/oisee/vibing-steampunk/pkg/mcpext"
)

// ADTCall, RFCCall and JobCall record every attempted call, including ones
// the gate or a test handler rejects; Refused is the gate's refusal, if any.
// They never perform network I/O.
type ADTCall struct {
	Request mcpext.Request
	Refused error
}
type RFCCall struct {
	FM      string
	Params  map[string]any
	Refused error
}
type JobCall struct {
	Job     mcpext.JobRequest
	Refused error
}

// WriteCall records one typed write: Kind is CreateObject, WriteSource,
// Activate or Delete; Target the object it names.
type WriteCall struct {
	Kind, Target string
	Request      any
	Refused      error
}

// Env is a fake mcpext.Env for a handler's own tests. Set the funcs the
// handler uses; the rest answer "not configured".
//
// With Action set (its Class non-zero), the fake applies the core's class
// rules for that action -- the same functions the server's Env runs: raw ADT
// only GETs, HEADs and the core's read POSTs for every class; typed writes
// only for Mutate and Execute; for a Read action only the core's read
// function modules and no jobs; the RFC denylists for every class. The safety configuration (--read-only, --disallowed-ops,
// --allowed-packages, ...) is the server's and is not modelled here.
type Env struct {
	// UnimplementedEnv answers any Env method added later until this fake
	// implements it, so tests built on the fake keep compiling.
	mcpext.UnimplementedEnv
	Action  mcpext.Action
	ADTFunc func(context.Context, mcpext.Request) (*mcpext.Response, error)
	RFCFunc func(context.Context, string, map[string]any) (map[string]any, error)
	JobFunc func(context.Context, mcpext.JobRequest) (*mcpext.JobResult, error)
	// WriteFunc answers every typed write the gate lets through; nil answers
	// "not configured".
	WriteFunc  func(context.Context, WriteCall) error
	SystemInfo mcpext.SystemInfo
	Settings   map[string]json.RawMessage
	mu         sync.Mutex
	ADTCalls   []ADTCall
	RFCCalls   []RFCCall
	JobCalls   []JobCall
	WriteCalls []WriteCall
	Logs       []string
}

func (e *Env) gated() bool { return e.Action.Class != 0 }

func (e *Env) ADT(ctx context.Context, req mcpext.Request) (*mcpext.Response, error) {
	var refused error
	if e.gated() {
		refused = mcp.CheckExtensionADT(e.Action, req)
	}
	e.mu.Lock()
	e.ADTCalls = append(e.ADTCalls, ADTCall{req, refused})
	e.mu.Unlock()
	if refused != nil {
		return nil, refused
	}
	if e.ADTFunc == nil {
		return nil, fmt.Errorf("mcpexttest: no ADT configured")
	}
	return e.ADTFunc(ctx, req)
}

func (e *Env) RFC(ctx context.Context, fm string, params map[string]any) (map[string]any, error) {
	var refused error
	if e.gated() {
		refused = mcp.CheckExtensionRFC(e.Action, fm)
	}
	e.mu.Lock()
	e.RFCCalls = append(e.RFCCalls, RFCCall{fm, params, refused})
	e.mu.Unlock()
	if refused != nil {
		return nil, refused
	}
	if e.RFCFunc == nil {
		return nil, fmt.Errorf("mcpexttest: no RFC configured")
	}
	return e.RFCFunc(ctx, fm, params)
}

func (e *Env) RunJob(ctx context.Context, job mcpext.JobRequest) (*mcpext.JobResult, error) {
	var refused error
	if e.gated() {
		refused = mcp.CheckExtensionJob(e.Action, job)
	}
	e.mu.Lock()
	e.JobCalls = append(e.JobCalls, JobCall{job, refused})
	e.mu.Unlock()
	if refused != nil {
		return nil, refused
	}
	if e.JobFunc == nil {
		return nil, fmt.Errorf("mcpexttest: no job configured")
	}
	return e.JobFunc(ctx, job)
}

func (e *Env) write(ctx context.Context, c WriteCall) error {
	if e.gated() {
		c.Refused = mcp.CheckExtensionMutation(e.Action, c.Kind)
	}
	e.mu.Lock()
	e.WriteCalls = append(e.WriteCalls, c)
	e.mu.Unlock()
	if c.Refused != nil {
		return c.Refused
	}
	if e.WriteFunc == nil {
		return fmt.Errorf("mcpexttest: no writes configured")
	}
	return e.WriteFunc(ctx, c)
}

func (e *Env) CreateObject(ctx context.Context, req mcpext.CreateRequest) error {
	return e.write(ctx, WriteCall{Kind: "CreateObject", Target: req.Type + " " + req.Name, Request: req})
}

func (e *Env) WriteSource(ctx context.Context, req mcpext.WriteRequest) (*mcpext.WriteResult, error) {
	if err := e.write(ctx, WriteCall{Kind: "WriteSource", Target: req.Type + " " + req.Name, Request: req}); err != nil {
		return nil, err
	}
	return &mcpext.WriteResult{Success: true, Mode: req.Mode}, nil
}

func (e *Env) Activate(ctx context.Context, objectURL, name string) (*mcpext.ActivateResult, error) {
	if err := e.write(ctx, WriteCall{Kind: "Activate", Target: objectURL}); err != nil {
		return nil, err
	}
	return &mcpext.ActivateResult{Success: true}, nil
}

func (e *Env) Delete(ctx context.Context, objectURL, transport string) error {
	return e.write(ctx, WriteCall{Kind: "Delete", Target: objectURL})
}

// Refusals lists every call the gate refused, one line each.
func (e *Env) Refusals() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []string
	for _, c := range e.ADTCalls {
		if c.Refused != nil {
			out = append(out, fmt.Sprintf("ADT %s %s: %v", c.Request.Method, c.Request.Path, c.Refused))
		}
	}
	for _, c := range e.RFCCalls {
		if c.Refused != nil {
			out = append(out, fmt.Sprintf("RFC %s: %v", c.FM, c.Refused))
		}
	}
	for _, c := range e.WriteCalls {
		if c.Refused != nil {
			out = append(out, fmt.Sprintf("%s %s: %v", c.Kind, c.Target, c.Refused))
		}
	}
	for _, c := range e.JobCalls {
		if c.Refused != nil {
			out = append(out, fmt.Sprintf("RunJob %s: %v", c.Job.Report, c.Refused))
		}
	}
	return out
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
//   - every Read action's handler, run once on a gated fake Env (empty
//     params, empty answers), attempts no call the core refuses a Read
//     action: no write, no non-read function module, no job;
//   - SAP(action="help", target=<name>) answers with each action;
//   - SAP(action="help") lists them.
//
// No SAP system is needed: nothing reaches one. The Read check is as good
// as the path the handler takes with empty input; test the others yourself
// with a gated Env.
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
				checkReadHandler(t, ext, a)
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

// checkReadHandler runs a Read action's handler once on a gated fake Env
// whose ADT and RFC answer empty, and fails on any call the gate refused.
func checkReadHandler(t testing.TB, ext mcpext.Extension, a mcpext.Action) {
	t.Helper()
	env := &Env{Action: a,
		ADTFunc: func(context.Context, mcpext.Request) (*mcpext.Response, error) {
			return &mcpext.Response{StatusCode: 200}, nil
		},
		RFCFunc: func(context.Context, string, map[string]any) (map[string]any, error) { return map[string]any{}, nil },
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("%s %s (READ): the handler panicked on empty input: %v", ext.Name(), a.Key(), r)
			}
		}()
		_, _ = a.Handler(ctx, env, "ZMCPEXTTEST", map[string]any{})
	}()
	for _, r := range env.Refusals() {
		t.Errorf("%s %s (READ): the handler attempted a call a Read action may not make: %s", ext.Name(), a.Key(), r)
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
