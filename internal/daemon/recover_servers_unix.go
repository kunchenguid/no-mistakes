//go:build !windows

package daemon

import (
	"errors"
	"fmt"
	"github.com/kunchenguid/no-mistakes/internal/agent"
	"syscall"
	"time"
)

// terminateOrphanProcessGroup sends SIGTERM then SIGKILL to the entire
// process group led by pid. Managed servers are spawned with Setpgid so
// their pgid equals their pid, and killing the group reaps any helper
// children (language servers, sub-shells) the server may have spawned.
func terminateOrphanProcessGroup(info agent.ServerPIDInfo) error {
	pid := info.PID
	pgid, err := syscall.Getpgid(pid)
	if err != nil {
		pgid = pid
	}
	signal := func(sig syscall.Signal) error {
		matches, err := orphanStartTimeMatches(info)
		if err != nil {
			if !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
				return err
			}
		} else if !matches {
			return fmt.Errorf("orphan pid %d was reused", pid)
		}
		return syscall.Kill(-pgid, sig)
	}
	if err := signal(syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("sigterm pgid %d: %w", pgid, err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(-pgid, 0); errors.Is(err, syscall.ESRCH) {
			return nil
		} else if err != nil {
			return fmt.Errorf("check pgid %d: %w", pgid, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := signal(syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("sigkill pgid %d: %w", pgid, err)
	}
	return nil
}
