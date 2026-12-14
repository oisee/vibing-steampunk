package osd

import (
	"bytes"
	"fmt"
	"os"
	"strconv"
)

func verifyProcess(pid int, want string) error {
	if pid <= 1 {
		return fmt.Errorf("%w: pid %d", ErrNotOSD, pid)
	}
	proc := "/proc/" + strconv.Itoa(pid)
	exe, exeErr := os.Readlink(proc + "/exe")
	if exeErr == nil {
		if c, err := canonical(exe); err == nil && c == want {
			return nil
		}
	}
	raw, err := os.ReadFile(proc + "/cmdline")
	if err != nil {
		return fmt.Errorf("%w: pid %d: %v", ErrNotOSD, pid, err)
	}
	argv0 := string(bytes.SplitN(raw, []byte{0}, 2)[0])
	if argv0 != "" {
		if c, err := canonical(argv0); err == nil && c == want {
			return nil
		}
	}
	return fmt.Errorf("%w: pid %d runs %q (exe %q), not %s", ErrNotOSD, pid, argv0, exe, want)
}
