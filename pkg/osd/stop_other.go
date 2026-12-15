//go:build !linux

package osd

import (
	"fmt"
	"time"
)

// Stop verifies pid is binary, then ends it: a polite signal first, a kill
// after grace. Outside Linux this is best effort: there is no pidfd, so a
// PID reused between the check and the signal cannot be ruled out; the
// check is repeated before the hard kill to narrow that window.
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
