//go:build unix && !linux

package procreap

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/runenv"
)

// processCWDs resolves each pid's working directory. Outside Linux there is no
// /proc to read, so one batched lsof call answers for the whole candidate set.
func processCWDs(pids []int) (map[int]string, error) {
	if len(pids) == 0 {
		return nil, nil
	}
	return lsofCWDs(pids)
}

// runMarkedPIDs returns the pids whose environment names runID in
// runenv.RunIDVar. ps leaves out an environment it may not read; macOS hides
// the environment of its own system binaries.
func runMarkedPIDs(pids []int, runID string) (map[int]bool, error) {
	showEnvironment := "-e"
	if runtime.GOOS == "darwin" {
		showEnvironment = "-E"
	}
	ctx, cancel := context.WithTimeout(context.Background(), cwdLookupTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, psExecutable(), showEnvironment, "-ax", "-ww", "-o", "pid=,command=")
	cmd.Env = cEnv()
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("read process environments: %w", err)
	}
	marker := runenv.RunIDVar + "=" + runID
	marked := make(map[int]bool)
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || !slices.Contains(fields[1:], marker) {
			continue
		}
		if pid, err := strconv.Atoi(fields[0]); err == nil && slices.Contains(pids, pid) {
			marked[pid] = true
		}
	}
	return marked, nil
}
