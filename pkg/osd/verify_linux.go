package osd

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// ProcStartTime is field 22 of /proc/<pid>/stat: start time in clock ticks
// since boot.
func ProcStartTime(pid int) (string, error) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return "", err
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return "", fmt.Errorf("unparsable /proc/%d/stat", pid)
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 20 {
		return "", fmt.Errorf("short /proc/%d/stat", pid)
	}
	return f[19], nil
}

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
