package osd

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// ErrNotOSD is returned when a PID is not the binary vsp started.
var ErrNotOSD = errors.New("osd: process is not the osd binary vsp started")

// Start launches `binary up [--layer L]...` detached from vsp, in the
// instance's cwd, with env, logging to the instance's osd.log. The returned
// channel closes when the process exits while vsp is still running.
func Start(binary string, layers []string, inst Instance, env []string) (*os.Process, <-chan struct{}, error) {
	args := []string{"up"}
	for _, l := range layers {
		args = append(args, "--layer", l)
	}
	log, err := os.OpenFile(inst.LogPath(), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, nil, err
	}
	defer log.Close()
	cmd := exec.Command(binary, args...)
	cmd.Dir = inst.CwdDir()
	cmd.Env = env
	cmd.Stdin = nil
	cmd.Stdout = log
	cmd.Stderr = log
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	return cmd.Process, exited, nil
}

// VerifyOSD checks that pid runs binary. On Linux it reads /proc/<pid>/exe
// and /proc/<pid>/cmdline; elsewhere it asks the OS on a best-effort basis.
func VerifyOSD(pid int, binary string) error {
	want, err := canonical(binary)
	if err != nil {
		return err
	}
	return verifyProcess(pid, want)
}

func canonical(p string) (string, error) {
	a, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(a); err == nil {
		return r, nil
	}
	return a, nil
}

// guardSignal checks that pid still runs binary and still has the start time
// recorded at up. Linux makes this check while holding the pidfd; macOS and
// the BSDs, which have no pidfd, make it immediately before each signal. The
// start time is what tells a stale record from a later process started from
// the same exec path.
func guardSignal(pid int, binary, procStart string) error {
	if procStart == "" {
		return fmt.Errorf("%w: state.json has no process start time for pid %d; stop it yourself", ErrNotOSD, pid)
	}
	if err := VerifyOSD(pid, binary); err != nil {
		return err
	}
	got, err := ProcStartTime(pid)
	if err != nil {
		return fmt.Errorf("%w: pid %d: start time: %v", ErrNotOSD, pid, err)
	}
	if got != procStart {
		return fmt.Errorf("%w: pid %d started at %q, not %q: the PID was reused", ErrNotOSD, pid, got, procStart)
	}
	return nil
}

// StopChild ends a process this vsp started and still holds: a kill through
// its *os.Process, which cannot hit a reused PID before the child is reaped.
// It waits up to grace for exited to close.
func StopChild(proc *os.Process, exited <-chan struct{}, grace time.Duration) error {
	select {
	case <-exited:
		return nil
	default:
	}
	if err := proc.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return fmt.Errorf("osd: kill child %d: %w", proc.Pid, err)
	}
	select {
	case <-exited:
		return nil
	case <-time.After(grace):
		return fmt.Errorf("osd: child %d did not exit after kill", proc.Pid)
	}
}
