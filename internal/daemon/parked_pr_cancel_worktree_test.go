package daemon

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/procreap"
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
		name           string
		late           func(t *testing.T, wtDir string)
		keep           bool
		duringSweep    bool
		afterSweep     bool
		failCancel     bool
		writersUnknown bool
		lateFile       string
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
		{name: "write during sweep", keep: true, duringSweep: true, lateFile: "during.txt", late: func(t *testing.T, wtDir string) {
			writeLateFile(t, filepath.Join(wtDir, "during.txt"))
		}},
		{name: "write after sweep", keep: true, afterSweep: true, lateFile: "after.txt", late: func(t *testing.T, wtDir string) {
			writeLateFile(t, filepath.Join(wtDir, "after.txt"))
		}},
		{name: "failed cancellation with late work", keep: true, failCancel: true, afterSweep: true, lateFile: "failed.txt", late: func(t *testing.T, wtDir string) {
			writeLateFile(t, filepath.Join(wtDir, "failed.txt"))
		}},
		{name: "failed cancellation clean", failCancel: true, late: func(*testing.T, string) {}},
		{name: "writer shutdown unproven", keep: true, writersUnknown: true, late: func(*testing.T, string) {}},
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

			if tc.failCancel {
				conn, err := sql.Open("sqlite", p.DB())
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				if _, err := conn.Exec(`CREATE TRIGGER reject_terminal_cancel BEFORE UPDATE OF status ON runs WHEN NEW.status = 'cancelled' BEGIN SELECT RAISE(FAIL, 'cancel transaction rejected'); END`); err != nil {
					t.Fatal(err)
				}
			}
			executor := pipeline.NewExecutor(d, p, nil, nil, []pipeline.Step{
				&mockApprovalStep{name: types.StepReview},
				&closedPRStep{mockPassStep{name: types.StepCI}},
			}, nil)
			executor.SetGateReconcileTimings(time.Millisecond, time.Minute)
			err = executor.Execute(context.Background(), run, repo, wtDir)
			if tc.failCancel {
				recorded, readErr := d.GetRun(run.ID)
				if err == nil || !strings.Contains(err.Error(), "cancel transaction rejected") || readErr != nil || recorded.Status != types.RunFailed {
					t.Fatalf("failed cancellation = %v, run = %+v, read error = %v", err, recorded, readErr)
				}
			} else if err == nil || err.Error() != types.RunCancelReasonPRClosedWhileParked {
				t.Fatalf("Execute() = %v, want %q", err, types.RunCancelReasonPRClosedWhileParked)
			}

			originalSweep, originalStopped := sweepRunWorktrees, parkedPRWritersStopped
			t.Cleanup(func() { sweepRunWorktrees, parkedPRWritersStopped = originalSweep, originalStopped })
			swept := false
			sweepRunWorktrees = func(root string, wts []procreap.Worktree, reason string) {
				if tc.duringSweep && !swept {
					tc.late(t, wtDir)
				}
				originalSweep(root, wts, reason)
				swept = true
			}
			wroteAfter := false
			parkedPRWritersStopped = func(dir string) error {
				if tc.writersUnknown {
					return errors.New("writer shutdown unproven")
				}
				if tc.afterSweep && swept && !wroteAfter {
					tc.late(t, wtDir)
					wroteAfter = true
				}
				return nil
			}
			if !tc.duringSweep && !tc.afterSweep {
				tc.late(t, wtDir)
			}
			NewRunManager(d, p, nil).removeRunWorktree(repo.ID, run.ID, gateDir, wtDir, "run_finished")
			assertLateWork(t, wtDir, tc.keep, "run cleanup")
			// An age limit that every directory exceeds.
			reapWorktrees(d, p, worktreeReapPolicy{Retention: time.Nanosecond}, time.Now().Add(time.Hour))
			assertLateWork(t, wtDir, tc.keep, "the retention reaper")
			cleanupOrphanWorktrees(d, p, []db.RunWorktree{{RepoID: repo.ID, RunID: run.ID, Dir: wtDir}})
			assertLateWork(t, wtDir, tc.keep, "startup cleanup")
			if tc.lateFile != "" {
				content, err := os.ReadFile(filepath.Join(wtDir, tc.lateFile))
				if err != nil || string(content) != "late work\n" {
					t.Fatalf("cleanup lost late file content: %q, error = %v", content, err)
				}
			}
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
