package pipeline

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/types"
)

// prObserverStep stands in for the CI step's parked-gate PR read.
type prObserverStep struct {
	name        types.StepName
	observation atomic.Pointer[ParkedPRObservation]
	calls       atomic.Int64
}

func (s *prObserverStep) Name() types.StepName { return s.name }
func (s *prObserverStep) Execute(*StepContext) (*StepOutcome, error) {
	return &StepOutcome{}, nil
}
func (s *prObserverStep) ObserveParkedGatePR(*StepContext) (ParkedPRObservation, error) {
	s.calls.Add(1)
	if got := s.observation.Load(); got != nil {
		return *got, nil
	}
	return ParkedPRObservation{}, errors.New("provider unavailable")
}

// parkOnlyStep parks at an ordinary gate and reconciles nothing itself.
type parkOnlyStep struct{ name types.StepName }

func (s parkOnlyStep) Name() types.StepName { return s.name }
func (s parkOnlyStep) Execute(*StepContext) (*StepOutcome, error) {
	return &StepOutcome{
		NeedsApproval: true,
		Findings:      `{"findings":[{"id":"review-1","severity":"warning","description":"needs a decision","action":"ask-user"}],"summary":"waiting"}`,
	}, nil
}

// TestExecutor_RecoveredNonCIGateEndsWhenThePRMergedElsewhere covers the
// daemon-restart half of issue #1914: a Review gate restored from the database
// whose PR merged at a head the run never validated must end cancelled, with
// the PR state recorded, instead of resuming its park forever.
func TestExecutor_RecoveredNonCIGateEndsWhenThePRMergedElsewhere(t *testing.T) {
	database, p, run, repo := setupTest(t)
	if err := database.UpdateRunStatus(run.ID, types.RunRunning); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunPRURL(run.ID, "https://gitlab.com/test/repo/-/merge_requests/42"); err != nil {
		t.Fatal(err)
	}
	review, err := database.InsertStepResult(run.ID, types.StepReview)
	if err != nil {
		t.Fatal(err)
	}
	ci, err := database.InsertStepResult(run.ID, types.StepCI)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.StartStep(review.ID); err != nil {
		t.Fatal(err)
	}
	findings := `{"findings":[{"id":"review-1","severity":"warning","description":"needs a decision","action":"ask-user"}],"summary":"waiting"}`
	if err := database.SetStepFindings(review.ID, findings); err != nil {
		t.Fatal(err)
	}
	if _, err := database.InsertReviewStepRound(review.ID, 1, "initial", &findings, nil, run.HeadSHA, 10); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateStepStatusWithDuration(review.ID, types.StepStatusAwaitingApproval, 10); err != nil {
		t.Fatal(err)
	}
	if err := database.SetRunAwaitingAgent(run.ID); err != nil {
		t.Fatal(err)
	}
	run, err = database.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}

	observer := &prObserverStep{name: types.StepCI}
	observer.observation.Store(&ParkedPRObservation{State: ParkedPRMerged})
	exec := NewExecutor(database, p, nil, nil, []Step{parkOnlyStep{name: types.StepReview}, observer}, nil)
	exec.SetGateReconcileTimings(10*time.Millisecond, time.Second)

	done := make(chan error, 1)
	go func() { done <- exec.Resume(context.Background(), run, repo, t.TempDir()) }()
	select {
	case err := <-done:
		if err == nil || err.Error() != types.RunCancelReasonPRMergedUnvalidated {
			t.Fatalf("Resume() error = %v, want %q", err, types.RunCancelReasonPRMergedUnvalidated)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("recovered review gate did not end after its PR merged")
	}

	got, err := database.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != types.RunCancelled || got.Error == nil || *got.Error != types.RunCancelReasonPRMergedUnvalidated || got.PRState == nil || *got.PRState != "merged" || got.AwaitingAgentSince != nil {
		t.Fatalf("recovered run = status %s error %v pr_state %v awaiting %v", got.Status, got.Error, got.PRState, got.AwaitingAgentSince)
	}
	for _, id := range []string{review.ID, ci.ID} {
		step, err := database.GetStepResult(id)
		if err != nil {
			t.Fatal(err)
		}
		if step.Status != types.StepStatusSkipped {
			t.Fatalf("step %s = %s, want skipped", step.StepName, step.Status)
		}
	}
}

// TestExecutor_ParkedGatePRObservationScope pins where the new check does not
// apply: a run with no PR yet, and a step that reconciles its own gate (CI),
// never consult the observer.
func TestExecutor_ParkedGatePRObservationScope(t *testing.T) {
	t.Run("no PR URL", func(t *testing.T) {
		database, p, run, repo := setupTest(t)
		observer := &prObserverStep{name: types.StepCI}
		observer.observation.Store(&ParkedPRObservation{State: ParkedPRClosed})
		exec := NewExecutor(database, p, nil, nil, []Step{parkOnlyStep{name: types.StepReview}, observer}, nil)
		exec.SetGateReconcileTimings(5*time.Millisecond, time.Second)

		done := make(chan error, 1)
		go func() { done <- exec.Execute(context.Background(), run, repo, t.TempDir()) }()
		waitForStepStatus(t, database, run.ID, types.StepReview, types.StepStatusAwaitingApproval)
		time.Sleep(50 * time.Millisecond)
		if calls := observer.calls.Load(); calls != 0 {
			t.Fatalf("observer called %d times for a run with no PR", calls)
		}
		if err := exec.Respond(types.StepReview, types.ActionAbort, nil); err != nil {
			t.Fatal(err)
		}
		<-done
	})
	t.Run("self-reconciling CI gate", func(t *testing.T) {
		database, p, run, repo := setupTest(t)
		if err := database.UpdateRunPRURL(run.ID, "https://github.com/test/repo/pull/42"); err != nil {
			t.Fatal(err)
		}
		run, _ = database.GetRun(run.ID)
		observer := &prObserverStep{name: types.StepPR}
		observer.observation.Store(&ParkedPRObservation{State: ParkedPRClosed})
		ci := &reconcilingApprovalStep{name: types.StepCI}
		exec := NewExecutor(database, p, nil, nil, []Step{observer, ci}, nil)
		exec.SetGateReconcileTimings(5*time.Millisecond, time.Second)

		done := make(chan error, 1)
		go func() { done <- exec.Execute(context.Background(), run, repo, t.TempDir()) }()
		waitForStepStatus(t, database, run.ID, types.StepCI, types.StepStatusAwaitingApproval)
		time.Sleep(50 * time.Millisecond)
		if calls := observer.calls.Load(); calls != 0 {
			t.Fatalf("observer called %d times for a CI gate that reconciles itself", calls)
		}
		if ci.calls.Load() == 0 {
			t.Fatal("CI gate never reconciled")
		}
		if err := exec.Respond(types.StepCI, types.ActionAbort, nil); err != nil {
			t.Fatal(err)
		}
		<-done
	})
}
