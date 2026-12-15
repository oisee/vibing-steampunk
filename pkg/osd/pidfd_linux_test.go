package osd

import (
	"errors"
	"os/exec"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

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

// A pidfd opened and verified for one process can never signal another: once
// that process has exited and been reaped, a signal through the fd fails
// with ESRCH instead of reaching whatever holds the PID next.
func TestPidfdSignalAfterExitFails(t *testing.T) {
	cmd, sleep, done := startSleep(t)
	fd, err := openVerified(cmd.Process.Pid, sleep)
	if errors.Is(err, ErrNoPidfd) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if err := signalFd(fd, 0); err != nil {
		t.Fatalf("live process: %v", err)
	}
	_ = cmd.Process.Kill()
	<-done
	if err := signalFd(fd, unix.SIGTERM); !errors.Is(err, unix.ESRCH) {
		t.Fatalf("signal through a stale pidfd: want ESRCH, got %v", err)
	}
	if err := Stop(cmd.Process.Pid, sleep, time.Second); err != nil && !errors.Is(err, ErrNotOSD) {
		t.Errorf("Stop on an exited pid: %v", err)
	}
}

// openVerified refuses a live process that is not the binary, and Stop ends
// the one that is, through its pidfd.
func TestStopThroughPidfd(t *testing.T) {
	cmd, sleep, done := startSleep(t)
	if _, err := openVerified(cmd.Process.Pid, "/nonexistent/osd-linux-x64"); !errors.Is(err, ErrNotOSD) {
		t.Fatalf("want ErrNotOSD, got %v", err)
	}
	if err := Stop(cmd.Process.Pid, sleep, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("not stopped")
	}
}

func TestStopChild(t *testing.T) {
	cmd, _, done := startSleep(t)
	if err := StopChild(cmd.Process, done, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	default:
		t.Fatal("StopChild returned before the child exited")
	}
	if err := StopChild(cmd.Process, done, time.Second); err != nil {
		t.Errorf("second StopChild: %v", err)
	}
}
