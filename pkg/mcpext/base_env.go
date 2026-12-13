package mcpext

import (
	"context"
	"encoding/json"
	"errors"
)

// ErrNotImplemented is what UnimplementedEnv answers.
var ErrNotImplemented = errors.New("mcpext: not implemented by this Env")

// UnimplementedEnv answers every Env method with ErrNotImplemented (or the
// zero value). A third-party Env -- a test double, an adapter -- embeds it,
// so that a method added to Env in a later v0 release does not break its
// build:
//
//	type myEnv struct {
//		mcpext.UnimplementedEnv
//		// override what you use
//	}
//
// The additive-only promise of v0 holds for callers of Env; implementations
// are kept building by embedding this type (or mcpexttest.Env).
type UnimplementedEnv struct{}

func (UnimplementedEnv) ADT(context.Context, Request) (*Response, error) {
	return nil, ErrNotImplemented
}

func (UnimplementedEnv) CreateObject(context.Context, CreateRequest) error { return ErrNotImplemented }

func (UnimplementedEnv) WriteSource(context.Context, WriteRequest) (*WriteResult, error) {
	return nil, ErrNotImplemented
}

func (UnimplementedEnv) Activate(context.Context, string, string) (*ActivateResult, error) {
	return nil, ErrNotImplemented
}

func (UnimplementedEnv) Delete(context.Context, string, string) error { return ErrNotImplemented }

func (UnimplementedEnv) RFC(context.Context, string, map[string]any) (map[string]any, error) {
	return nil, ErrNotImplemented
}

func (UnimplementedEnv) RunJob(context.Context, JobRequest) (*JobResult, error) {
	return nil, ErrNotImplemented
}

func (UnimplementedEnv) System() SystemInfo { return SystemInfo{} }

func (UnimplementedEnv) Setting(string) (json.RawMessage, bool) { return nil, false }

func (UnimplementedEnv) Logf(string, ...any) {}

var _ Env = UnimplementedEnv{}
