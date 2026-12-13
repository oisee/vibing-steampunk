package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/oisee/vibing-steampunk/pkg/adt"
	"github.com/oisee/vibing-steampunk/pkg/mcpext"
)

type gateExtension struct{ action mcpext.Action }

func (g gateExtension) Name() string             { return "gateext" }
func (g gateExtension) Help() string             { return "gate test" }
func (g gateExtension) Actions() []mcpext.Action { return []mcpext.Action{g.action} }

func gateAction(class mcpext.Class, op adt.OperationType, handler mcpext.Handler) mcpext.Action {
	return mcpext.Action{Action: "read", Type: "GATEX", Class: class, Op: op, Handler: handler}
}

func TestExtensionReadEnvRefusesWritesAndNonReadRFC(t *testing.T) {
	for _, req := range []mcpext.Request{{Method: "PUT", Path: "/sap/bc/adt/programs/programs/zx"}, {Method: "POST", Path: "/sap/bc/adt/programs/programs/zx"}} {
		s := newExtensionServer(t, false, gateExtension{gateAction(mcpext.Read, adt.OpRead, func(ctx context.Context, e mcpext.Env, _ string, _ map[string]any) (*mcp.CallToolResult, error) {
			_, err := e.ADT(ctx, req)
			return nil, err
		})})
		_, _, err := s.routeExtensionAction(context.Background(), "read", "GATEX", "ZX", nil)
		if err == nil || !strings.Contains(err.Error(), "refuses") {
			t.Errorf("%s: %v", req.Method, err)
		}
	}
	s := newExtensionServer(t, false, gateExtension{gateAction(mcpext.Read, adt.OpRead, func(ctx context.Context, e mcpext.Env, _ string, _ map[string]any) (*mcp.CallToolResult, error) {
		_, err := e.RFC(ctx, "BAPI_USER_CHANGE", nil)
		return nil, err
	})})
	_, _, err := s.routeExtensionAction(context.Background(), "read", "GATEX", "ZX", nil)
	if err == nil || !strings.Contains(err.Error(), "refuses") {
		t.Errorf("RFC: %v", err)
	}
}

func TestExtensionPackageGateFailsClosed(t *testing.T) {
	for _, req := range []mcpext.Request{
		{Method: "POST", Path: "/sap/bc/adt/programs/programs", Package: "ZOUT"},
		{Method: "PUT", Path: "/sap/bc/adt/programs/programs/zx"},
	} {
		var called bool
		op := adt.OpUpdate
		if req.Package != "" {
			op = adt.OpCreate
		}
		sap := newFakeSAP(t)
		s := NewServer(&Config{BaseURL: sap.srv.URL, Username: "u", Password: "p", Client: "001", AllowedPackages: []string{"ZIN"}, Extensions: []mcpext.Extension{gateExtension{gateAction(mcpext.Mutate, op, func(ctx context.Context, e mcpext.Env, _ string, _ map[string]any) (*mcp.CallToolResult, error) {
			called = true
			_, err := e.ADT(ctx, req)
			return nil, err
		})}}})
		_, _, err := s.routeExtensionAction(context.Background(), "read", "GATEX", "ZX", nil)
		if err == nil || !called {
			t.Errorf("%s: err=%v called=%t", req.Method, err, called)
		}
		if got := sap.take(); len(got) != 0 {
			t.Errorf("%s: package refusal sent %d wire requests", req.Method, len(got))
		}
	}
}

func TestExtensionRFCDeniesTransportImportsForEveryClass(t *testing.T) {
	for _, fm := range []string{"CTS_API_IMPORT_CHANGE_REQUEST", "TMS_MGR_IMPORT_TR_REQUEST", "TMS_TP_IMPORT", "TMS_OTHER_IMPORT_X"} {
		for _, class := range []mcpext.Class{mcpext.Read, mcpext.Mutate, mcpext.Execute} {
			s := newExtensionServer(t, false)
			e := serverEnv{s: s, action: mcpext.Action{Class: class, Op: adt.OpWorkflow}}
			_, err := e.RFC(context.Background(), fm, nil)
			if err == nil || !strings.Contains(err.Error(), "never run") {
				t.Errorf("%s %s: %v", class, fm, err)
			}
		}
	}
}

func TestExtensionFreeSQLAndJobRefusedBeforeDial(t *testing.T) {
	sap := newFakeSAP(t)
	s := NewServer(&Config{BaseURL: sap.srv.URL, Username: "u", Password: "p", Client: "001", BlockFreeSQL: true, ReadOnly: true})
	read := serverEnv{s: s, action: mcpext.Action{Class: mcpext.Read, Op: adt.OpRead}}
	_, err := read.RFC(context.Background(), "RFC_READ_TABLE", map[string]any{"OPTIONS": []any{map[string]any{"TEXT": "A = 1"}}})
	if err == nil {
		t.Fatal("free SQL was allowed")
	}
	exec := serverEnv{s: s, action: mcpext.Action{Class: mcpext.Execute, Op: adt.OpWorkflow}}
	_, err = exec.RunJob(context.Background(), mcpext.JobRequest{Report: "ZX"})
	if err == nil {
		t.Fatal("job was allowed")
	}
}

func TestExtensionRFCChecksDeclaredOperationBeforeDial(t *testing.T) {
	sap := newFakeSAP(t)
	s := NewServer(&Config{BaseURL: sap.srv.URL, Username: "u", Password: "p", Client: "001", DisallowedOps: "U"})
	e := serverEnv{s: s, action: mcpext.Action{Class: mcpext.Mutate, Op: adt.OpUpdate}}
	_, err := e.RFC(context.Background(), "BAPI_USER_CHANGE", nil)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "operation") {
		t.Errorf("declared op refusal: %v", err)
	}
}
