package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/custody"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/runenv"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// TestRestartKeepsWorkAfterAnInterruptedParkedCancel: the daemon stopped after
// it wrote the recovery ref and before it recorded the cancellation. A process
// that survived it changed the checkout, so the gate cannot be restored and the
// run ends with the generic crash reason. The recovery ref alone must protect
// the checkout, at startup and in every later cleanup.
func TestRestartKeepsWorkAfterAnInterruptedParkedCancel(t *testing.T) {
	commit := []string{"-c", "user.name=Test", "-c", "user.email=test@test.com", "commit", "--allow-empty", "-m", "late"}
	for _, tc := range []struct {
		name     string
		unpinned bool
		late     func(t *testing.T, wtDir string)
		keep     bool
		status   types.RunStatus
		reason   string
		writers  bool
	}{
		{name: "moved head and ignored file", keep: true, late: func(t *testing.T, wtDir string) {
			gitCmd(t, wtDir, commit...)
			writeLateFile(t, filepath.Join(wtDir, "late.ignored"))
		}},
		{name: "ignored file", keep: true, late: func(t *testing.T, wtDir string) {
			writeLateFile(t, filepath.Join(wtDir, "late.ignored"))
		}},
		{name: "rewritten head", keep: true, late: func(t *testing.T, wtDir string) {
			gitCmd(t, wtDir, append(commit, "--amend", "-m", "rewritten")...)
		}},
		{name: "moved head without other work", late: func(t *testing.T, wtDir string) {
			gitCmd(t, wtDir, commit...)
		}},
		{name: "superseded with ignored work", status: types.RunCancelled, reason: types.RunCancelReasonSuperseded, keep: true, late: func(t *testing.T, wtDir string) {
			writeLateFile(t, filepath.Join(wtDir, "late.ignored"))
		}},
		{name: "ordinary failure with ignored work", status: types.RunFailed, reason: "step failed", keep: true, late: func(t *testing.T, wtDir string) {
			writeLateFile(t, filepath.Join(wtDir, "late.ignored"))
		}},
		{name: "superseded with unverified writers", status: types.RunCancelled, reason: types.RunCancelReasonSuperseded, keep: true, writers: true, late: func(*testing.T, string) {}},
		{name: "clean supersession", status: types.RunCancelled, reason: types.RunCancelReasonSuperseded, late: func(*testing.T, string) {}},
		{name: "explicit abort", status: types.RunCancelled, reason: types.RunCancelReasonAbortedByUser, late: func(t *testing.T, wtDir string) {
			writeLateFile(t, filepath.Join(wtDir, "late.ignored"))
		}},
		{name: "ordinary crash without a recovery ref", unpinned: true, late: func(t *testing.T, wtDir string) {
			writeLateFile(t, filepath.Join(wtDir, "late.ignored"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			keep := tc.keep || (runtime.GOOS == "windows" && !tc.unpinned && tc.reason != types.RunCancelReasonAbortedByUser)
			p := paths.WithRoot(t.TempDir())
			if err := p.EnsureDirs(); err != nil {
				t.Fatal(err)
			}
			d, err := db.Open(p.DB())
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			repo, published := setupTestGitRepo(t, p, d, "repo1")
			gateDir := p.RepoDir(repo.ID)
			if err := os.MkdirAll(filepath.Join(gateDir, "info"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(gateDir, "info", "exclude"), []byte("*.ignored\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			run, err := d.InsertRun(repo.ID, "feature", published, published)
			if err != nil {
				t.Fatal(err)
			}
			if err := d.UpdateRunPRURL(run.ID, "https://github.com/test/repo/pull/42"); err != nil {
				t.Fatal(err)
			}
			if err := d.UpdateRunPublication(run.ID, db.PushBinding{HeadSHA: published, TargetKind: "upstream", TargetFingerprint: "test", Ref: "refs/heads/feature"}); err != nil {
				t.Fatal(err)
			}
			wtDir := p.WorktreeDir(repo.ID, run.ID)
			gitCmd(t, gateDir, "worktree", "add", "--detach", wtDir, published)
			if !tc.unpinned {
				gitCmd(t, wtDir, commit...)
				head := gitOutput(t, wtDir, "rev-parse", "HEAD")
				if err := d.UpdateRunHeadSHA(run.ID, head); err != nil {
					t.Fatal(err)
				}
				gitCmd(t, wtDir, "update-ref", custody.RecoveryRef(run.ID), head)
			}
			if err := d.UpdateRunStatus(run.ID, types.RunRunning); err != nil {
				t.Fatal(err)
			}
			if tc.status != "" {
				if err := d.UpdateRunErrorStatus(run.ID, tc.reason, tc.status); err != nil {
					t.Fatal(err)
				}
			}
			if tc.writers {
				original := parkedPRWritersStopped
				t.Cleanup(func() { parkedPRWritersStopped = original })
				parkedPRWritersStopped = func(string, string) error { return errors.New("writer state unavailable") }
			}
			tc.late(t, wtDir)
			late := gitOutput(t, wtDir, "rev-parse", "HEAD")

			layout, err := validatedWorktreeLayout(d, p, config.DefaultGlobalConfig())
			if err != nil {
				t.Fatal(err)
			}
			recoverOnStartup(d, p, NewRunManager(d, p, nil), layout)
			wantStatus := tc.status
			if wantStatus == "" {
				wantStatus = types.RunFailed
			}
			if recorded, err := d.GetRun(run.ID); err != nil || recorded.Status != wantStatus {
				t.Fatalf("run = %+v, error = %v; want the crashed run failed", recorded, err)
			}
			if keep {
				assertLateWork(t, wtDir, true, "startup")
			}
			reapWorktrees(d, p, worktreeReapPolicy{Retention: time.Nanosecond}, time.Now().Add(time.Hour))
			if keep {
				assertLateWork(t, wtDir, true, "retention")
			}
			NewRunManager(d, p, nil).removeRunWorktree(repo.ID, run.ID, gateDir, wtDir, "run_finished")
			assertLateWork(t, wtDir, keep, "finished-run cleanup")
			if !keep && !tc.unpinned {
				if anchored := gitOutput(t, gateDir, "rev-parse", custody.RecoveryRef(run.ID)); anchored != late {
					t.Fatalf("removed the checkout with the recovery ref at %s, want its head %s", anchored, late)
				}
			}
		})
	}
}

// TestRunEnvironmentMarksAgentsWithTheirRun: agents get this overlay, with or
// without a forge profile.
func TestRunEnvironmentMarksAgentsWithTheirRun(t *testing.T) {
	if got := runEnvironment(nil, "run-1").Set[runenv.RunIDVar]; got != "run-1" {
		t.Fatalf("run marker = %q, want run-1", got)
	}
}
