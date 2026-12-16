//go:build unix

package osd

import (
	"errors"
	"os/exec"
	"testing"
	"time"
)

// A PID that is not the osd binary vsp started is never signalled.
func TestStopRefusesAPidThatIsNotOSD(t *testing.T) {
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
	pid := cmd.Process.Pid

	fake := t.TempDir() + "/osd-linux-x64"
	if err := VerifyOSD(pid, fake); !errors.Is(err, ErrNotOSD) {
		t.Fatalf("VerifyOSD accepted sleep as osd: %v", err)
	}
	if err := Stop(pid, fake, startOf(t, pid), time.Second); !errors.Is(err, ErrNotOSD) {
		t.Fatalf("Stop: want ErrNotOSD, got %v", err)
	}
	select {
	case <-done:
		t.Fatal("Stop signalled a process that is not osd")
	case <-time.After(300 * time.Millisecond):
	}
	if !Alive(pid) {
		t.Fatal("process gone")
	}

	// The same process, named correctly, is verified and stopped.
	if err := VerifyOSD(pid, sleep); err != nil {
		t.Fatalf("VerifyOSD refused the right binary: %v", err)
	}
	if err := Stop(pid, sleep, startOf(t, pid), 5*time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not end the process")
	}
	if err := VerifyOSD(1, sleep); err == nil {
		t.Error("pid 1 verified")
	}
}
