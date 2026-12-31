package procreap

import (
	"errors"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWorktreeIdleRefusesKnownWritersOrUnreadableList(t *testing.T) {
	const runID = "run1"
	if runtime.GOOS == "windows" {
		t.Skip("Windows cannot verify managed server descendants")
	}
	for _, tc := range []struct {
		name    string
		procs   []processState
		cwds    map[int]string // relative to the worktree
		cwdErr  error
		listErr error
		groups  []int
		gone    bool
		refuse  bool
	}{
		{name: "writer in worktree", procs: []processState{{PID: 100}}, cwds: map[int]string{100: "."}, refuse: true},
		{name: "writer in subdirectory", procs: []processState{{PID: 100}}, cwds: map[int]string{100: "child"}, refuse: true},
		{name: "writer in dotdot-prefixed child", procs: []processState{{PID: 100}}, cwds: map[int]string{100: "..scratch"}, refuse: true},
		{name: "unrelated process without a readable working directory", procs: []processState{{PID: 100}}},
		{name: "zombie", procs: []processState{{PID: 100, Stat: "Z"}}, cwds: map[int]string{100: "."}},
		{name: "unrelated process", procs: []processState{{PID: 100}}, cwds: map[int]string{100: "../other"}},
		{name: "unreadable table", listErr: errors.New("unavailable"), refuse: true},
		{name: "failed working-directory scan", procs: []processState{{PID: 100}}, cwdErr: errors.New("lsof is missing"), refuse: true},
		{name: "unreadable member of a recorded group", procs: []processState{{PID: 101, PPID: 1, PGID: 100}}, groups: []int{100}, refuse: true},
		{name: "unreadable descendant of a recorded group leader", procs: []processState{{PID: 100, PPID: 1, PGID: 100, Stat: "Z"}, {PID: 101, PPID: 100, PGID: 101}}, groups: []int{100}, refuse: true},
		{name: "recorded group leader", procs: []processState{{PID: 100, PPID: 1, PGID: 100}}, groups: []int{100}, refuse: true},
		{name: "hidden recorded group", procs: []processState{{PID: 200, PPID: 1, PGID: 200}}, groups: []int{100}, refuse: true},
		{name: "recorded group without any process row", groups: []int{100}, refuse: true},
		{name: "recorded group is gone", groups: []int{100}, gone: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "worktree")
			oldStates, oldCWDs, oldGroups := worktreeProcessStates, processCWDsFunc, runGroupsFunc
			t.Cleanup(func() {
				worktreeProcessStates, processCWDsFunc, runGroupsFunc = oldStates, oldCWDs, oldGroups
			})
			worktreeProcessStates = func() ([]processState, error) { return tc.procs, tc.listErr }
			processCWDsFunc = func([]int) (map[int]string, error) {
				cwds := map[int]string{}
				for pid, rel := range tc.cwds {
					cwds[pid] = filepath.Join(dir, rel)
				}
				return cwds, tc.cwdErr
			}
			groupScans := 0
			runGroupsFunc = func(string) []int {
				groupScans++
				if tc.gone && groupScans > 1 {
					return nil
				}
				return tc.groups
			}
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

func TestWorktreeIdleRechecksRecordedGroups(t *testing.T) {
	if runtime.GOOS == "windows" {
		if err := WorktreeIdle(t.TempDir(), "run1"); err == nil {
			t.Fatal("an unverifiable managed server tree must retain the checkout")
		}
		return
	}
	for _, late := range []bool{false, true} {
		t.Run(map[bool]string{false: "settled", true: "late child"}[late], func(t *testing.T) {
			oldStates, oldCWDs, oldGroups := worktreeProcessStates, processCWDsFunc, runGroupsFunc
			t.Cleanup(func() {
				worktreeProcessStates, processCWDsFunc, runGroupsFunc = oldStates, oldCWDs, oldGroups
			})
			calls := 0
			worktreeProcessStates = func() ([]processState, error) {
				calls++
				if late && calls > 1 {
					return []processState{{PID: 101, PPID: 1, PGID: 100}}, nil
				}
				return nil, nil
			}
			processCWDsFunc = func([]int) (map[int]string, error) { return nil, nil }
			groupScans := 0
			runGroupsFunc = func(string) []int {
				groupScans++
				if !late && groupScans > 1 {
					return nil
				}
				return []int{100}
			}
			err := WorktreeIdle(t.TempDir(), "run1")
			if (err != nil) != late || calls < 2 {
				t.Fatalf("idle = %v after %d scans; late writer = %v", err, calls, late)
			}
		})
	}
}
