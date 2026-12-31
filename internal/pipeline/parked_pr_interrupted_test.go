package pipeline

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/custody"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/scm"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// parkForFix parks executor at a Review gate that accepts a fix for review-1.
func parkForFix(t *testing.T, database *db.DB, executor *Executor, run *db.Run) {
	t.Helper()
	step, err := database.InsertStepResult(run.ID, types.StepReview)
	if err != nil {
		t.Fatal(err)
	}
	findings := ordinaryParkFindings
	round, err := database.InsertStepRound(step.ID, 1, "initial", &findings, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	executor.waiting = true
	executor.waitingStep = types.StepReview
	executor.waitingFindings = findings
	executor.waitingStepResultID = step.ID
	executor.waitingRoundID = round.ID
	executor.waitingRun = run
}

// TestExecutor_InterruptedParkedCancelDoesNotStrandALaterRepair: the recovery
// ref is on disk, but no cancellation was recorded (the daemon stopped in
// between, or Git reported a failure after it published the ref). The gate is
// parked again, the operator asks for one more repair, and that repair's head
// must still be preservable - also when the repair rewrites the pinned commit.
func TestExecutor_InterruptedParkedCancelDoesNotStrandALaterRepair(t *testing.T) {
	for _, tc := range []struct {
		name   string
		commit []string
	}{
		{"appended repair", []string{"commit", "--allow-empty", "-m", "later repair"}},
		{"rewritten repair", []string{"commit", "--amend", "-m", "later repair"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, p, run, _ := setupTest(t)
			dir := t.TempDir()
			initGitRepo(t, dir)
			prURL := "https://github.com/test/repo/pull/42"
			run.PRURL, run.LastPushedSHA = &prURL, &run.BaseSHA
			ctx := context.Background()
			pinned, err := git.HeadSHA(ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			if err := custody.PreserveRecoveryHead(ctx, dir, run.ID, pinned); err != nil {
				t.Fatal(err)
			}

			executor := NewExecutor(database, p, nil, nil, nil, nil)
			executor.workDir = dir
			if err := database.UpdateRunPRURL(run.ID, *run.PRURL); err != nil {
				t.Fatal(err)
			}
			if err := database.UpdateRunPublication(run.ID, db.PushBinding{HeadSHA: *run.LastPushedSHA, TargetKind: "upstream", TargetFingerprint: "test", Ref: "refs/heads/feature"}); err != nil {
				t.Fatal(err)
			}
			parkForFix(t, database, executor, run)
			if err := executor.Respond(types.StepReview, types.ActionFix, []string{"review-1"}); err != nil {
				t.Fatal(err)
			}
			response, _, err := executor.waitForApprovalOrReconcile(ctx, findingsParkStep{name: types.StepReview}, &StepContext{Run: run}, "", false)
			if err != nil || response.action != types.ActionFix {
				t.Fatalf("wait = %+v, %v; want the fix response", response, err)
			}

			execGit(t, dir, tc.commit...)
			later, err := git.HeadSHA(ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			if !executor.preserveUnpublishedTerminalHead(ctx, run, later) {
				t.Fatalf("the interrupted cancellation's ref at %s strands the later repair %s", pinned, later)
			}
			anchored, exists, err := git.DirectRefTarget(ctx, dir, custody.RecoveryRef(run.ID))
			if err != nil || !exists || anchored != later {
				t.Fatalf("recovery ref = %q, exists=%v, err=%v; want %s", anchored, exists, err, later)
			}
		})
	}
}

// TestExecutor_InterruptedPinKeepsEvidenceTheWorktreeDoesNotHold: a recovery
// ref whose commit the worktree head does not contain is the only copy of that
// commit, so neither a gate response nor terminalization may move it.
func TestExecutor_InterruptedPinKeepsEvidenceTheWorktreeDoesNotHold(t *testing.T) {
	database, p, run, _ := setupTest(t)
	dir := t.TempDir()
	initGitRepo(t, dir)
	ctx := context.Background()
	only, err := git.HeadSHA(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := custody.PreserveRecoveryHead(ctx, dir, run.ID, only); err != nil {
		t.Fatal(err)
	}
	execGit(t, dir, "commit", "--amend", "-m", "unrelated rewrite")
	head, err := git.HeadSHA(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	executor := NewExecutor(database, p, nil, nil, nil, nil)
	executor.workDir = dir
	prURL := "https://github.com/test/repo/pull/42"
	run.PRURL, run.LastPushedSHA = &prURL, &run.BaseSHA
	if err := database.UpdateRunPRURL(run.ID, *run.PRURL); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunPublication(run.ID, db.PushBinding{HeadSHA: *run.LastPushedSHA, TargetKind: "upstream", TargetFingerprint: "test", Ref: "refs/heads/feature"}); err != nil {
		t.Fatal(err)
	}
	parkForFix(t, database, executor, run)
	if err := executor.Respond(types.StepReview, types.ActionFix, []string{"review-1"}); err == nil || !strings.Contains(err.Error(), "recovery ref") || !executor.waiting {
		t.Fatalf("Respond() = %v, waiting = %v; a fix must not start over a commit the worktree head does not contain", err, executor.waiting)
	}
	if executor.preserveUnpublishedTerminalHead(ctx, run, head) {
		t.Fatal("replaced a commit the worktree head does not contain")
	}
	anchored, exists, err := git.DirectRefTarget(ctx, dir, custody.RecoveryRef(run.ID))
	if err != nil || !exists || anchored != only {
		t.Fatalf("recovery ref = %q, exists=%v, err=%v; want %s", anchored, exists, err, only)
	}
}

// TestExecutor_ParkedCancelKeepsTheMarkerUntilAReasonIsDurable: the cancel
// transaction and FailStep are both rejected. The parked marker may only be
// cleared after the run row records why the run ended; when that write is
// rejected too, the marker stays, so a restart parks the gate again.
func TestExecutor_ParkedCancelKeepsTheMarkerUntilAReasonIsDurable(t *testing.T) {
	for _, runWriteRejected := range []bool{false, true} {
		name := "run reason recorded"
		if runWriteRejected {
			name = "no reason recorded"
		}
		t.Run(name, func(t *testing.T) {
			database, p, run, repo := setupTest(t)
			dir := t.TempDir()
			initGitRepo(t, dir)
			head, err := git.HeadSHA(context.Background(), dir)
			if err != nil {
				t.Fatal(err)
			}
			if err := database.UpdateRunHeadSHA(run.ID, head); err != nil {
				t.Fatal(err)
			}
			if err := database.UpdateRunStatus(run.ID, types.RunRunning); err != nil {
				t.Fatal(err)
			}
			step, err := database.InsertStepResult(run.ID, types.StepReview)
			if err != nil {
				t.Fatal(err)
			}
			if err := database.StartStep(step.ID); err != nil {
				t.Fatal(err)
			}
			if err := database.ParkStepForApproval(run.ID, step.ID, types.StepStatusAwaitingApproval, 0, 0, nil); err != nil {
				t.Fatal(err)
			}
			control, err := sql.Open("sqlite", p.DB())
			if err != nil {
				t.Fatal(err)
			}
			defer control.Close()
			rejected := "'cancelled'"
			if runWriteRejected {
				rejected += ", 'failed'"
			}
			for _, statement := range []string{
				`CREATE TABLE park_clear_observations (run_error TEXT)`,
				`CREATE TRIGGER reject_run_end BEFORE UPDATE OF status ON runs WHEN NEW.status IN (` + rejected + `) BEGIN SELECT RAISE(FAIL, 'run write rejected'); END`,
				`CREATE TRIGGER reject_step_failure BEFORE UPDATE OF status ON step_results WHEN NEW.status = 'failed' BEGIN SELECT RAISE(FAIL, 'step write rejected'); END`,
				`CREATE TRIGGER observe_park_clear BEFORE UPDATE OF awaiting_agent_since ON runs WHEN OLD.awaiting_agent_since IS NOT NULL AND NEW.awaiting_agent_since IS NULL BEGIN INSERT INTO park_clear_observations VALUES (OLD.error); END`,
			} {
				if _, err := control.Exec(statement); err != nil {
					t.Fatal(err)
				}
			}
			executor := NewExecutor(database, p, nil, nil, nil, nil)
			executor.workDir = dir
			if err := executor.cancelParkedRunOnTerminalPR(run, repo, &parkedPRTerminal{step: types.StepReview, state: scm.PRStateClosed, stepResultID: step.ID, verifiedHead: head}); err == nil {
				t.Fatal("the rejected cancellation must be reported")
			}
			recorded, err := database.GetRun(run.ID)
			if err != nil {
				t.Fatal(err)
			}
			if runWriteRejected {
				if recorded.AwaitingAgentSince == nil {
					t.Fatal("cleared the parked marker although no write recorded why the run ended")
				}
				return
			}
			var reason sql.NullString
			if err := control.QueryRow(`SELECT run_error FROM park_clear_observations`).Scan(&reason); err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(reason.String, "cancel run after its PR was closed: ") {
				t.Fatalf("the parked marker was cleared before the run recorded its reason: %+v", reason)
			}
			if recorded.AwaitingAgentSince != nil || recorded.Status != types.RunFailed {
				t.Fatalf("run = %+v, want failed and no longer parked", recorded)
			}
		})
	}
}

// addTestSubmodule commits a submodule named module to dir and leaves it
// initialized, as `commands.prepare` does in a run worktree.
func addTestSubmodule(t *testing.T, dir string) string {
	t.Helper()
	source := t.TempDir()
	initGitRepo(t, source)
	execGit(t, dir, "-c", "protocol.file.allow=always", "submodule", "add", source, "module")
	execGit(t, dir, "commit", "-m", "add module")
	module := filepath.Join(dir, "module")
	execGit(t, module, "config", "user.email", "test@test.com")
	execGit(t, module, "config", "user.name", "Test")
	return module
}

func ignoreInRepo(t *testing.T, dir, pattern string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	exclude, err := git.Run(ctx, dir, "rev-parse", "--path-format=absolute", "--git-path", "info/exclude")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exclude, []byte(pattern+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestUnsavedWorktreeWork_Submodules: git status of the superproject never
// reports a submodule's ignored files or its unpublished commits, and removing
// the worktree deletes both.
func TestUnsavedWorktreeWork_Submodules(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(t *testing.T, dir, module string)
		unsaved bool
	}{
		{name: "clean initialized submodule", prepare: func(*testing.T, string, string) {}},
		{name: "uninitialized submodule", prepare: func(t *testing.T, dir, _ string) {
			execGit(t, dir, "submodule", "deinit", "-f", "module")
		}},
		{name: "ignored file", unsaved: true, prepare: func(t *testing.T, _, module string) {
			ignoreInRepo(t, module, "*.ignored")
			writeTestFile(t, module, "work.ignored", "partial work\n")
		}},
		{name: "ignored file in a nested submodule", unsaved: true, prepare: func(t *testing.T, dir, module string) {
			nested := addTestSubmodule(t, module)
			execGit(t, module, "push", "origin", "HEAD:refs/heads/nested")
			execGit(t, dir, "commit", "-am", "move module")
			if err := UnsavedWorktreeWork(context.Background(), dir); err != nil {
				t.Fatalf("the nested fixture must start clean: %v", err)
			}
			ignoreInRepo(t, nested, "*.ignored")
			writeTestFile(t, nested, "work.ignored", "partial work\n")
		}},
		{name: "unpublished commit recorded by the superproject", unsaved: true, prepare: func(t *testing.T, dir, module string) {
			execGit(t, module, "commit", "--allow-empty", "-m", "local only")
			execGit(t, dir, "commit", "-am", "move module")
		}},
		{name: "commit that only a tag contains", unsaved: true, prepare: func(t *testing.T, dir, module string) {
			execGit(t, module, "commit", "--allow-empty", "-m", "released")
			execGit(t, module, "tag", "v1")
			execGit(t, dir, "commit", "-am", "move module")
		}},
		{name: "commit after a tag", unsaved: true, prepare: func(t *testing.T, dir, module string) {
			execGit(t, module, "tag", "v1")
			execGit(t, module, "commit", "--allow-empty", "-m", "local only")
			execGit(t, dir, "commit", "-am", "move module")
		}},
		{name: "stashed repair", unsaved: true, prepare: func(t *testing.T, _, module string) {
			writeTestFile(t, module, "repair.txt", "unfinished repair")
			execGit(t, module, "stash", "push", "--include-untracked", "-m", "repair")
		}},
		{name: "older unpublished stash", unsaved: true, prepare: func(t *testing.T, _, module string) {
			writeTestFile(t, module, "repair.txt", "older repair")
			execGit(t, module, "stash", "push", "--include-untracked", "-m", "older")
			writeTestFile(t, module, "repair.txt", "newer repair")
			execGit(t, module, "stash", "push", "--include-untracked", "-m", "newer")
			execGit(t, module, "push", "origin", "refs/stash:refs/heads/saved")
		}},
		{name: "published stash", prepare: func(t *testing.T, _, module string) {
			writeTestFile(t, module, "repair.txt", "published repair")
			execGit(t, module, "stash", "push", "--include-untracked", "-m", "saved")
			execGit(t, module, "push", "origin", "refs/stash:refs/heads/saved")
		}},
		{name: "unreadable stash", unsaved: true, prepare: func(t *testing.T, _, module string) {
			path, err := git.Run(context.Background(), module, "rev-parse", "--path-format=absolute", "--git-path", "refs/stash")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(strings.Repeat("1", 40)+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "unfinished operation", unsaved: true, prepare: func(t *testing.T, _, module string) {
			path, err := git.Run(context.Background(), module, "rev-parse", "--path-format=absolute", "--git-path", "MERGE_HEAD")
			if err != nil {
				t.Fatal(err)
			}
			head, err := git.HeadSHA(context.Background(), module)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(head+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "unreadable repository", unsaved: true, prepare: func(t *testing.T, _, module string) {
			// Git skips an invalid .git directory and would answer for the
			// superproject instead.
			if err := os.Remove(filepath.Join(module, ".git")); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(module, ".git"), 0o755); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			initGitRepo(t, dir)
			module := addTestSubmodule(t, dir)
			tc.prepare(t, dir, module)
			err := UnsavedWorktreeWork(context.Background(), dir)
			if tc.unsaved && err == nil {
				t.Fatal("removing this worktree would lose work in its submodule")
			}
			if !tc.unsaved && err != nil {
				t.Fatalf("a submodule with nothing to lose must not block: %v", err)
			}
		})
	}
}

type pinScopeResumer struct{ findingsParkStep }

func (s pinScopeResumer) ResumeApprovalGate(*StepContext, string) (types.ApprovalAction, bool, error) {
	return types.ActionApprove, true, nil
}

type pinScopeReconciler struct{ pinScopeResumer }

func (s pinScopeReconciler) ReconcileApprovalGate(*StepContext) (bool, error) {
	return false, nil
}

func TestExecutor_InterruptedPinSettlementOnlyAtEligibleGates(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		published, reconciles, refuse bool
	}{
		{"inherited PR", false, false, false},
		{"CI gate", true, true, false},
		{"published review", true, false, true},
	} {
		for _, automatic := range []bool{false, true} {
			t.Run(tc.name+map[bool]string{false: "/response", true: "/resume"}[automatic], func(t *testing.T) {
				database, p, run, _ := setupTest(t)
				prURL := "https://github.com/test/repo/pull/42"
				run.PRURL, run.LastPushedSHA = &prURL, &run.BaseSHA
				if err := database.UpdateRunPRURL(run.ID, prURL); err != nil {
					t.Fatal(err)
				}
				if tc.published {
					if err := database.UpdateRunPublication(run.ID, db.PushBinding{HeadSHA: run.HeadSHA, TargetKind: "upstream", TargetFingerprint: "test", Ref: "refs/heads/feature"}); err != nil {
						t.Fatal(err)
					}
				}
				var step Step = pinScopeResumer{findingsParkStep{name: types.StepReview}}
				if tc.reconciles {
					step = pinScopeReconciler{pinScopeResumer{findingsParkStep{name: types.StepCI}}}
				}
				executor := NewExecutor(database, p, nil, nil, []Step{step}, nil)
				executor.workDir = t.TempDir()
				parkForFix(t, database, executor, run)
				executor.waitingStep = step.Name()
				if !automatic {
					err := executor.Respond(step.Name(), types.ActionApprove, nil)
					if (err != nil) != tc.refuse || executor.waiting != tc.refuse {
						t.Fatalf("response err=%v waiting=%v; want refusal=%v", err, executor.waiting, tc.refuse)
					}
					return
				}
				executor.SetGateReconcileTimings(time.Millisecond, time.Second)
				ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
				defer cancel()
				response, _, err := executor.waitForApprovalOrReconcile(ctx, step, &StepContext{Run: run}, "", true)
				if (err != nil) != tc.refuse || (!tc.refuse && response.action != types.ActionApprove) {
					t.Fatalf("resume action=%s err=%v; want refusal=%v", response.action, err, tc.refuse)
				}
			})
		}
	}
}

func TestExecutor_RefusedFixKeepsInterruptedPin(t *testing.T) {
	for _, reason := range []string{"unknown finding", "missing history", "missing round", "unknown round", "unreadable findings", "exhausted budget"} {
		t.Run(reason, func(t *testing.T) {
			database, p, run, _ := setupTest(t)
			dir := t.TempDir()
			initGitRepo(t, dir)
			ctx := context.Background()
			head, err := git.HeadSHA(ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			prURL := "https://github.com/test/repo/pull/42"
			run.PRURL = &prURL
			if err := database.UpdateRunPRURL(run.ID, prURL); err != nil {
				t.Fatal(err)
			}
			if err := database.UpdateRunPublication(run.ID, db.PushBinding{HeadSHA: head, TargetKind: "upstream", TargetFingerprint: "test", Ref: "refs/heads/feature"}); err != nil {
				t.Fatal(err)
			}
			if err := custody.PreserveRecoveryHead(ctx, dir, run.ID, head); err != nil {
				t.Fatal(err)
			}
			executor := NewExecutor(database, p, nil, nil, nil, nil)
			executor.workDir = dir
			parkForFix(t, database, executor, run)
			stepID, roundID := executor.waitingStepResultID, executor.waitingRoundID
			ids := []string{"review-1"}
			switch reason {
			case "unknown finding":
				ids = []string{"unknown"}
			case "missing round":
				executor.waitingRoundID = ""
			case "unknown round":
				executor.waitingRoundID = "missing-round"
			case "missing history":
				executor.waitingStepResultID = ""
			case "unreadable findings":
				executor.waitingFindings = "{"
			case "exhausted budget":
				if err := database.PinReviewMaxFixRounds(stepID, 1); err != nil {
					t.Fatal(err)
				}
				if _, err := database.InsertStepRound(stepID, 2, "user_fix", nil, nil, 0); err != nil {
					t.Fatal(err)
				}
			}
			if err := executor.Respond(types.StepReview, types.ActionFix, ids); err == nil || !executor.waiting {
				t.Fatalf("invalid fix changed the gate: err=%v waiting=%v", err, executor.waiting)
			}
			anchored, exists, err := git.DirectRefTarget(ctx, dir, custody.RecoveryRef(run.ID))
			if err != nil || !exists || anchored != head {
				t.Fatalf("refused fix changed custody: head=%q exists=%v err=%v", anchored, exists, err)
			}
			rounds, err := database.GetRoundsByStep(stepID)
			if err != nil {
				t.Fatal(err)
			}
			for _, round := range rounds {
				if round.ID == roundID && round.SelectedFindingIDs != nil {
					t.Fatal("refused fix persisted a finding selection")
				}
			}
		})
	}
}

func TestExecutor_ResponseWriteFailureRestoresInterruptedPin(t *testing.T) {
	for _, tc := range []struct {
		name           string
		action         types.ApprovalAction
		fixed, ignored []string
		table          string
	}{
		{"selection", types.ActionFix, []string{"review-1"}, nil, "step_rounds"},
		{"decline", types.ActionFix, nil, []string{"review-1"}, "step_rounds"},
		{"approval", types.ActionApprove, nil, nil, "step_results"},
		{"skip", types.ActionSkip, nil, nil, "step_results"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, p, run, _ := setupTest(t)
			dir := t.TempDir()
			initGitRepo(t, dir)
			ctx := context.Background()
			head, err := git.HeadSHA(ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			prURL := "https://github.com/test/repo/pull/42"
			run.PRURL = &prURL
			if err := database.UpdateRunPRURL(run.ID, prURL); err != nil {
				t.Fatal(err)
			}
			if err := database.UpdateRunPublication(run.ID, db.PushBinding{HeadSHA: head, TargetKind: "upstream", TargetFingerprint: "test", Ref: "refs/heads/feature"}); err != nil {
				t.Fatal(err)
			}
			if err := custody.PreserveRecoveryHead(ctx, dir, run.ID, head); err != nil {
				t.Fatal(err)
			}
			executor := NewExecutor(database, p, nil, nil, nil, nil)
			executor.workDir = dir
			parkForFix(t, database, executor, run)
			raw, err := sql.Open("sqlite", p.DB())
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			if _, err := raw.Exec("CREATE TRIGGER reject_response BEFORE UPDATE ON " + tc.table + " BEGIN SELECT RAISE(FAIL, 'response rejected'); END"); err != nil {
				t.Fatal(err)
			}
			_, err = executor.RespondWithOverrides(types.StepReview, tc.action, tc.fixed, tc.ignored, nil, nil, "")
			if err == nil || !strings.Contains(err.Error(), "response rejected") || !executor.waiting {
				t.Fatalf("write failure did not preserve the gate: err=%v waiting=%v", err, executor.waiting)
			}
			anchored, exists, err := git.DirectRefTarget(ctx, dir, custody.RecoveryRef(run.ID))
			if err != nil || !exists || anchored != head {
				t.Fatalf("write refusal lost custody: head=%q exists=%v err=%v", anchored, exists, err)
			}
			select {
			case response := <-executor.approvalCh:
				t.Fatalf("refused response was dispatched: %+v", response)
			default:
			}
			if _, err := raw.Exec("DROP TRIGGER reject_response"); err != nil {
				t.Fatal(err)
			}
			if _, err := executor.RespondWithOverrides(types.StepReview, tc.action, tc.fixed, tc.ignored, nil, nil, ""); err != nil {
				t.Fatalf("response did not recover when recording worked: %v", err)
			}
			if _, exists, err := git.DirectRefTarget(ctx, dir, custody.RecoveryRef(run.ID)); err != nil || exists {
				t.Fatalf("accepted response left pin: exists=%v err=%v", exists, err)
			}
		})
	}
}
