package steps

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/custody"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/scm"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// parkedObserverEnvStep is reconcileEnvStep that also forwards the CI step's
// parked-gate PR observer with the fake CLI environment.
type parkedObserverEnvStep struct{ reconcileEnvStep }

func (s parkedObserverEnvStep) ObserveParkedGatePR(ctx *pipeline.StepContext) (scm.PRState, error) {
	ctx.Env = s.env
	return s.step.(pipeline.ParkedGatePRObserver).ObserveParkedGatePR(ctx)
}

// parkingReviewStep stands in for the Review pass a CI conflict repair
// restarted: it parks at an ordinary approval gate that nobody answers.
type parkingReviewStep struct{}

func (parkingReviewStep) Name() types.StepName { return types.StepReview }
func (parkingReviewStep) Execute(*pipeline.StepContext) (*pipeline.StepOutcome, error) {
	return &pipeline.StepOutcome{
		NeedsApproval: true,
		Findings:      `{"findings":[{"id":"review-1","severity":"warning","description":"needs a decision","action":"ask-user"}],"summary":"waiting"}`,
	}, nil
}

type parkedPRFixture struct {
	database  *db.DB
	run       *db.Run
	repo      *db.Repo
	dir       string
	statePath string
	exec      *pipeline.Executor
	done      chan error
	steps     []pipeline.Step
	p         *paths.Paths
}

func startParkedReviewRun(t *testing.T) *parkedPRFixture {
	t.Helper()
	return startParkedReviewRunWithContext(t, context.Background())
}

func startParkedReviewRunWithContext(t *testing.T, ctx context.Context) *parkedPRFixture {
	t.Helper()
	database, p, run, repo, dir, statePath, env := setupCIGateReconcileTest(t)
	// The order and state of a run that a CI conflict repair sent back to
	// Review: the PR already exists and this run already pushed to it.
	prURL := "https://github.com/test/repo/pull/42"
	if err := database.UpdateRunPRURL(run.ID, prURL); err != nil {
		t.Fatal(err)
	}
	run.PRURL = &prURL
	steps := []pipeline.Step{
		parkingReviewStep{},
		reconcileEnvStep{step: &PRStep{}, env: env},
		parkedObserverEnvStep{reconcileEnvStep{step: &CIStep{pollIntervalOverride: 10 * time.Millisecond}, env: env}},
	}
	exec := pipeline.NewExecutor(database, p, &config.Config{Agent: types.AgentClaude, CITimeout: 80 * time.Millisecond}, &mockAgent{name: "test"}, steps, nil)
	exec.SetGateReconcileTimings(20*time.Millisecond, 5*time.Second)
	f := &parkedPRFixture{database: database, run: run, repo: repo, dir: dir, statePath: statePath, exec: exec, done: make(chan error, 1)}
	f.steps = steps
	f.p = p
	go func() { f.done <- exec.Execute(ctx, run, repo, dir) }()
	waitForStepNamed(t, database, run.ID, types.StepReview, types.StepStatusAwaitingApproval)
	return f
}

func (f *parkedPRFixture) setPRState(t *testing.T, state string) {
	t.Helper()
	if err := os.WriteFile(f.statePath, []byte(state+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (f *parkedPRFixture) waitDone(t *testing.T) error {
	t.Helper()
	select {
	case err := <-f.done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("parked run did not end")
		return nil
	}
}

func (f *parkedPRFixture) assertStillParked(t *testing.T) {
	t.Helper()
	time.Sleep(150 * time.Millisecond)
	select {
	case err := <-f.done:
		t.Fatalf("parked run ended early: %v", err)
	default:
	}
	got, err := f.database.GetRun(f.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != types.RunRunning || got.AwaitingAgentSince == nil {
		t.Fatalf("run = status %s awaiting %v, want still parked", got.Status, got.AwaitingAgentSince)
	}
}

func (f *parkedPRFixture) assertCancelled(t *testing.T, wantReason, wantPRState string) *db.Run {
	t.Helper()
	got, err := f.database.GetRun(f.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != types.RunCancelled || got.Error == nil || *got.Error != wantReason || got.PRState == nil || *got.PRState != wantPRState || got.AwaitingAgentSince != nil {
		t.Fatalf("run = status %s error %v pr_state %v awaiting %v, want cancelled %q with pr_state %s", got.Status, got.Error, got.PRState, got.AwaitingAgentSince, wantReason, wantPRState)
	}
	steps, err := f.database.GetStepsByRun(f.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range steps {
		switch step.StepName {
		case types.StepReview:
			// Never the success path: Review did not approve anything.
			if step.Status != types.StepStatusFailed || step.Error == nil || *step.Error != wantReason {
				t.Fatalf("review step = %s error %v, want failed with %q", step.Status, step.Error, wantReason)
			}
		case types.StepCI:
			if step.Status == types.StepStatusCompleted {
				t.Fatal("CI step completed for a run its PR ended outside")
			}
		}
	}
	return got
}

// TestParkedReviewGateCancelsWhenThePRBecomesTerminal is the #1914
// regression: a run that published its PR and then parked at Review must end
// when the PR merges or closes outside the run, instead of staying running
// with pr_state=open. A merge at the run's own head is still a cancellation,
// because the parked Review never passed.
func TestParkedReviewGateCancelsWhenThePRBecomesTerminal(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		state, reason, prState string
	}{
		{"MERGED", types.RunCancelReasonPRMergedWhileParked, "merged"},
		{"CLOSED", types.RunCancelReasonPRClosedWhileParked, "closed"},
	} {
		t.Run(tc.state, func(t *testing.T) {
			t.Parallel()
			f := startParkedReviewRun(t)
			f.setPRState(t, tc.state)
			if err := f.waitDone(t); err == nil || err.Error() != tc.reason {
				t.Fatalf("Execute() error = %v, want %q", err, tc.reason)
			}
			f.assertCancelled(t, tc.reason, tc.prState)
		})
	}
}

// TestParkedReviewGateStaysParkedWhileThePRIsOpenOrUnreadable keeps the check
// fail-closed: only a positively read terminal state can end the run.
func TestParkedReviewGateStaysParkedWhileThePRIsOpenOrUnreadable(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"OPEN", "ERROR", "UNKNOWN"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			f := startParkedReviewRun(t)
			f.setPRState(t, state)
			f.assertStillParked(t)
			if err := f.exec.Respond(types.StepReview, types.ActionAbort, nil); err != nil {
				t.Fatal(err)
			}
			f.waitDone(t)
		})
	}
}

// TestParkedReviewGateKeepsUncommittedWorkParked: a terminal PR never cancels
// a run whose worktree holds work that cancellation would lose. Cleaning the
// worktree lets the next check settle, which proves the check ran.
func TestParkedReviewGateKeepsUncommittedWorkParked(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"untracked", "ignored", "unfinished merge"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := startParkedReviewRun(t)
			var marker string
			if name == "untracked" {
				marker = filepath.Join(f.dir, "unsaved.txt")
				if err := os.WriteFile(marker, []byte("work in progress\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			} else if name == "ignored" {
				// The crash-retry predicate: an ignored file can hold an
				// agent's partial work.
				gitDir := strings.TrimSpace(gitCmd(t, f.dir, "rev-parse", "--absolute-git-dir"))
				if err := os.MkdirAll(filepath.Join(gitDir, "info"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(gitDir, "info", "exclude"), []byte("scratch.txt\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				marker = filepath.Join(f.dir, "scratch.txt")
				if err := os.WriteFile(marker, []byte("partial agent work\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			} else {
				gitDir := strings.TrimSpace(gitCmd(t, f.dir, "rev-parse", "--absolute-git-dir"))
				marker = filepath.Join(gitDir, "MERGE_HEAD")
				if err := os.WriteFile(marker, []byte(f.run.HeadSHA+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			f.setPRState(t, "CLOSED")
			f.assertStillParked(t)
			if err := os.Remove(marker); err != nil {
				t.Fatal(err)
			}
			f.waitDone(t)
			f.assertCancelled(t, types.RunCancelReasonPRClosedWhileParked, "closed")
		})
	}
}

// TestParkedReviewGatePreservesAnUnpublishedRepair covers the issue's own
// case: a CI conflict repair committed locally and restarted Review before any
// push. Cancelling must keep that commit on the run's recovery ref.
// `no-mistakes axi sync --recover` returns it when its custody checks pass;
// blocked_recover_diverged leaves it on the ref for manual reconciliation.
func TestParkedReviewGatePreservesAnUnpublishedRepair(t *testing.T) {
	t.Parallel()
	f := startParkedReviewRun(t)
	if err := os.WriteFile(filepath.Join(f.dir, "repair.txt"), []byte("conflict repair\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, f.dir, "add", "repair.txt")
	gitCmd(t, f.dir, "commit", "-m", "repair conflict")
	repairHead := strings.TrimSpace(gitCmd(t, f.dir, "rev-parse", "HEAD"))
	if err := f.database.UpdateRunHeadSHA(f.run.ID, repairHead); err != nil {
		t.Fatal(err)
	}
	f.setPRState(t, "MERGED")
	f.waitDone(t)
	got := f.assertCancelled(t, types.RunCancelReasonPRMergedWhileParked, "merged")
	if got.HeadSHA != repairHead {
		t.Fatalf("run head = %s, want the unpublished repair %s", got.HeadSHA, repairHead)
	}
	anchored := strings.TrimSpace(gitCmd(t, f.dir, "rev-parse", custody.RecoveryRef(f.run.ID)))
	if anchored != repairHead {
		t.Fatalf("recovery ref = %s, want the unpublished repair %s", anchored, repairHead)
	}
}

func waitForStepNamed(t *testing.T, database *db.DB, runID string, name types.StepName, status types.StepStatus) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		steps, err := database.GetStepsByRun(runID)
		if err == nil {
			for _, step := range steps {
				if step.StepName == name && step.Status == status {
					return
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("step %s did not reach %s", name, status)
}

// TestRecoveredParkedReviewGateCancelsWhenThePRBecomesTerminal covers the
// daemon-restart half of #1914: the reported runs sat parked across restarts,
// so a gate restored by Resume must keep watching the PR too.
func TestRecoveredParkedReviewGateCancelsWhenThePRBecomesTerminal(t *testing.T) {
	t.Parallel()
	ctx, stop := context.WithCancelCause(context.Background())
	f := startParkedReviewRunWithContext(t, ctx)
	stop(pipeline.ErrDaemonShutdown)
	if err := f.waitDone(t); !errors.Is(err, pipeline.ErrParkedAtShutdown) {
		t.Fatalf("Execute() at shutdown = %v, want the gate kept parked", err)
	}
	run, err := f.database.GetRun(f.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	resumed := pipeline.NewExecutor(f.database, f.p, &config.Config{Agent: types.AgentClaude, CITimeout: 80 * time.Millisecond}, &mockAgent{name: "test"}, f.steps, nil)
	resumed.SetGateReconcileTimings(20*time.Millisecond, 5*time.Second)
	f.done = make(chan error, 1)
	go func() { f.done <- resumed.Resume(context.Background(), run, f.repo, f.dir) }()
	f.setPRState(t, "CLOSED")
	if err := f.waitDone(t); err == nil || err.Error() != types.RunCancelReasonPRClosedWhileParked {
		t.Fatalf("Resume() error = %v, want %q", err, types.RunCancelReasonPRClosedWhileParked)
	}
	f.assertCancelled(t, types.RunCancelReasonPRClosedWhileParked, "closed")
}
