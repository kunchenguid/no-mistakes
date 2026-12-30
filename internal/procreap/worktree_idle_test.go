package procreap

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWorktreeIdleRefusesKnownWritersOrUnreadableList(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cwd     string
		stat    string
		listErr error
		refuse  bool
	}{
		{name: "writer in worktree", cwd: "inside", refuse: true},
		{name: "writer in subdirectory", cwd: "nested", refuse: true},
		{name: "writer in dotdot-prefixed child", cwd: "dotdot", refuse: true},
		{name: "unreadable working directory"},
		{name: "zombie", cwd: "inside", stat: "Z"},
		{name: "unrelated process", cwd: "outside"},
		{name: "unreadable table", listErr: errors.New("unavailable"), refuse: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			pid := os.Getpid()
			cwd := ""
			switch tc.cwd {
			case "inside":
				cwd = dir
			case "nested":
				cwd = filepath.Join(dir, "child")
			case "dotdot":
				cwd = filepath.Join(dir, "..scratch")
			case "outside":
				cwd = dir + "-other"
			}
			oldStates, oldCWDs := worktreeProcessStates, processCWDsFunc
			t.Cleanup(func() { worktreeProcessStates, processCWDsFunc = oldStates, oldCWDs })
			worktreeProcessStates = func() ([]processState, error) { return []processState{{PID: pid, Stat: tc.stat}}, tc.listErr }
			processCWDsFunc = func([]int) map[int]string {
				if cwd == "" {
					return nil
				}
				return map[int]string{pid: cwd}
			}
			if err := WorktreeIdle(dir); (err != nil) != tc.refuse {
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
