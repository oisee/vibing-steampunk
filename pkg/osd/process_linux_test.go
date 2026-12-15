package osd

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// A reused PID whose argv[0] claims the osd exec path is not osd: Linux
// trusts /proc/<pid>/exe only.
func TestVerifyIgnoresASpoofedCmdline(t *testing.T) {
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("no sleep binary")
	}
	fake := filepath.Join(t.TempDir(), "run-1", "osd-linux-x64")
	_ = os.MkdirAll(filepath.Dir(fake), 0o700)
	if err := os.WriteFile(fake, []byte("x"), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(sleep, "30")
	cmd.Args[0] = fake // argv[0] is the osd path; the executable is sleep
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-done })
	time.Sleep(50 * time.Millisecond)

	if raw, _ := os.ReadFile("/proc/" + strconv.Itoa(cmd.Process.Pid) + "/cmdline"); len(raw) == 0 || string(raw[:len(fake)]) != fake {
		t.Fatalf("setup: cmdline is %q", raw)
	}
	if err := VerifyOSD(cmd.Process.Pid, fake); !errors.Is(err, ErrNotOSD) {
		t.Fatalf("a spoofed argv[0] passed: %v", err)
	}
	if err := Stop(cmd.Process.Pid, fake, startOf(t, cmd.Process.Pid), time.Second); !errors.Is(err, ErrNotOSD) {
		t.Fatalf("Stop: %v", err)
	}
	select {
	case <-done:
		t.Fatal("signalled a process that is not osd")
	case <-time.After(200 * time.Millisecond):
	}
}
