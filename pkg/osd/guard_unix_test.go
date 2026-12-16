//go:build unix

package osd

import (
	"errors"
	"os/exec"
	"testing"
)

func startOf(t *testing.T, pid int) string {
	t.Helper()
	s, err := ProcStartTime(pid)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// guardSignal is what macOS and the BSDs check before each signal: the exe
// and the start time recorded at up. A PID whose start time differs (a
// reused PID) is refused, even when the exe matches.
func TestGuardSignalChecksTheStartTime(t *testing.T) {
	cmd, sleep, _ := startSleep(t)
	pid := cmd.Process.Pid
	start := startOf(t, pid)
	if start == "" {
		t.Fatal("empty start time")
	}
	if again := startOf(t, pid); again != start {
		t.Fatalf("start time not stable: %q then %q", start, again)
	}
	if err := guardSignal(pid, sleep, start); err != nil {
		t.Fatalf("the right process refused: %v", err)
	}
	if err := guardSignal(pid, sleep, start+"0"); !errors.Is(err, ErrNotOSD) {
		t.Fatalf("a different start time accepted: %v", err)
	}
	if err := guardSignal(pid, "/nonexistent/osd", start); !errors.Is(err, ErrNotOSD) {
		t.Fatalf("a different exe accepted: %v", err)
	}
}
func startSleep(t *testing.T) (*exec.Cmd, string, chan struct{}) {
	t.Helper()
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("no sleep binary")
	}
	cmd := exec.Command(sleep, "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-done })
	return cmd, sleep, done
}
