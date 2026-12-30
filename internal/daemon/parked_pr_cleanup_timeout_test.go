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
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

func TestParkedPRCleanupBoundsGitProbe(t *testing.T) {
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
	parkedPRWritersStopped = func(string) error { return nil }
	reason := types.RunCancelReasonPRClosedWhileParked
	run := &db.Run{ID: "test", Status: types.RunCancelled, Error: &reason}
	done := make(chan string, 1)
	go func() { done <- parkedPRCancelCleanupReason(context.Background(), run, bin, true) }()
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
	original := parkedPRWritersStopped
	t.Cleanup(func() { parkedPRWritersStopped = original })
	calls := 0
	parkedPRWritersStopped = func(string) error { calls++; return nil }
	cleanupOrphanWorktrees(d, p, nil)
	if calls != 0 {
		t.Fatalf("directory discovery invoked %d custody probes for retained default-tree worktrees", calls)
	}
	assertLateWork(t, wtDir, true, "directory discovery")
}
