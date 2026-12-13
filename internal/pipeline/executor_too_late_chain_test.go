package pipeline

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// A late fix naming a finding the closed review showed is refused with the
// distinct too-late wording after TWO retries. Each continuation carries the
// closed review row WITHOUT its findings payload, and a carried row aliases
// its origin through RoundsStepID, so the executor's carried lookup reaches
// the original review row in one hop. This pins that flattening: a lookup
// that stopped at an intermediate carried row would degrade the response to
// the generic refusal a driver can read as already resolved.
func TestExecutor_LateReviewFixAfterTwoRetriesIsRefusedAsTooLate(t *testing.T) {
	database, p, _, repo := setupTest(t)
	names := []types.StepName{types.StepRebase, types.StepReview, types.StepTest, types.StepDocument}

	// The source run failed at test on an agent invocation error; its
	// completed review carries the closed gate's findings payload.
	source := failedSourceRun(t, database, repo, names, types.StepTest)
	sourceSteps, err := database.GetStepsByRun(source.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.SetStepFindings(sourceSteps[1].ID, declinedTestFindings); err != nil {
		t.Fatal(err)
	}

	// First retry: a real continuation of the source whose own test step
	// fails on an agent invocation error, so the failure is retryable again.
	firstRetry, err := database.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatal(err)
	}
	invocationFailure := &adaptiveCallStep{
		name: types.StepTest,
		fn: func(*StepContext) (*StepOutcome, error) {
			return nil, ErrAgentInvocationFailed
		},
	}
	execFirst := NewExecutor(database, p, &config.Config{}, nil, []Step{
		newPassStep(types.StepRebase), newPassStep(types.StepReview), invocationFailure, newPassStep(types.StepDocument),
	}, nil)
	execFirst.SetRetrySource(source.ID)
	doneFirst := make(chan error, 1)
	go func() { doneFirst <- execFirst.Execute(context.Background(), firstRetry, repo, t.TempDir()) }()
	if err := waitDone(t, doneFirst); err == nil {
		t.Fatal("first retry did not fail at test as the fixture requires")
	}

	// Second retry: a real continuation of the first retry, parked at test.
	secondRetry, err := database.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatal(err)
	}
	test := &adaptiveCallStep{
		name: types.StepTest,
		fn: func(*StepContext) (*StepOutcome, error) {
			return &StepOutcome{NeedsApproval: true, Findings: testGateFindings}, nil
		},
	}
	execSecond := NewExecutor(database, p, &config.Config{}, nil, []Step{
		newPassStep(types.StepRebase), newPassStep(types.StepReview), test, newPassStep(types.StepDocument),
	}, nil)
	execSecond.SetRetrySource(firstRetry.ID)
	doneSecond := make(chan error, 1)
	go func() { doneSecond <- execSecond.Execute(context.Background(), secondRetry, repo, t.TempDir()) }()
	waitForStepStatus(t, database, secondRetry.ID, types.StepTest, types.StepStatusAwaitingApproval)

	// The second retry's review row is carried from the ORIGINAL review row:
	// a carried row aliases its origin through RoundsStepID, so the executor's
	// one-hop lookup always reaches the row that has the payload even across
	// several retries.
	secondSteps, err := database.GetStepsByRun(secondRetry.ID)
	if err != nil {
		t.Fatal(err)
	}
	secondReview := secondSteps[1]
	if secondReview.StepName != types.StepReview || secondReview.FindingsJSON != nil {
		t.Fatalf("second retry's review row = %+v, want a carried row without findings", secondReview)
	}
	if secondReview.CarriedFrom == nil || *secondReview.CarriedFrom != sourceSteps[1].ID {
		t.Fatalf("second retry carried from = %v, want the original review row %s", secondReview.CarriedFrom, sourceSteps[1].ID)
	}

	// No --step: the response binds to the parked test gate and names a
	// finding only the ORIGINAL closed review showed.
	err = lateReviewFix(execSecond, types.StepTest)
	if err == nil {
		t.Fatal("a late review finding ID was accepted at the second retry's gate")
	}
	var refusal *ReviewTooLateError
	if !errors.As(err, &refusal) {
		t.Fatalf("late review fix after two retries = %v, want the distinct too-late error", err)
	}
	if !strings.Contains(refusal.Message, "too late") {
		t.Fatalf("refusal = %q, want the distinct too-late wording", refusal.Message)
	}
	if strings.Contains(refusal.Message, "not shown at this gate") {
		t.Fatalf("refusal = %q, want more than the generic unknown-ID wording", refusal.Message)
	}

	// The second retry's own gate is untouched and still answers.
	if _, err := execSecond.RespondWithOverrides(types.StepTest, types.ActionApprove, nil, nil, nil, nil, ""); err != nil {
		t.Fatalf("the parked test gate no longer accepted a response: %v", err)
	}
	if err := waitDone(t, doneSecond); err != nil {
		t.Fatalf("second retry did not complete cleanly after the refused late fix: %v", err)
	}
}
