package pipeline

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// lateReviewFix sends the fix response a driver records for a late accepted
// Review finding: the selection names a finding the closed review gate showed.
func lateReviewFix(exec *Executor, step types.StepName) error {
	_, err := exec.RespondWithOverrides(step, types.ActionFix, []string{"journal-version-deduplication"}, nil, nil, nil, "")
	return err
}

// lateReviewFixAt sends a fix selection naming exactly the given findings.
func lateReviewFixAt(exec *Executor, step types.StepName, ids []string) error {
	_, err := exec.RespondWithOverrides(step, types.ActionFix, ids, nil, nil, nil, "")
	return err
}

// testGateFindings parks the later gate with its own ask-user finding.
const testGateFindings = `{"findings":[{"id":"regression-suite-drift","severity":"warning","file":"y.go","line":8,"description":"the tested head moved","action":"ask-user"}]}`

// sharedIDTestGateFindings parks the later gate with its own finding plus one
// whose ID the closed review gate also showed: content-derived finding IDs can
// legitimately collide across gates.
const sharedIDTestGateFindings = `{"findings":[` +
	`{"id":"journal-version-deduplication","severity":"warning","file":"t.go","line":2,"description":"own test finding","action":"ask-user"},` +
	`{"id":"regression-suite-drift","severity":"warning","file":"y.go","line":8,"description":"the tested head moved","action":"ask-user"}]}`

// approveClosedReview runs a review gate to completion so a later step owns the
// run, which is the state a late accepted Review finding arrives in.
func approveClosedReview(t *testing.T, exec *Executor, database *db.DB, runID string, done chan error) {
	t.Helper()
	waitForStepStatus(t, database, runID, types.StepReview, types.StepStatusAwaitingApproval)
	if _, err := exec.RespondWithOverrides(types.StepReview, types.ActionApprove, nil, nil, nil, nil, ""); err != nil {
		t.Fatal(err)
	}
	waitForStepStatus(t, database, runID, types.StepReview, types.StepStatusCompleted)
}

// A fix response sent after the Review gate closed must be refused with the
// distinct too-late wording even while a later gate is parked - the state where
// an unnamed response would silently bind to that gate instead.
func TestExecutor_LateReviewFixWhileALaterGateIsParkedIsRefusedAsTooLate(t *testing.T) {
	database, p, run, repo := setupTest(t)
	review := &adaptiveCallStep{
		name: types.StepReview,
		fn: func(*StepContext) (*StepOutcome, error) {
			return &StepOutcome{NeedsApproval: true, Findings: declinedTestFindings}, nil
		},
	}
	test := &adaptiveCallStep{
		name: types.StepTest,
		fn: func(*StepContext) (*StepOutcome, error) {
			return &StepOutcome{NeedsApproval: true, Findings: testGateFindings}, nil
		},
	}
	exec := NewExecutor(database, p, nil, nil, []Step{review, test}, nil)
	done := make(chan error, 1)
	go func() { done <- exec.Execute(context.Background(), run, repo, t.TempDir()) }()
	approveClosedReview(t, exec, database, run.ID, done)
	waitForStepStatus(t, database, run.ID, types.StepTest, types.StepStatusAwaitingApproval)

	err := lateReviewFix(exec, types.StepReview)
	if err == nil {
		t.Fatal("a late review fix was accepted while a later gate was parked")
	}
	var refusal *ReviewTooLateError
	if !errors.As(err, &refusal) {
		t.Fatalf("late review fix = %v, want a structured too-late error", err)
	}
	if !strings.Contains(refusal.Message, "too late") || !strings.Contains(refusal.Message, string(types.StepReview)) {
		t.Fatalf("refusal = %q, want the distinct too-late wording naming review", refusal.Message)
	}
	if !strings.Contains(refusal.Message, string(types.StepStatusCompleted)) {
		t.Fatalf("refusal = %q, want the closed review status named", refusal.Message)
	}
	if strings.Contains(refusal.Message, "step mismatch") {
		t.Fatalf("refusal = %q, want more than the generic step mismatch", refusal.Message)
	}

	steps, err := database.GetStepsByRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range steps {
		switch s.StepName {
		case types.StepReview:
			if s.Status != types.StepStatusCompleted {
				t.Fatalf("review step = %s, want completed", s.Status)
			}
		case types.StepTest:
			if s.Status != types.StepStatusAwaitingApproval {
				t.Fatalf("later gate = %s, want still parked and untouched", s.Status)
			}
		}
	}
	// The run is still active and the gate it parked on still answers.
	if _, err := exec.RespondWithOverrides(types.StepTest, types.ActionApprove, nil, nil, nil, nil, ""); err != nil {
		t.Fatalf("the parked test gate no longer accepted a response: %v", err)
	}
	waitDone(t, done)
}

// With no gate parked at all, a late review fix is still refused with the
// distinct too-late wording, not the generic no-step error a driver can read
// as already resolved.
func TestExecutor_LateReviewFixWithNoGateParkedIsRefusedAsTooLate(t *testing.T) {
	database, p, run, repo := setupTest(t)
	release := make(chan struct{})
	review := &adaptiveCallStep{
		name: types.StepReview,
		fn: func(*StepContext) (*StepOutcome, error) {
			return &StepOutcome{NeedsApproval: true, Findings: declinedTestFindings}, nil
		},
	}
	test := &adaptiveCallStep{
		name: types.StepTest,
		fn: func(*StepContext) (*StepOutcome, error) {
			<-release
			return &StepOutcome{ExitCode: 0}, nil
		},
	}
	exec := NewExecutor(database, p, nil, nil, []Step{review, test}, nil)
	done := make(chan error, 1)
	go func() { done <- exec.Execute(context.Background(), run, repo, t.TempDir()) }()
	approveClosedReview(t, exec, database, run.ID, done)

	err := lateReviewFix(exec, types.StepReview)
	close(release)
	if err == nil {
		t.Fatal("a late review fix was accepted while no gate was parked")
	}
	var refusal *ReviewTooLateError
	if !errors.As(err, &refusal) {
		t.Fatalf("late review fix = %v, want a structured too-late error", err)
	}
	if !strings.Contains(refusal.Message, "too late") {
		t.Fatalf("refusal = %q, want the distinct too-late wording", refusal.Message)
	}
	if strings.Contains(refusal.Message, "no step awaiting approval") {
		t.Fatalf("refusal = %q, want more than the generic no-step error", refusal.Message)
	}
	if err := waitDone(t, done); err != nil {
		t.Fatalf("run did not complete cleanly after the refused late fix: %v", err)
	}
}

// A late fix naming a finding the closed review showed, sent at a later gate,
// is refused as too late rather than as an unknown finding ID: the driver must
// not read the generic unknown-ID wording as the finding being handled.
func TestExecutor_LateReviewFindingIDsAtALaterGateAreRefusedAsTooLate(t *testing.T) {
	database, p, run, repo := setupTest(t)
	review := &adaptiveCallStep{
		name: types.StepReview,
		fn: func(*StepContext) (*StepOutcome, error) {
			return &StepOutcome{NeedsApproval: true, Findings: declinedTestFindings}, nil
		},
	}
	test := &adaptiveCallStep{
		name: types.StepTest,
		fn: func(*StepContext) (*StepOutcome, error) {
			return &StepOutcome{NeedsApproval: true, Findings: testGateFindings}, nil
		},
	}
	exec := NewExecutor(database, p, nil, nil, []Step{review, test}, nil)
	done := make(chan error, 1)
	go func() { done <- exec.Execute(context.Background(), run, repo, t.TempDir()) }()
	approveClosedReview(t, exec, database, run.ID, done)
	waitForStepStatus(t, database, run.ID, types.StepTest, types.StepStatusAwaitingApproval)

	// No --step: the response binds to the parked test gate, and names a
	// finding the closed review showed.
	err := lateReviewFix(exec, types.StepTest)
	if err == nil {
		t.Fatal("a late review finding ID was accepted at a later gate")
	}
	var refusal *ReviewTooLateError
	if !errors.As(err, &refusal) {
		t.Fatalf("late review finding ID at the test gate = %v, want a structured too-late error", err)
	}
	if !strings.Contains(refusal.Message, "too late") {
		t.Fatalf("refusal = %q, want the distinct too-late wording", refusal.Message)
	}
	if strings.Contains(refusal.Message, "not shown at this gate") {
		t.Fatalf("refusal = %q, want more than the generic unknown-ID wording", refusal.Message)
	}
	if _, err := exec.RespondWithOverrides(types.StepTest, types.ActionApprove, nil, nil, nil, nil, ""); err != nil {
		t.Fatalf("the parked test gate no longer accepted a response: %v", err)
	}
	waitDone(t, done)
}

// A response naming the Review step while review has not closed yet keeps the
// generic step mismatch: too early is not too late.
func TestExecutor_ReviewTargetedResponseBeforeReviewClosesKeepsTheStepMismatch(t *testing.T) {
	database, p, run, repo := setupTest(t)
	rebase := &adaptiveCallStep{
		name: types.StepRebase,
		fn: func(*StepContext) (*StepOutcome, error) {
			return &StepOutcome{NeedsApproval: true, Findings: declinedTestFindings}, nil
		},
	}
	review := &adaptiveCallStep{
		name: types.StepReview,
		fn: func(*StepContext) (*StepOutcome, error) {
			return &StepOutcome{NeedsApproval: true, Findings: declinedTestFindings}, nil
		},
	}
	exec := NewExecutor(database, p, nil, nil, []Step{rebase, review}, nil)
	done := make(chan error, 1)
	go func() { done <- exec.Execute(context.Background(), run, repo, t.TempDir()) }()
	waitForStepStatus(t, database, run.ID, types.StepRebase, types.StepStatusAwaitingApproval)

	if err := lateReviewFix(exec, types.StepReview); err == nil || !strings.Contains(err.Error(), "step mismatch") {
		t.Fatalf("review-targeted fix while rebase is parked = %v, want the generic step mismatch", err)
	}
	if _, err := exec.RespondWithOverrides(types.StepRebase, types.ActionAbort, nil, nil, nil, nil, abortReason); err != nil {
		t.Fatal(err)
	}
	waitDone(t, done)
}

// A finding ID the closed review showed that the bound gate also shows keeps
// the bound gate's own validation: the too-late refusal never swallows a
// response the parked gate can answer.
func TestExecutor_ReviewPrefixedIDShownAtTheBoundGateKeepsItsOwnValidation(t *testing.T) {
	database, p, run, repo := setupTest(t)
	review := &adaptiveCallStep{
		name: types.StepReview,
		fn: func(*StepContext) (*StepOutcome, error) {
			return &StepOutcome{NeedsApproval: true, Findings: declinedTestFindings}, nil
		},
	}
	// The test gate's analyzer supplied an explicit ID that collides with the
	// review gate's finding ID; the parked gate shows it, so the response is
	// its own business.
	testFindings := `{"findings":[{"id":"journal-version-deduplication","severity":"warning","file":"t.go","line":2,"description":"own test finding","action":"ask-user"}]}`
	test := &adaptiveCallStep{
		name: types.StepTest,
		fn: func(*StepContext) (*StepOutcome, error) {
			return &StepOutcome{NeedsApproval: true, Findings: testFindings}, nil
		},
	}
	exec := NewExecutor(database, p, nil, nil, []Step{review, test}, nil)
	done := make(chan error, 1)
	go func() { done <- exec.Execute(context.Background(), run, repo, t.TempDir()) }()
	approveClosedReview(t, exec, database, run.ID, done)
	waitForStepStatus(t, database, run.ID, types.StepTest, types.StepStatusAwaitingApproval)

	if _, err := exec.RespondWithOverrides(types.StepTest, types.ActionApprove, nil, nil, nil, nil, ""); err != nil {
		t.Fatalf("a finding ID shared with the closed review must still be answerable at its own gate: %v", err)
	}
	waitDone(t, done)
}

// A late fix naming a finding the closed review showed is refused with the
// distinct too-late wording in a retry (continuation) run too. A continuation
// carries the closed review row WITHOUT the source's findings payload, so the
// closed review's shown IDs are resolved through carried_from; without that,
// the response re-sent to the continuation's parked gate degrades to the
// generic refusal a driver can read as already resolved.
func TestExecutor_LateReviewFixInARetryRunIsRefusedAsTooLate(t *testing.T) {
	database, p, _, repo := setupTest(t)
	names := []types.StepName{types.StepRebase, types.StepReview, types.StepTest, types.StepDocument}
	source := failedSourceRun(t, database, repo, names, types.StepTest)
	sourceSteps, err := database.GetStepsByRun(source.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.SetStepFindings(sourceSteps[1].ID, declinedTestFindings); err != nil {
		t.Fatal(err)
	}

	continuation, err := database.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatal(err)
	}
	test := &adaptiveCallStep{
		name: types.StepTest,
		fn: func(*StepContext) (*StepOutcome, error) {
			return &StepOutcome{NeedsApproval: true, Findings: testGateFindings}, nil
		},
	}
	exec := NewExecutor(database, p, &config.Config{}, nil, []Step{
		newPassStep(types.StepRebase), newPassStep(types.StepReview), test, newPassStep(types.StepDocument),
	}, nil)
	exec.SetRetrySource(source.ID)
	done := make(chan error, 1)
	go func() { done <- exec.Execute(context.Background(), continuation, repo, t.TempDir()) }()
	waitForStepStatus(t, database, continuation.ID, types.StepTest, types.StepStatusAwaitingApproval)

	// No --step: the response binds to the parked test gate and names a finding
	// the source run's closed review showed.
	err = lateReviewFix(exec, types.StepTest)
	if err == nil {
		t.Fatal("a late review finding ID was accepted at a continuation run's gate")
	}
	var refusal *ReviewTooLateError
	if !errors.As(err, &refusal) {
		t.Fatalf("late review finding ID in the continuation = %v, want the distinct too-late error", err)
	}
	if !strings.Contains(refusal.Message, "too late") {
		t.Fatalf("refusal = %q, want the distinct too-late wording", refusal.Message)
	}
	if strings.Contains(refusal.Message, "not shown at this gate") {
		t.Fatalf("refusal = %q, want more than the generic unknown-ID wording", refusal.Message)
	}

	// The continuation's own gate is untouched and still answers.
	if _, err := exec.RespondWithOverrides(types.StepTest, types.ActionApprove, nil, nil, nil, nil, ""); err != nil {
		t.Fatalf("the parked test gate no longer accepted a response: %v", err)
	}
	if err := waitDone(t, done); err != nil {
		t.Fatalf("continuation did not complete cleanly after the refused late fix: %v", err)
	}
}

// A fix selection that omits a finding the bound gate itself shows keeps the
// gate's own correctable refusal even when the selection also names a finding
// the closed review showed: the final too-late error must never hide a
// response a corrected resend could still record at that gate.
func TestExecutor_SharedIDIncompleteSelectionKeepsTheBoundGatesOwnRefusal(t *testing.T) {
	database, p, run, repo := setupTest(t)
	review := &adaptiveCallStep{
		name: types.StepReview,
		fn: func(*StepContext) (*StepOutcome, error) {
			return &StepOutcome{NeedsApproval: true, Findings: declinedTestFindings}, nil
		},
	}
	var testRuns atomic.Int32
	test := &adaptiveCallStep{
		name: types.StepTest,
		fn: func(*StepContext) (*StepOutcome, error) {
			if testRuns.Add(1) > 1 {
				return &StepOutcome{ExitCode: 0}, nil
			}
			return &StepOutcome{NeedsApproval: true, Findings: sharedIDTestGateFindings}, nil
		},
	}
	exec := NewExecutor(database, p, nil, nil, []Step{review, test}, nil)
	done := make(chan error, 1)
	go func() { done <- exec.Execute(context.Background(), run, repo, t.TempDir()) }()
	approveClosedReview(t, exec, database, run.ID, done)
	waitForStepStatus(t, database, run.ID, types.StepTest, types.StepStatusAwaitingApproval)

	_, err := exec.RespondWithOverrides(types.StepTest, types.ActionFix, []string{"journal-version-deduplication"}, nil, nil, nil, "")
	var tooLate *ReviewTooLateError
	if errors.As(err, &tooLate) {
		t.Fatalf("refusal = %q, want the gate's own correctable refusal, not the final too-late error", tooLate.Message)
	}
	var refusal *RespondRefusal
	if !errors.As(err, &refusal) {
		t.Fatalf("incomplete selection at the bound gate = %v, want a structured gate refusal", err)
	}
	if !slices.Equal(refusal.Missing, []string{"regression-suite-drift"}) {
		t.Fatalf("missing = %v, want the gate's own unaddressed finding", refusal.Missing)
	}
	if !strings.Contains(refusal.Message, "not addressed") {
		t.Fatalf("refusal = %q, want the gate's own incomplete-selection wording", refusal.Message)
	}

	// The corrected selection is accepted at its own gate and the run completes.
	if _, err := exec.RespondWithOverrides(types.StepTest, types.ActionFix, []string{"journal-version-deduplication", "regression-suite-drift"}, nil, nil, nil, ""); err != nil {
		t.Fatalf("the corrected selection was not accepted at its own gate: %v", err)
	}
	if err := waitDone(t, done); err != nil {
		t.Fatalf("run did not complete after the corrected selection: %v", err)
	}
}

// A selection naming both a foreign closed-review ID and an ID the bound gate
// shows is refused as too late naming only the foreign ID: the shared ID is
// the bound gate's own business, and the gate still answers afterwards.
func TestExecutor_MixedSelectionIsRefusedAsTooLateNamingOnlyTheForeignID(t *testing.T) {
	database, p, run, repo := setupTest(t)
	// The closed review showed the shared ID and a foreign one; the parked test
	// gate shows the shared ID and its own.
	reviewFindings := `{"findings":[` +
		`{"id":"journal-version-deduplication","severity":"error","file":"x.js","line":497,"description":"dedup checks only the last event","action":"ask-user"},` +
		`{"id":"stale-review-note","severity":"warning","file":"r.go","line":11,"description":"superseded note","action":"ask-user"}]}`
	review := &adaptiveCallStep{
		name: types.StepReview,
		fn: func(*StepContext) (*StepOutcome, error) {
			return &StepOutcome{NeedsApproval: true, Findings: reviewFindings}, nil
		},
	}
	test := &adaptiveCallStep{
		name: types.StepTest,
		fn: func(*StepContext) (*StepOutcome, error) {
			return &StepOutcome{NeedsApproval: true, Findings: sharedIDTestGateFindings}, nil
		},
	}
	exec := NewExecutor(database, p, nil, nil, []Step{review, test}, nil)
	done := make(chan error, 1)
	go func() { done <- exec.Execute(context.Background(), run, repo, t.TempDir()) }()
	approveClosedReview(t, exec, database, run.ID, done)
	waitForStepStatus(t, database, run.ID, types.StepTest, types.StepStatusAwaitingApproval)

	err := lateReviewFixAt(exec, types.StepTest, []string{"journal-version-deduplication", "stale-review-note", "regression-suite-drift"})
	var refusal *ReviewTooLateError
	if !errors.As(err, &refusal) {
		t.Fatalf("mixed selection = %v, want a structured too-late error", err)
	}
	if !strings.Contains(refusal.Message, "stale-review-note") || !strings.Contains(refusal.Message, "too late") {
		t.Fatalf("refusal = %q, want the too-late wording naming the foreign ID", refusal.Message)
	}
	if strings.Contains(refusal.Message, "regression-suite-drift") || strings.Contains(refusal.Message, "journal-version-deduplication") {
		t.Fatalf("refusal = %q, want only the foreign ID named, not an ID the bound gate can answer", refusal.Message)
	}
	if _, err := exec.RespondWithOverrides(types.StepTest, types.ActionApprove, nil, nil, nil, nil, ""); err != nil {
		t.Fatalf("the parked test gate no longer accepted a response: %v", err)
	}
	waitDone(t, done)
}
