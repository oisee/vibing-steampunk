package mcpext

import (
	"context"
	"errors"
	"testing"
)

// An Env that embeds UnimplementedEnv and overrides one method still
// satisfies Env, and the rest answer ErrNotImplemented.
type oneMethodEnv struct{ UnimplementedEnv }

func (oneMethodEnv) System() SystemInfo { return SystemInfo{SID: "DEV"} }

func TestUnimplementedEnvKeepsImplementationsBuilding(t *testing.T) {
	var e Env = oneMethodEnv{}
	if e.System().SID != "DEV" {
		t.Error("override lost")
	}
	if _, err := e.ADT(context.Background(), Request{}); !errors.Is(err, ErrNotImplemented) {
		t.Errorf("ADT: %v", err)
	}
	if _, err := e.RFC(context.Background(), "RFC_PING", nil); !errors.Is(err, ErrNotImplemented) {
		t.Errorf("RFC: %v", err)
	}
	if _, err := e.RunJob(context.Background(), JobRequest{}); !errors.Is(err, ErrNotImplemented) {
		t.Errorf("RunJob: %v", err)
	}
	if _, ok := e.Setting("x"); ok {
		t.Error("Setting answered")
	}
	e.Logf("ignored")
}
