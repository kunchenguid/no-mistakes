package daemon

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/custody"
	"github.com/kunchenguid/no-mistakes/internal/db/dbtest"
	gitpkg "github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/types"
	"github.com/kunchenguid/no-mistakes/internal/worktrees"
)

func TestPreserveStaleRunHeadsAnchorsCrashWorkBeforeTerminalization(t *testing.T) {
	t.Parallel()
	p := paths.WithRoot(t.TempDir())
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	d, err := dbtest.Open(p.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	source := filepath.Join(t.TempDir(), "source")
	gitCmd(t, "", "init", source)
	gitCmd(t, source, "config", "user.email", "test@test.com")
	gitCmd(t, source, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(source, "file.txt"), []byte("submitted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, source, "add", "file.txt")
	gitCmd(t, source, "commit", "-m", "submitted")
	submitted := gitOutput(t, source, "rev-parse", "HEAD")

	repo, err := d.InsertRepoWithID("crash-repo", source, "https://example.com/owner/repo", "main")
	if err != nil {
		t.Fatal(err)
	}
	run, err := d.InsertRun(repo.ID, "feature/crash", submitted, submitted)
	if err != nil {
		t.Fatal(err)
	}
	gate := p.RepoDir(repo.ID)
	gitCmd(t, "", "init", "--bare", gate)
	gitCmd(t, source, "push", gate, "HEAD:refs/heads/feature/crash")
	managed := p.WorktreeDir(repo.ID, run.ID)
	if err := gitpkg.WorktreeAdd(context.Background(), gate, managed, submitted); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, managed, "config", "user.email", "test@test.com")
	gitCmd(t, managed, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(managed, "fix.txt"), []byte("pipeline fix\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, managed, "add", "fix.txt")
	gitCmd(t, managed, "commit", "-m", "pipeline fix")
	preserved := gitOutput(t, managed, "rev-parse", "HEAD")

	preserveStaleRunHeads(d, p, nil)
	if got := gitOutput(t, gate, "rev-parse", custody.RecoveryRef(run.ID)); got != preserved {
		t.Fatalf("startup recovery anchor = %s, want %s", got, preserved)
	}
	if _, err := d.RecoverStaleRunsExcept("daemon crashed during execution", nil); err != nil {
		t.Fatal(err)
	}
	terminal, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if terminal.Status != types.RunFailed || terminal.HeadSHA != preserved || terminal.TerminalHeadVerifiedAt == nil {
		t.Fatalf("crash-terminalized run = status %s head %s verified %#v", terminal.Status, terminal.HeadSHA, terminal.TerminalHeadVerifiedAt)
	}
	if got := gitOutput(t, gate, "rev-parse", "refs/heads/feature/crash"); got != submitted {
		t.Fatalf("startup preservation moved gate branch = %s, want %s", got, submitted)
	}
}

// TestRecoverOnStartup_DoesNotDeleteActiveRunWorktree is the regression test
// for the second half of the duplicate-daemon wedge: startup cleanup used to
// remove every worktree directory under the shared root with no check of the
// owning run's status, so a duplicate daemon's cleanup could delete the
// checkout out from under a pipeline that was still actively running in it
// (observed live as "chdir .../worktrees/...: no such file or directory").
// A worktree whose run row is pending or running must survive cleanup.
//
// This exercises cleanupOrphanWorktrees directly (rather than the full
// recoverOnStartup) because RecoverStaleRuns, which runs first in
// production, unconditionally marks every pending/running run failed - so by
// design there is no pending/running row left by the time cleanup runs in
// the normal single-daemon path. Testing cleanupOrphanWorktrees in isolation
// verifies its DB-aware skip logic as defense in depth, independent of
// whatever recovery step runs before it.
func TestRecoverOnStartup_DoesNotDeleteActiveRunWorktree(t *testing.T) {
	p := paths.WithRoot(t.TempDir())
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	d, err := dbtest.Open(p.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	repo, err := d.InsertRepoWithID("repo1", "/nonexistent/work", "https://example.com/owner/repo1", "main")
	if err != nil {
		t.Fatal(err)
	}
	activeRun, err := d.InsertRun(repo.ID, "feature", "headsha", "basesha")
	if err != nil {
		t.Fatal(err)
	}
	if activeRun.Status != types.RunPending {
		t.Fatalf("expected new run to default to pending, got %s", activeRun.Status)
	}

	activeWT := p.WorktreeDir(repo.ID, activeRun.ID)
	if err := os.MkdirAll(activeWT, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(activeWT+"/marker", []byte("still running"), 0o644); err != nil {
		t.Fatal(err)
	}

	// A terminal run's worktree, for contrast: cleanup should remove this one.
	terminalRun, err := d.InsertRun(repo.ID, "old-branch", "headsha2", "basesha2")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunStatus(terminalRun.ID, types.RunFailed); err != nil {
		t.Fatal(err)
	}
	terminalWT := p.WorktreeDir(repo.ID, terminalRun.ID)
	if err := os.MkdirAll(terminalWT, 0o755); err != nil {
		t.Fatal(err)
	}

	// The default-tree removal decision belongs to reapWorktrees (retention
	// aware); force every eligible directory past the retention window
	// regardless of its actual mtime, mirroring recoverOnStartup's order.
	future := time.Now().Add(365 * 24 * time.Hour)
	reapWorktrees(d, p, worktreeReapPolicy{Retention: time.Nanosecond}, future)
	cleanupOrphanWorktrees(d, p, leftoverRecordedRunWorktrees(d, p))

	if _, err := os.Stat(activeWT); err != nil {
		t.Fatalf("active run worktree must survive cleanup, got: %v", err)
	}
	if _, err := os.Stat(terminalWT); !os.IsNotExist(err) {
		t.Fatalf("terminal run worktree should have been cleaned up, stat err: %v", err)
	}

	got, err := d.GetRun(activeRun.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != types.RunPending {
		t.Fatalf("expected active run to remain pending, got %s", got.Status)
	}
}

// TestRunWithOptions_RequiresSingletonLockBeforeRecovery proves the ordering
// the fix depends on: when another process already holds the singleton lock
// for this root, RunWithOptions must fail before ever calling
// RecoverStaleRuns, so a duplicate daemon can never mark a live daemon's
// active runs as crashed.
func TestRunWithOptions_RequiresSingletonLockBeforeRecovery(t *testing.T) {
	p := paths.WithRoot(t.TempDir())
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	d, err := dbtest.Open(p.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	repo, err := d.InsertRepoWithID("repo1", "/nonexistent/work", "https://example.com/owner/repo1", "main")
	if err != nil {
		t.Fatal(err)
	}
	run, err := d.InsertRun(repo.ID, "feature", "headsha", "basesha")
	if err != nil {
		t.Fatal(err)
	}

	// Simulate another live daemon already owning this root.
	lock, err := acquireSingletonLock(p)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()

	if err := RunWithOptions(p, d, nil); err == nil {
		t.Fatal("expected RunWithOptions to fail while the singleton lock is held elsewhere")
	} else if !errors.Is(err, ErrSingletonLockHeld) {
		t.Fatalf("expected ErrSingletonLockHeld, got %v", err)
	}

	got, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != types.RunPending {
		t.Fatalf("recovery must not have run: expected run to remain pending, got %s", got.Status)
	}
}

// TestRecoverOnStartup_NamesTheFetchFailureInsteadOfACrash covers issue #1962:
// a parked run that startup recovery refuses because the default branch could
// not be fetched still fails closed, but its error names that failure. Only a
// run that was executing when the daemon died is reported as a crash.
func TestRecoverOnStartup_NamesTheFetchFailureInsteadOfACrash(t *testing.T) {
	const crash = "daemon crashed during execution"
	const cause = "Could not resolve host: github.com"
	oldFetch := fetchRecoveredRemoteBranch
	fetchRecoveredRemoteBranch = func(context.Context, string, string, string) error {
		return errors.New("fatal: unable to access 'https://user:s3cret@github.com/o/r.git/': " + cause)
	}
	t.Cleanup(func() { fetchRecoveredRemoteBranch = oldFetch })

	p, d := newParkedRunEnv(t)
	m := NewRunManager(d, p, func() []pipeline.Step {
		return []pipeline.Step{&mockApprovalStep{name: types.StepDocument}, &mockPassStep{name: types.StepLint}}
	})
	t.Cleanup(m.Shutdown)
	repo, head := setupTestGitRepo(t, p, d, "recovery-fetch-failure")
	parked := insertParkedQueueTestRun(t, p, d, repo, "feature/parked", head)
	executing, err := d.InsertRun(repo.ID, "feature/executing", head, head)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunStatus(executing.ID, types.RunRunning); err != nil {
		t.Fatal(err)
	}
	executingStep, err := d.InsertStepResult(executing.ID, types.StepDocument)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.StartStep(executingStep.ID); err != nil {
		t.Fatal(err)
	}

	recoverOnStartup(d, p, m, worktrees.New(p, nil))

	failedErrors := func(runID string) (string, string) {
		t.Helper()
		run, err := d.GetRun(runID)
		if err != nil {
			t.Fatal(err)
		}
		if run.Status != types.RunFailed || run.Error == nil || run.AwaitingAgentSince != nil {
			t.Fatalf("run = status %s error %v awaiting %v, want failed with an error and no park", run.Status, run.Error, run.AwaitingAgentSince)
		}
		steps, err := d.GetStepsByRun(runID)
		if err != nil {
			t.Fatal(err)
		}
		if steps[0].Status != types.StepStatusFailed || steps[0].Error == nil {
			t.Fatalf("step = status %s error %v, want failed with an error", steps[0].Status, steps[0].Error)
		}
		return *run.Error, *steps[0].Error
	}

	runErr, stepErr := failedErrors(parked.ID)
	if !strings.Contains(runErr, cause) || !strings.Contains(runErr, "disable_project_settings") {
		t.Errorf("parked run error = %q, want the fetch failure and the refused policy", runErr)
	}
	if strings.Contains(runErr, crash) || strings.Contains(runErr, "s3cret") {
		t.Errorf("parked run error = %q, want no crash label and no credentials", runErr)
	}
	if stepErr != runErr {
		t.Errorf("parked step error = %q, want the run error %q", stepErr, runErr)
	}
	if runErr, stepErr := failedErrors(executing.ID); runErr != crash || stepErr != crash {
		t.Errorf("executing run errors = %q / %q, want %q", runErr, stepErr, crash)
	}
}

// TestRecoverableParkedRuns_RefusalNamesTheUnderlyingFailure keeps a failed
// read distinct from the state it was checking: a worktree, head, or round
// history that could not be read is not reported as missing or mismatched.
func TestRecoverableParkedRuns_RefusalNamesTheUnderlyingFailure(t *testing.T) {
	replaceWorktree := func(t *testing.T, workDir string, create func() error) {
		t.Helper()
		if err := os.RemoveAll(workDir); err != nil {
			t.Fatal(err)
		}
		if err := create(); err != nil {
			t.Fatal(err)
		}
	}
	const missing = "worktree is missing"
	const mismatch = "worktree head does not match run head"
	const noRound = "recovered approval gate has no complete round"
	for _, tc := range []struct {
		name    string
		arrange func(t *testing.T, p *paths.Paths, d *db.DB, run *db.Run, workDir string)
		want    string
		reject  string
	}{
		{"worktree absent", func(t *testing.T, _ *paths.Paths, _ *db.DB, _ *db.Run, workDir string) {
			replaceWorktree(t, workDir, func() error { return nil })
		}, missing, ""},
		{"worktree is a file", func(t *testing.T, _ *paths.Paths, _ *db.DB, _ *db.Run, workDir string) {
			replaceWorktree(t, workDir, func() error { return os.WriteFile(workDir, nil, 0o644) })
		}, missing, ""},
		{"worktree cannot be inspected", func(t *testing.T, _ *paths.Paths, _ *db.DB, _ *db.Run, workDir string) {
			if runtime.GOOS == "windows" {
				t.Skip("needs a symlink loop")
			}
			replaceWorktree(t, workDir, func() error { return os.Symlink(workDir, workDir) })
		}, "too many", missing},
		{"head cannot be read", func(t *testing.T, _ *paths.Paths, _ *db.DB, _ *db.Run, workDir string) {
			if err := os.WriteFile(filepath.Join(workDir, ".git"), []byte("gitdir: "+filepath.Join(workDir, "gone")+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "exit status 128", mismatch},
		{"head moved", func(t *testing.T, _ *paths.Paths, d *db.DB, run *db.Run, _ string) {
			if err := d.UpdateRunHeadSHA(run.ID, strings.Repeat("a", 40)); err != nil {
				t.Fatal(err)
			}
		}, mismatch, ""},
		{"rounds cannot be read", func(t *testing.T, p *paths.Paths, _ *db.DB, _ *db.Run, _ string) {
			raw, err := sql.Open("sqlite", p.DB()+"?_pragma=busy_timeout(5000)")
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			if _, err := raw.Exec("DROP TABLE step_rounds"); err != nil {
				t.Fatal(err)
			}
		}, "step_rounds", noRound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, d := newParkedRunEnv(t)
			m := NewRunManager(d, p, func() []pipeline.Step {
				return []pipeline.Step{&mockApprovalStep{name: types.StepDocument}, &mockPassStep{name: types.StepLint}}
			})
			t.Cleanup(m.Shutdown)
			repo, head := setupTestGitRepo(t, p, d, "recovery-refusal")
			run := insertParkedQueueTestRun(t, p, d, repo, "feature/parked", head)
			tc.arrange(t, p, d, run, p.WorktreeDir(repo.ID, run.ID))

			plans, refused := m.recoverableParkedRuns(context.Background())
			if len(plans) != 0 {
				t.Fatalf("recoverable plans = %d, want the run refused", len(plans))
			}
			reason := refused[run.ID]
			if !strings.Contains(reason, tc.want) {
				t.Errorf("refusal = %q, want it to contain %q", reason, tc.want)
			}
			if tc.reject != "" && strings.Contains(reason, tc.reject) {
				t.Errorf("refusal = %q, want no %q", reason, tc.reject)
			}
		})
	}
}
