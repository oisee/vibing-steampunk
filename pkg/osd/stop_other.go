//go:build unix && !linux

package osd

import (
	"fmt"
	"time"
)

// Stop ends pid if it is still the process vsp started: SIGTERM, then
// SIGKILL after grace. macOS and the BSDs have no pidfd, so the PID-reuse
// race is narrowed, not closed: immediately before each signal the
// executable and the start time recorded at up (procStart) are checked
// again. A new process would need the same PID, the same executable path
// and the same start second to be signalled.
func Stop(pid int, binary, procStart string, grace time.Duration) error {
	if procStart == "" {
		return fmt.Errorf("%w: state.json has no process start time for pid %d; stop it yourself", ErrNotOSD, pid)
	}
	if err := guardSignal(pid, binary, procStart); err != nil {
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
	if err := guardSignal(pid, binary, procStart); err != nil {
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
