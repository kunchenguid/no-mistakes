//go:build !windows

package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/testgit"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

func TestParkedPRCleanupBoundsGitProbe(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	bin := t.TempDir()
	pipe := filepath.Join(bin, "blocked")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(pipe, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	t.Setenv("NM_TEST_BLOCKED_GIT", pipe)
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nread value < \"$NM_TEST_BLOCKED_GIT\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	original := parkedPRWritersStopped
	t.Cleanup(func() { parkedPRWritersStopped = original })
	parkedPRWritersStopped = func(string, string) error { return nil }
	reason := types.RunCancelReasonPRClosedWhileParked
	run := &db.Run{ID: "test", Status: types.RunCancelled, Error: &reason}
	done := make(chan string, 1)
	go func() { done <- parkedPRCancelCleanupReason(context.Background(), d, run, bin, bin, true) }()
	select {
	case refusal := <-done:
		if !strings.Contains(refusal, "could not read the worktree status") {
			t.Fatalf("a timed-out Git probe must preserve the checkout: %q", refusal)
		}
	case <-time.After(15 * time.Second):
		f.WriteString("release\n")
		<-done
		t.Fatal("cleanup Git probe exceeded its deadline")
	}
}

func TestParkedPRStartupDirectoryListingSkipsCustodyProbes(t *testing.T) {
	p := paths.WithRoot(t.TempDir())
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(p.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	repo, head := setupTestGitRepo(t, p, d, "repo1")
	run, err := d.InsertRun(repo.ID, "feature", head, head)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunErrorStatus(run.ID, types.RunCancelReasonPRClosedWhileParked, types.RunCancelled); err != nil {
		t.Fatal(err)
	}
	wtDir := p.WorktreeDir(repo.ID, run.ID)
	gitCmd(t, p.RepoDir(repo.ID), "worktree", "add", "--detach", wtDir, head)
	realGit, err := testgit.RealGit()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	callsPath := filepath.Join(bin, "git-calls")
	if err := os.WriteFile(callsPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NM_TEST_REAL_GIT", realGit)
	t.Setenv("NM_TEST_GIT_CALLS", callsPath)
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$NM_TEST_GIT_CALLS\"\nexec \"$NM_TEST_REAL_GIT\" \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, err := git.Run(context.Background(), wtDir, "status", "--porcelain"); err != nil {
		t.Fatal(err)
	}
	if calls, err := os.ReadFile(callsPath); err != nil || len(calls) == 0 {
		t.Fatalf("the Git command boundary must record a control probe: calls=%q, error=%v", calls, err)
	}
	if err := os.WriteFile(callsPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cleanupOrphanWorktrees(d, p, nil)
	calls, err := os.ReadFile(callsPath)
	if err != nil || len(calls) != 0 {
		t.Fatalf("directory discovery ran Git custody probes for a retained checkout: %q, read error=%v", calls, err)
	}
	assertLateWork(t, wtDir, true, "directory discovery")
}
