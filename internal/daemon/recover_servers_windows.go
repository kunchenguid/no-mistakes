//go:build windows

package daemon

import (
	"fmt"
	"github.com/kunchenguid/no-mistakes/internal/agent"
	"os/exec"
	"strconv"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/winproc"
)

var taskkillProcessTree = func(pid int) ([]byte, error) {
	cmd := exec.Command("taskkill", "/PID", strconv.Itoa(pid), "/T", "/F")
	winproc.Harden(cmd)
	return cmd.CombinedOutput()
}

// terminateOrphanProcessGroup forcibly terminates the orphaned process tree.
func terminateOrphanProcessGroup(info agent.ServerPIDInfo) error {
	pid := info.PID
	out, err := taskkillProcessTree(pid)
	if err != nil {
		alive, runningErr := processRunningFunc(pid)
		if runningErr == nil && !alive {
			return nil
		}
		output := strings.TrimSpace(string(out))
		if output != "" {
			return fmt.Errorf("taskkill pid %d: %w: %s", pid, err, output)
		}
		return fmt.Errorf("taskkill pid %d: %w", pid, err)
	}
	return nil
}
