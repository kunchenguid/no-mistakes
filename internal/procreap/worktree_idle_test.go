package procreap

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWorktreeIdleRefusesKnownWritersOrUnreadableList(t *testing.T) {
	const runID = "run1"
	self := os.Getpid()
	for _, tc := range []struct {
		name    string
		procs   []processState
		cwds    map[int]string // relative to the worktree
		cwdErr  error
		listErr error
		marked  map[int]bool
		markErr error
		groups  []int
		refuse  bool
	}{
		{name: "writer in worktree", procs: []processState{{PID: 100}}, cwds: map[int]string{100: "."}, refuse: true},
		{name: "writer in subdirectory", procs: []processState{{PID: 100}}, cwds: map[int]string{100: "child"}, refuse: true},
		{name: "writer in dotdot-prefixed child", procs: []processState{{PID: 100}}, cwds: map[int]string{100: "..scratch"}, refuse: true},
		{name: "unrelated process without a readable working directory", procs: []processState{{PID: 100}}},
		{name: "zombie", procs: []processState{{PID: 100, Stat: "Z"}}, cwds: map[int]string{100: "."}, marked: map[int]bool{100: true}},
		{name: "unrelated process", procs: []processState{{PID: 100}}, cwds: map[int]string{100: "../other"}},
		{name: "unreadable table", listErr: errors.New("unavailable"), refuse: true},
		{name: "failed working-directory scan", procs: []processState{{PID: 100}}, cwdErr: errors.New("lsof is missing"), refuse: true},
		{name: "failed environment scan", procs: []processState{{PID: 100}}, markErr: errors.New("ps failed"), refuse: true},
		{name: "run-owned process outside the worktree", procs: []processState{{PID: 100, PPID: 1, PGID: 100}}, cwds: map[int]string{100: "../other"}, marked: map[int]bool{100: true}, refuse: true},
		{name: "this process carries the marker", procs: []processState{{PID: self}}, marked: map[int]bool{self: true}},
		{name: "unreadable member of a recorded group", procs: []processState{{PID: 101, PPID: 1, PGID: 100}}, groups: []int{100}, refuse: true},
		{name: "unreadable descendant of a recorded group leader", procs: []processState{{PID: 100, PPID: 1, PGID: 100, Stat: "Z"}, {PID: 101, PPID: 100, PGID: 101}}, groups: []int{100}, refuse: true},
		{name: "recorded group leader", procs: []processState{{PID: 100, PPID: 1, PGID: 100}}, groups: []int{100}, refuse: true},
		{name: "recorded group is gone", procs: []processState{{PID: 200, PPID: 1, PGID: 200}}, groups: []int{100}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "worktree")
			oldStates, oldCWDs, oldMarked, oldGroups := worktreeProcessStates, processCWDsFunc, runMarkedPIDsFunc, runGroupsFunc
			t.Cleanup(func() {
				worktreeProcessStates, processCWDsFunc, runMarkedPIDsFunc, runGroupsFunc = oldStates, oldCWDs, oldMarked, oldGroups
			})
			worktreeProcessStates = func() ([]processState, error) { return tc.procs, tc.listErr }
			processCWDsFunc = func([]int) (map[int]string, error) {
				cwds := map[int]string{}
				for pid, rel := range tc.cwds {
					cwds[pid] = filepath.Join(dir, rel)
				}
				return cwds, tc.cwdErr
			}
			runMarkedPIDsFunc = func(_ []int, id string) (map[int]bool, error) {
				if id != runID {
					t.Fatalf("looked for run %q, want %q", id, runID)
				}
				return tc.marked, tc.markErr
			}
			runGroupsFunc = func(string) []int { return tc.groups }
			if err := WorktreeIdle(dir, runID); (err != nil) != tc.refuse {
				t.Fatalf("WorktreeIdle() = %v, want refusal %v", err, tc.refuse)
			}
		})
	}
}

func TestSweepMatchesDotDotPrefixedChildren(t *testing.T) {
	for _, mode := range []string{"default scoped", "named scoped", "default dotdot repository"} {
		t.Run(mode, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "worktrees")
			dir := filepath.Join(root, "repo1", "run1")
			opts := Options{WorktreesRoot: root}
			switch mode {
			case "named scoped":
				dir = filepath.Join(t.TempDir(), "run1")
				opts.Worktrees = []Worktree{{Dir: dir, RepoID: "repo1", RunID: "run1"}}
				opts.Scopes = []string{dir}
			case "default scoped":
				opts.Scopes = []string{dir}
			case "default dotdot repository":
				dir = filepath.Join(root, "..repo", "..run")
			}
			fake := &fakeSystem{
				procs: []Process{{PID: 100, PPID: 1, PGID: 100}, {PID: 200, PPID: 1, PGID: 200}},
				cwds: map[int]string{
					100: filepath.Join(dir, "..scratch"),
					200: filepath.Join(root, "..", "outside"),
				},
			}
			fake.install(t)
			victims, err := Sweep(opts)
			if err != nil {
				t.Fatal(err)
			}
			if got := victimPIDs(victims); len(got) != 1 || got[0] != 100 || !fake.sentTo(100, sigTerm) || fake.anySignalTo(200) {
				t.Fatalf("sweep must terminate the child-directory writer and spare the parent escape: victims=%+v, signals=%+v", victims, fake.signals)
			}
		})
	}
}
