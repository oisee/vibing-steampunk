package osd

import (
	"errors"
	"fmt"
	"time"

	"golang.org/x/sys/unix"
)

// ErrNoPidfd is returned on kernels without pidfd (before Linux 5.3): vsp
// will not signal a PID by number.
var ErrNoPidfd = errors.New("osd: this kernel has no pidfd (Linux 5.3+); refusing to signal a PID by number, stop the process yourself")

// openVerified opens a pidfd for pid and only then checks /proc/<pid>/exe.
// Every later signal goes through the fd, so it reaches the process that was
// verified, or fails once that process has exited; a reused PID is never hit.
// While the fd is held, the start time (/proc/<pid>/stat field 22) must equal
// procStart, recorded at up: a stale record cannot stop a later process
// started from the same exec path.
func openVerified(pid int, binary, procStart string) (int, error) {
	if pid <= 1 {
		return -1, fmt.Errorf("%w: pid %d", ErrNotOSD, pid)
	}
	fd, err := unix.PidfdOpen(pid, 0)
	if errors.Is(err, unix.ENOSYS) {
		return -1, ErrNoPidfd
	}
	if err != nil {
		return -1, fmt.Errorf("osd: pidfd for %d: %w", pid, err)
	}
	if err := guardSignal(pid, binary, procStart); err != nil {
		unix.Close(fd)
		return -1, err
	}
	// The verified exe must belong to the process the fd holds: if that
	// process exited between open and verify, the PID may be another's now.
	if err := signalFd(fd, 0); err != nil {
		unix.Close(fd)
		return -1, fmt.Errorf("%w: pid %d exited while it was verified", ErrNotOSD, pid)
	}
	return fd, nil
}

func signalFd(fd int, sig unix.Signal) error {
	return unix.PidfdSendSignal(fd, sig, nil, 0)
}

// Stop verifies pid is binary, started at procStart, while holding a pidfd
// for it, then ends it through that fd: SIGTERM, then SIGKILL after grace. A process that has
// already exited is not an error.
func Stop(pid int, binary, procStart string, grace time.Duration) error {
	fd, err := openVerified(pid, binary, procStart)
	if errors.Is(err, unix.ESRCH) {
		return nil
	}
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if err := signalFd(fd, unix.SIGTERM); err != nil {
		if errors.Is(err, unix.ESRCH) {
			return nil
		}
		return fmt.Errorf("osd: SIGTERM %d: %w", pid, err)
	}
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if signalFd(fd, 0) != nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := signalFd(fd, unix.SIGKILL); err != nil && !errors.Is(err, unix.ESRCH) {
		return fmt.Errorf("osd: SIGKILL %d: %w", pid, err)
	}
	return nil
}
