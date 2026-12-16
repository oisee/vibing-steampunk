package osd

import (
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A pidfd opened and verified for one process can never signal another: once
// that process has exited and been reaped, a signal through the fd fails
// with ESRCH instead of reaching whatever holds the PID next.
func TestPidfdSignalAfterExitFails(t *testing.T) {
	cmd, sleep, done := startSleep(t)
	fd, err := openVerified(cmd.Process.Pid, sleep, startOf(t, cmd.Process.Pid))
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
	if err := Stop(cmd.Process.Pid, sleep, "", time.Second); err != nil && !errors.Is(err, ErrNotOSD) {
		t.Errorf("Stop on an exited pid: %v", err)
	}
}

// A stale record (same exec path, a different start time: a later process
// started from the same staged binary) is refused while the pidfd is held,
// and nothing is signalled. A record without a start time is refused too.
func TestStopRefusesAStaleRecord(t *testing.T) {
	cmd, sleep, done := startSleep(t)
	pid := cmd.Process.Pid
	for rec, why := range map[string]string{startOf(t, pid) + "1": "reused", "": "no process start time"} {
		if err := Stop(pid, sleep, rec, time.Second); !errors.Is(err, ErrNotOSD) || !strings.Contains(err.Error(), why) {
			t.Fatalf("record %q: want ErrNotOSD saying %q, got %v", rec, why, err)
		}
	}
	select {
	case <-done:
		t.Fatal("a stale record stopped the process")
	case <-time.After(200 * time.Millisecond):
	}
}

// openVerified refuses a live process that is not the binary, and Stop ends
// the one that is, through its pidfd.
func TestStopThroughPidfd(t *testing.T) {
	cmd, sleep, done := startSleep(t)
	if _, err := openVerified(cmd.Process.Pid, "/nonexistent/osd-linux-x64", startOf(t, cmd.Process.Pid)); !errors.Is(err, ErrNotOSD) {
		t.Fatalf("want ErrNotOSD, got %v", err)
	}
	if err := Stop(cmd.Process.Pid, sleep, startOf(t, cmd.Process.Pid), 5*time.Second); err != nil {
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
