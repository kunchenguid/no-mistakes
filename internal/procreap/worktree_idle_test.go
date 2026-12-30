package procreap

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestWorktreeIdleRequiresReadableStoppedWriters(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cwd     string
		alive   bool
		stat    string
		listErr error
		refuse  bool
	}{
		{name: "writer in worktree", cwd: "inside", alive: true, refuse: true},
		{name: "writer in subdirectory", cwd: "nested", alive: true, refuse: true},
		{name: "unreadable live process", alive: true, refuse: true},
		{name: "gone process"},
		{name: "zombie", alive: true, stat: "Z"},
		{name: "unrelated process", cwd: "outside", alive: true},
		{name: "unreadable table", listErr: errors.New("unavailable"), refuse: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			cwd := ""
			switch tc.cwd {
			case "inside":
				cwd = dir
			case "nested":
				cwd = filepath.Join(dir, "child")
			case "outside":
				cwd = dir + "-other"
			}
			oldStates, oldCWDs, oldAlive := worktreeProcessStates, processCWDsFunc, processAliveFunc
			t.Cleanup(func() { worktreeProcessStates, processCWDsFunc, processAliveFunc = oldStates, oldCWDs, oldAlive })
			worktreeProcessStates = func() ([]processState, error) { return []processState{{PID: 123, Stat: tc.stat}}, tc.listErr }
			processCWDsFunc = func([]int) map[int]string {
				if cwd == "" {
					return nil
				}
				return map[int]string{123: cwd}
			}
			processAliveFunc = func(int) bool { return tc.alive }
			if err := WorktreeIdle(dir); (err != nil) != tc.refuse {
				t.Fatalf("WorktreeIdle() = %v, want refusal %v", err, tc.refuse)
			}
		})
	}
}
