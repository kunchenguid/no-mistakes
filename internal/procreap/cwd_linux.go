//go:build linux

package procreap

import (
	"fmt"
	"os"
	"strconv"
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
