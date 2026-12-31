//go:build linux

package procreap

import (
	"bytes"
	"fmt"
	"os"
	"strconv"

	"github.com/kunchenguid/no-mistakes/internal/runenv"
)

// processCWDs resolves each pid's working directory from /proc, which is both
// cheaper and more reliable than shelling out on Linux. A single process that
// ended or belongs to another user is left out; an error means that /proc cannot
// answer for any process.
func processCWDs(pids []int) (map[int]string, error) {
	if _, err := os.Readlink("/proc/self/cwd"); err != nil {
		return nil, fmt.Errorf("read working directories: %w", err)
	}
	cwds := make(map[int]string, len(pids))
	for _, pid := range pids {
		target, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/cwd")
		if err != nil {
			continue
		}
		cwds[pid] = trimDeletedSuffix(target)
	}
	return cwds, nil
}

// runMarkedPIDs returns the pids whose environment names runID in
// runenv.RunIDVar. It leaves out a process whose environment cannot be read.
func runMarkedPIDs(pids []int, runID string) (map[int]bool, error) {
	if _, err := os.ReadFile("/proc/self/environ"); err != nil {
		return nil, fmt.Errorf("read process environments: %w", err)
	}
	marker := []byte(runenv.RunIDVar + "=" + runID)
	marked := make(map[int]bool)
	for _, pid := range pids {
		environ, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/environ")
		if err != nil {
			continue
		}
		for _, entry := range bytes.Split(environ, []byte{0}) {
			if bytes.Equal(entry, marker) {
				marked[pid] = true
				break
			}
		}
	}
	return marked, nil
}
