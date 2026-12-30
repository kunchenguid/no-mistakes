package daemon

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/scm"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// closedPRStep reports a closed PR to the parked-gate observer.
type closedPRStep struct{ mockPassStep }

func (*closedPRStep) ObserveParkedGatePR(*pipeline.StepContext) (scm.PRState, error) {
	return scm.PRStateClosed, nil
}

// TestParkedPRCancelKeepsWorkWrittenAfterTheCleanCheck: a Test or fixer
// subprocess that escaped its step can write after the parked-gate cancel
// checked the worktree and before the daemon removes it. That work must
// survive the run's own cleanup, the retention reaper, and startup cleanup.
func TestParkedPRCancelKeepsWorkWrittenAfterTheCleanCheck(t *testing.T) {
	for _, tc := range []struct {
		name string
		late func(t *testing.T, wtDir string)
		keep bool
	}{
		{name: "nothing written", late: func(*testing.T, string) {}},
		{name: "untracked file", keep: true, late: func(t *testing.T, wtDir string) {
			writeLateFile(t, filepath.Join(wtDir, "late.txt"))
		}},
		{name: "ignored file", keep: true, late: func(t *testing.T, wtDir string) {
			writeLateFile(t, filepath.Join(wtDir, "late.ignored"))
		}},
		{name: "commit", keep: true, late: func(t *testing.T, wtDir string) {
			writeLateFile(t, filepath.Join(wtDir, "late.txt"))
			gitCmd(t, wtDir, "add", "late.txt")
			gitCmd(t, wtDir, "-c", "user.name=Test", "-c", "user.email=test@test.com", "commit", "-m", "late repair")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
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
			gateDir := p.RepoDir(repo.ID)
			if err := os.MkdirAll(filepath.Join(gateDir, "info"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(gateDir, "info", "exclude"), []byte("*.ignored\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			run, err := d.InsertRun(repo.ID, "feature", head, head)
			if err != nil {
				t.Fatal(err)
			}
			if err := d.UpdateRunPRURL(run.ID, "https://github.com/test/repo/pull/42"); err != nil {
				t.Fatal(err)
			}
			if err := d.UpdateRunPublication(run.ID, db.PushBinding{HeadSHA: head, TargetKind: "upstream", TargetFingerprint: "test", Ref: "refs/heads/feature"}); err != nil {
				t.Fatal(err)
			}
			if run, err = d.GetRun(run.ID); err != nil {
				t.Fatal(err)
			}
			wtDir := p.WorktreeDir(repo.ID, run.ID)
			gitCmd(t, gateDir, "worktree", "add", "--detach", wtDir, head)

			executor := pipeline.NewExecutor(d, p, nil, nil, []pipeline.Step{
				&mockApprovalStep{name: types.StepReview},
				&closedPRStep{mockPassStep{name: types.StepCI}},
			}, nil)
			executor.SetGateReconcileTimings(time.Millisecond, time.Minute)
			if err := executor.Execute(context.Background(), run, repo, wtDir); err == nil || err.Error() != types.RunCancelReasonPRClosedWhileParked {
				t.Fatalf("Execute() = %v, want %q", err, types.RunCancelReasonPRClosedWhileParked)
			}

			tc.late(t, wtDir)
			NewRunManager(d, p, nil).removeRunWorktree(repo.ID, run.ID, gateDir, wtDir, "run_finished")
			assertLateWork(t, wtDir, tc.keep, "run cleanup")
			// An age limit that every directory exceeds.
			reapWorktrees(d, p, worktreeReapPolicy{Retention: time.Nanosecond}, time.Now().Add(time.Hour))
			assertLateWork(t, wtDir, tc.keep, "the retention reaper")
			cleanupOrphanWorktrees(d, p, []db.RunWorktree{{RepoID: repo.ID, RunID: run.ID, Dir: wtDir}})
			assertLateWork(t, wtDir, tc.keep, "startup cleanup")
		})
	}
}

func writeLateFile(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("late work\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func assertLateWork(t *testing.T, wtDir string, keep bool, stage string) {
	t.Helper()
	_, err := os.Stat(wtDir)
	if keep && err != nil {
		t.Fatalf("%s removed the worktree and the late work in it: %v", stage, err)
	}
	if !keep && !os.IsNotExist(err) {
		t.Fatalf("%s kept a clean worktree, stat err: %v", stage, err)
	}
}
