//go:build windows

package osd

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP,
	}
}

// Alive reports whether pid exists and has not exited.
func Alive(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == 259 // STILL_ACTIVE
}

// verifyHandle checks the image of the process h refers to.
func verifyHandle(h windows.Handle, pid int, want string) error {
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return fmt.Errorf("%w: pid %d: %v", ErrNotOSD, pid, err)
	}
	got := windows.UTF16ToString(buf[:n])
	if c, err := canonical(got); err == nil && strings.EqualFold(c, want) {
		return nil
	}
	return fmt.Errorf("%w: pid %d runs %q, not %s", ErrNotOSD, pid, got, want)
}

func verifyProcess(pid int, want string) error {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return fmt.Errorf("%w: pid %d: %v", ErrNotOSD, pid, err)
	}
	defer windows.CloseHandle(h)
	return verifyHandle(h, pid, want)
}

// ProcStartTime is the process creation time, from GetProcessTimes.
func ProcStartTime(pid int) (string, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	return handleStartTime(h)
}

func handleStartTime(h windows.Handle) (string, error) {
	var c, e, k, u windows.Filetime
	if err := windows.GetProcessTimes(h, &c, &e, &k, &u); err != nil {
		return "", err
	}
	return strconv.FormatInt(c.Nanoseconds(), 10), nil
}

// Stop opens one handle (query, terminate, synchronize), verifies the image
// through that handle, and terminates and waits on that same handle: a
// handle names one process object, so a reused PID cannot be hit. Through
// the same handle the creation time must equal procStart, recorded at up, so
// a stale record cannot stop a later process started from the same exec
// path. A detached console process has no polite signal, so this is
// TerminateProcess.
func Stop(pid int, binary, procStart string, grace time.Duration) error {
	if procStart == "" {
		return fmt.Errorf("%w: state.json has no process start time for pid %d; stop it yourself", ErrNotOSD, pid)
	}
	want, err := canonical(binary)
	if err != nil {
		return err
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return fmt.Errorf("%w: pid %d: %v", ErrNotOSD, pid, err)
	}
	defer windows.CloseHandle(h)
	if err := verifyHandle(h, pid, want); err != nil {
		return err
	}
	got, err := handleStartTime(h)
	if err != nil {
		return fmt.Errorf("%w: pid %d: start time: %v", ErrNotOSD, pid, err)
	}
	if got != procStart {
		return fmt.Errorf("%w: pid %d started at %q, not %q: a stale record", ErrNotOSD, pid, got, procStart)
	}
	if err := windows.TerminateProcess(h, 1); err != nil {
		return fmt.Errorf("osd: terminate %d: %w", pid, err)
	}
	ev, err := windows.WaitForSingleObject(h, uint32(grace/time.Millisecond))
	if err != nil {
		return fmt.Errorf("osd: wait for %d: %w", pid, err)
	}
	if ev != windows.WAIT_OBJECT_0 {
		return fmt.Errorf("osd: pid %d did not exit within %s", pid, grace)
	}
	return nil
}
