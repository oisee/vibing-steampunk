package osd

import (
	"fmt"
	"os"
	"strconv"
)

// verifyProcess requires /proc/<pid>/exe to be want. The cmdline is not
// consulted: any process can set its argv[0] to the osd path.
func verifyProcess(pid int, want string) error {
	if pid <= 1 {
		return fmt.Errorf("%w: pid %d", ErrNotOSD, pid)
	}
	exe, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
	if err != nil {
		return fmt.Errorf("%w: pid %d: %v", ErrNotOSD, pid, err)
	}
	if exe == want {
		return nil
	}
	if c, err := canonical(exe); err == nil && c == want {
		return nil
	}
	return fmt.Errorf("%w: pid %d runs %q, not %s", ErrNotOSD, pid, exe, want)
}
