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

	"github.com/kunchenguid/no-mistakes/internal/config"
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

func TestParkedPRCancelKeepsWorkWrittenAfterTheCleanCheck(t *testing.T) {
	for _, tc := range []struct {
		name           string
		late           func(t *testing.T, wtDir string)
		keep           bool
		duringSweep    bool
		afterSweep     bool
		failCancel     bool
		failFallback   bool
		failStep       bool
		external       bool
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
		{name: "both terminal writes rejected", keep: true, failCancel: true, failFallback: true, duringSweep: true, lateFile: "active.txt", late: func(t *testing.T, wtDir string) {
			writeLateFile(t, filepath.Join(wtDir, "active.txt"))
		}},
		{name: "both terminal writes rejected external ignored work", keep: true, failCancel: true, failFallback: true, external: true, duringSweep: true, lateFile: "active.ignored", late: func(t *testing.T, wtDir string) {
			writeLateFile(t, filepath.Join(wtDir, "active.ignored"))
		}},
		{name: "failed step write retains recorded run reason", keep: true, failCancel: true, failStep: true, duringSweep: true, lateFile: "failed-step.txt", late: func(t *testing.T, wtDir string) {
			writeLateFile(t, filepath.Join(wtDir, "failed-step.txt"))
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
			if tc.external {
				wtDir = filepath.Join(t.TempDir(), run.ID)
				if err := d.SetRunWorktreeDir(run.ID, wtDir); err != nil {
					t.Fatal(err)
				}
			}
			gitCmd(t, gateDir, "worktree", "add", "--detach", wtDir, head)

			if tc.failCancel {
				conn, err := sql.Open("sqlite", p.DB())
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				statuses := "'cancelled'"
				if tc.failFallback {
					statuses += ", 'failed'"
				}
				if _, err := conn.Exec(`CREATE TRIGGER reject_terminal_cancel BEFORE UPDATE OF status ON runs WHEN NEW.status IN (` + statuses + `) BEGIN SELECT RAISE(FAIL, 'cancel transaction rejected'); END`); err != nil {
					t.Fatal(err)
				}
				if tc.failStep {
					if _, err := conn.Exec(`CREATE TRIGGER reject_step_failure BEFORE UPDATE OF status ON step_results WHEN NEW.status = 'failed' BEGIN SELECT RAISE(FAIL, 'step failure rejected'); END`); err != nil {
						t.Fatal(err)
					}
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
				wantStatus := types.RunFailed
				if tc.failFallback {
					wantStatus = types.RunRunning
				}
				failureMessage := "cancel transaction rejected"
				if tc.failStep {
					failureMessage = "step failure rejected"
				}
				if err == nil || !strings.Contains(err.Error(), failureMessage) || readErr != nil || recorded.Status != wantStatus || run.Status != types.RunFailed {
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
			parkedPRWritersStopped = func(dir, _ string) error {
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
			if tc.failFallback {
				conn, err := sql.Open("sqlite", p.DB())
				if err != nil {
					t.Fatal(err)
				}
				_, err = conn.Exec(`DROP TRIGGER reject_terminal_cancel`)
				conn.Close()
				if err != nil {
					t.Fatal(err)
				}
				if err := d.Close(); err != nil {
					t.Fatal(err)
				}
				d, err = db.Open(p.DB())
				if err != nil {
					t.Fatal(err)
				}
				defer d.Close()
				layout, err := validatedWorktreeLayout(d, p, config.DefaultGlobalConfig())
				if err != nil {
					t.Fatal(err)
				}
				recoverOnStartup(d, p, NewRunManager(d, p, nil), layout)
				recovered, err := d.GetRun(run.ID)
				if err != nil || recovered.Status != types.RunFailed || recovered.Error == nil || *recovered.Error != "daemon crashed during execution" {
					t.Fatalf("restart did not replace the active run's error: run=%+v, error=%v", recovered, err)
				}
				assertLateWork(t, wtDir, true, "restart cleanup")
				reapWorktrees(d, p, worktreeReapPolicy{Retention: time.Nanosecond}, time.Now().Add(time.Hour))
				assertLateWork(t, wtDir, true, "retention after restart")
				NewRunManager(d, p, nil).removeRunWorktree(repo.ID, run.ID, gateDir, wtDir, "run_finished")
				assertLateWork(t, wtDir, true, "finished-run cleanup after restart")
			}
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

func TestParkedPRCleanupRechecksEachEntryPointAfterItsSweep(t *testing.T) {
	for _, entry := range []string{"live", "startup", "retention"} {
		for _, scenario := range []string{"late file", "failed cancellation late file", "writer stopped", "writer remains", "unreadable list"} {
			t.Run(entry+"/"+scenario, func(t *testing.T) {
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
				status, reason := types.RunCancelled, types.RunCancelReasonPRClosedWhileParked
				if scenario == "failed cancellation late file" {
					status, reason = types.RunFailed, "cancel run after its PR was closed: cancel transaction rejected"
					step, err := d.InsertStepResult(run.ID, types.StepReview)
					if err != nil {
						t.Fatal(err)
					}
					if err := d.FailStep(step.ID, reason, 0); err != nil {
						t.Fatal(err)
					}
				}
				if err := d.UpdateRunErrorStatus(run.ID, reason, status); err != nil {
					t.Fatal(err)
				}
				wtDir := p.WorktreeDir(repo.ID, run.ID)
				if entry == "startup" {
					wtDir = filepath.Join(t.TempDir(), run.ID)
					if err := d.SetRunWorktreeDir(run.ID, wtDir); err != nil {
						t.Fatal(err)
					}
				}
				gitCmd(t, p.RepoDir(repo.ID), "worktree", "add", "--detach", wtDir, head)
				if err := pipeline.UnsavedWorktreeWork(context.Background(), wtDir); err != nil {
					t.Fatalf("fixture must start clean: %v", err)
				}
				oldSweep, oldStopped := sweepRunWorktrees, parkedPRWritersStopped
				t.Cleanup(func() { sweepRunWorktrees, parkedPRWritersStopped = oldSweep, oldStopped })
				swept, checked := false, false
				lateFile := scenario == "late file" || scenario == "failed cancellation late file"
				sweepRunWorktrees = func(root string, wts []procreap.Worktree, reason string) {
					if len(wts) != 1 || wts[0].Dir != wtDir {
						t.Fatalf("sweep targets = %+v, want the selected checkout %s", wts, wtDir)
					}
					if lateFile {
						writeLateFile(t, filepath.Join(wtDir, "late.txt"))
					}
					swept = true
				}
				parkedPRWritersStopped = func(dir, _ string) error {
					if !swept || dir != wtDir {
						t.Fatalf("writer check preceded its checkout's sweep: swept=%v, dir=%s", swept, dir)
					}
					checked = true
					if scenario == "writer remains" || scenario == "unreadable list" {
						return errors.New(scenario)
					}
					return nil
				}
				switch entry {
				case "live":
					NewRunManager(d, p, nil).removeRunWorktree(repo.ID, run.ID, p.RepoDir(repo.ID), wtDir, "run_finished")
				case "startup":
					cleanupOrphanWorktrees(d, p, leftoverRecordedRunWorktrees(d, p))
				case "retention":
					reapWorktrees(d, p, worktreeReapPolicy{Retention: time.Nanosecond}, time.Now().Add(time.Hour))
				}
				if !swept || !checked {
					t.Fatalf("selected checkout skipped its post-sweep check: swept=%v, checked=%v", swept, checked)
				}
				assertLateWork(t, wtDir, scenario != "writer stopped", entry)
				if lateFile {
					content, err := os.ReadFile(filepath.Join(wtDir, "late.txt"))
					if err != nil || string(content) != "late work\n" {
						t.Fatalf("%s lost work written during its sweep: %q, error=%v", entry, content, err)
					}
				}
			})
		}
	}
}

func TestParkedPRRetentionPolicyDoesNotProbeWriters(t *testing.T) {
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
	oldSweep, oldStopped := sweepRunWorktrees, parkedPRWritersStopped
	t.Cleanup(func() { sweepRunWorktrees, parkedPRWritersStopped = oldSweep, oldStopped })
	writerChecks, sweepTargets := 0, 0
	parkedPRWritersStopped = func(string, string) error { writerChecks++; return errors.New("writer remains") }
	sweepRunWorktrees = func(_ string, wts []procreap.Worktree, _ string) { sweepTargets += len(wts) }
	policy, now := worktreeReapPolicy{}, time.Now()
	if retained := retainedDefaultTreeRunIDs(d, p, policy, now); !retained[run.ID] {
		t.Fatal("startup must spare processes in a checkout the retention policy keeps")
	}
	reapWorktrees(d, p, policy, now)
	if writerChecks != 0 || sweepTargets != 0 {
		t.Fatalf("retained checkout inspected writers or swept processes: checks=%d, targets=%d", writerChecks, sweepTargets)
	}
	assertLateWork(t, wtDir, true, "retention policy")
}

func TestRemoveRunWorktreeKeepsActiveRun(t *testing.T) {
	for _, status := range []types.RunStatus{types.RunPending, types.RunRunning} {
		t.Run(string(status), func(t *testing.T) {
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
			if err := d.UpdateRunStatus(run.ID, status); err != nil {
				t.Fatal(err)
			}
			wtDir := p.WorktreeDir(repo.ID, run.ID)
			gitCmd(t, p.RepoDir(repo.ID), "worktree", "add", "--detach", wtDir, head)
			NewRunManager(d, p, nil).removeRunWorktree(repo.ID, run.ID, p.RepoDir(repo.ID), wtDir, "run_finished")
			assertLateWork(t, wtDir, true, "active-row guard")
		})
	}
}

func TestParkedPRCleanupKeepsWorkWhenStepsUnreadable(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	reason := "daemon crashed during execution"
	run := &db.Run{ID: "failed-run", Status: types.RunFailed, Error: &reason}
	if refusal := parkedPRCancelCleanupReason(context.Background(), d, run, t.TempDir(), t.TempDir(), true); refusal == "" {
		t.Fatal("an unreadable step history must retain the failed run's checkout")
	}
}
