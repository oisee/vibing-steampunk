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

// Stop verifies pid is binary, then ends it: a polite signal first, a kill
// after grace. It never signals any other process.
func Stop(pid int, binary string, grace time.Duration) error {
	if err := VerifyOSD(pid, binary); err != nil {
		return err
	}
	if err := terminate(pid); err != nil {
		return err
	}
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if !Alive(pid) {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	// Re-check before the hard kill: the PID could have been reused.
	if err := VerifyOSD(pid, binary); err != nil {
		if !Alive(pid) {
			return nil
		}
		return err
	}
	if err := kill(pid); err != nil {
		return fmt.Errorf("osd: kill %d: %w", pid, err)
	}
	return nil
}
