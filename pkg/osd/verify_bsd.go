//go:build unix && !linux

package osd

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// verifyProcess is best effort outside Linux: it asks ps for the command.
func verifyProcess(pid int, want string) error {
	if pid <= 1 {
		return fmt.Errorf("%w: pid %d", ErrNotOSD, pid)
	}
	out, err := exec.Command("ps", "-o", "comm=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return fmt.Errorf("%w: pid %d: %v", ErrNotOSD, pid, err)
	}
	comm := strings.TrimSpace(string(out))
	if comm == want {
		return nil
	}
	if c, err := canonical(comm); err == nil && c == want {
		return nil
	}
	return fmt.Errorf("%w: pid %d runs %q, not %s", ErrNotOSD, pid, comm, want)
}

// ProcStartTime is ps's lstart (to the second) in the C locale.
func ProcStartTime(pid int) (string, error) {
	cmd := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(pid))
	cmd.Env = append(os.Environ(), "LC_ALL=C", "TZ=UTC")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	s := strings.Join(strings.Fields(string(out)), " ")
	if s == "" {
		return "", fmt.Errorf("no start time for pid %d", pid)
	}
	return s, nil
}
