package cli

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// pastReviewRun builds a run whose Review gate has already closed (completed)
// while the Test gate is parked - the state a late accepted Review finding
// arrives in.
func (fx *axiTimeoutFixture) pastReviewRun() *ipc.RunInfo {
	run := fx.running()
	run.Steps = []ipc.StepResultInfo{
		{StepName: types.StepReview, Status: types.StepStatusCompleted},
		{StepName: types.StepTest, Status: types.StepStatusAwaitingApproval},
	}
	return run
}

// closedReviewRun builds a run past review with no gate parked.
func (fx *axiTimeoutFixture) closedReviewRun() *ipc.RunInfo {
	run := fx.running()
	run.Steps = []ipc.StepResultInfo{
		{StepName: types.StepReview, Status: types.StepStatusCompleted},
		{StepName: types.StepTest, Status: types.StepStatusRunning},
	}
	return run
}

// closedReviewRunWithShownFindings is closedReviewRun whose closed review row
// carries the findings JSON the gate showed before it completed.
func (fx *axiTimeoutFixture) closedReviewRunWithShownFindings(t *testing.T, items ...types.Finding) *ipc.RunInfo {
	raw := findingsJSON(t, items, "review")
	run := fx.closedReviewRun()
	run.Steps[0].FindingsJSON = &raw
	return run
}

// carriedClosedReviewRun is a continuation run whose closed review row was
// carried from the failed run it continues, so the run view itself names no
// findings: the shown IDs live on the source run's review row.
func (fx *axiTimeoutFixture) carriedClosedReviewRun() *ipc.RunInfo {
	run := fx.closedReviewRun()
	run.RetryOf = &ipc.RunRetryInfo{RunID: "run-source", Step: types.StepTest, Round: 1, CheckpointHeadSHA: fx.head}
	return run
}

// retrySourceRun is the failed run a continuation continues, whose closed
// review row still carries the findings it showed.
func (fx *axiTimeoutFixture) retrySourceRun(t *testing.T, items ...types.Finding) *ipc.RunInfo {
	raw := findingsJSON(t, items, "review")
	run := fx.running()
	run.ID = "run-source"
	run.Status = types.RunFailed
	run.Steps = []ipc.StepResultInfo{{StepName: types.StepReview, Status: types.StepStatusCompleted, FindingsJSON: &raw}}
	return run
}

// A parked later gate is left to the daemon even when the unnamed fix names a
// finding the closed review showed: that gate may legitimately share the ID,
// so the CLI must not preempt the executor's adjudication.
func TestAxiRespond_UnnamedFixAtAParkedLaterGateStillForwards(t *testing.T) {
	var responded atomic.Bool
	var gotStep types.StepName
	fx := newAxiTimeoutFixture(t, axiTimeoutOpts{
		respond: func(_ context.Context, raw json.RawMessage) (interface{}, error) {
			var params ipc.RespondParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			gotStep = params.Step
			responded.Store(true)
			return &ipc.RespondResult{OK: true}, nil
		},
	})
	shown := findingsJSON(t, []types.Finding{reviewCodeFinding()}, "review")
	fx.setGetRun(func(context.Context, int) (*ipc.RunInfo, error) {
		if responded.Load() {
			return fx.completed(), nil
		}
		run := fx.closedReviewRun()
		run.Steps = []ipc.StepResultInfo{
			{StepName: types.StepReview, Status: types.StepStatusCompleted, FindingsJSON: &shown},
			{StepName: types.StepTest, Status: types.StepStatusAwaitingApproval, FindingsJSON: &shown},
		}
		return run, nil
	})
	chdir(t, t.TempDir())

	out, err := executeCmd("axi", "respond", "--run", "run-timeout", "--action", "fix", "--findings", "review-1", "--wait", "3s")
	if err != nil {
		t.Fatalf("respond to the parked test gate: %v\n%s", err, out)
	}
	if !responded.Load() || gotStep != types.StepTest {
		t.Fatalf("responded step = %q (sent %v), want the test gate to receive the fix", gotStep, responded.Load())
	}
	if strings.Contains(out, "too late") {
		t.Fatalf("the parked gate was preempted by the too-late refusal:\n%s", out)
	}
}

// An unnamed fix naming a finding the closed review showed is refused as too
// late even when no gate is parked: the generic no-gate error must never read
// as the finding already being resolved.
func TestAxiRespond_UnnamedFixNamingAClosedReviewFindingIsRefusedAsTooLate(t *testing.T) {
	var responded atomic.Bool
	fx := newAxiTimeoutFixture(t, axiTimeoutOpts{
		respond: func(context.Context, json.RawMessage) (interface{}, error) {
			responded.Store(true)
			return &ipc.RespondResult{OK: true}, nil
		},
	})
	fx.setGetRun(func(context.Context, int) (*ipc.RunInfo, error) {
		return fx.closedReviewRunWithShownFindings(t, reviewCodeFinding()), nil
	})
	chdir(t, t.TempDir())

	out, err := executeCmd("axi", "respond", "--run", "run-timeout", "--action", "fix", "--findings", "review-1", "--wait", "3s")
	var ee *exitError
	if !errors.As(err, &ee) || ee.code != 2 {
		t.Fatalf("error = %v, want exit 2\n%s", err, out)
	}
	if !strings.Contains(out, "too late") || !strings.Contains(out, "belongs to that closed review") {
		t.Fatalf("output missing the distinct too-late refusal:\n%s", out)
	}
	if strings.Contains(out, "no step is awaiting approval") {
		t.Fatalf("output still carries the generic refusal:\n%s", out)
	}
	if responded.Load() {
		t.Fatal("a late unnamed fix must not reach the daemon")
	}
}

// An unnamed fix whose IDs the closed review never showed keeps the generic
// no-gate refusal, and reaches no daemon.
func TestAxiRespond_UnnamedFixNamingAnotherFindingKeepsTheGenericRefusal(t *testing.T) {
	var responded atomic.Bool
	fx := newAxiTimeoutFixture(t, axiTimeoutOpts{
		respond: func(context.Context, json.RawMessage) (interface{}, error) {
			responded.Store(true)
			return &ipc.RespondResult{OK: true}, nil
		},
	})
	fx.setGetRun(func(context.Context, int) (*ipc.RunInfo, error) {
		return fx.closedReviewRunWithShownFindings(t, reviewCodeFinding()), nil
	})
	chdir(t, t.TempDir())

	out, err := executeCmd("axi", "respond", "--run", "run-timeout", "--action", "fix", "--findings", "ci-9", "--wait", "3s")
	var ee *exitError
	if !errors.As(err, &ee) || ee.code != 1 {
		t.Fatalf("error = %v, want exit 1\n%s", err, out)
	}
	if !strings.Contains(out, "not parked at a gate") {
		t.Fatalf("output missing the generic refusal:\n%s", out)
	}
	if strings.Contains(out, "too late") {
		t.Fatalf("output carries the too-late refusal for an unrelated finding:\n%s", out)
	}
	if responded.Load() {
		t.Fatal("a response must not reach the daemon when no gate is parked")
	}
}

// A continuation run carries the closed review row without its findings
// payload, so the shown IDs are read from the source run the retry continues:
// the same late unnamed fix gets the distinct refusal there too.
func TestAxiRespond_CarriedClosedReviewFindingsResolveThroughTheRetrySource(t *testing.T) {
	var responded atomic.Bool
	fx := newAxiTimeoutFixture(t, axiTimeoutOpts{
		respond: func(context.Context, json.RawMessage) (interface{}, error) {
			responded.Store(true)
			return &ipc.RespondResult{OK: true}, nil
		},
	})
	fx.setGetRun(func(_ context.Context, n int) (*ipc.RunInfo, error) {
		if n <= 1 {
			return fx.carriedClosedReviewRun(), nil
		}
		return fx.retrySourceRun(t, reviewCodeFinding()), nil
	})
	chdir(t, t.TempDir())

	out, err := executeCmd("axi", "respond", "--run", "run-timeout", "--action", "fix", "--findings", "review-1", "--wait", "3s")
	var ee *exitError
	if !errors.As(err, &ee) || ee.code != 2 {
		t.Fatalf("error = %v, want exit 2\n%s", err, out)
	}
	if !strings.Contains(out, "too late") || !strings.Contains(out, "belongs to that closed review") {
		t.Fatalf("output missing the distinct too-late refusal:\n%s", out)
	}
	if strings.Contains(out, "no step is awaiting approval") {
		t.Fatalf("output still carries the generic refusal:\n%s", out)
	}
	if responded.Load() {
		t.Fatal("a late unnamed fix must not reach the daemon")
	}
}

// A response naming the closed Review step is refused as too late, even while a
// later gate is parked: it must never bind to that gate or read as resolved.
func TestAxiRespond_StepReviewAfterCloseIsRefusedAsTooLate(t *testing.T) {
	var responded atomic.Bool
	fx := newAxiTimeoutFixture(t, axiTimeoutOpts{
		respond: func(context.Context, json.RawMessage) (interface{}, error) {
			responded.Store(true)
			return &ipc.RespondResult{OK: true}, nil
		},
	})
	fx.setGetRun(func(context.Context, int) (*ipc.RunInfo, error) { return fx.pastReviewRun(), nil })
	chdir(t, t.TempDir())

	out, err := executeCmd("axi", "respond", "--run", "run-timeout", "--step", "review", "--action", "fix", "--findings", "review-1", "--wait", "3s")
	var ee *exitError
	if !errors.As(err, &ee) || ee.code != 2 {
		t.Fatalf("error = %v, want exit 2\n%s", err, out)
	}
	if !strings.Contains(out, "too late") || !strings.Contains(out, "review") {
		t.Fatalf("output missing the distinct too-late refusal:\n%s", out)
	}
	if strings.Contains(out, "not parked at a gate") || strings.Contains(out, "step mismatch") {
		t.Fatalf("output still carries the generic refusal:\n%s", out)
	}
	if responded.Load() {
		t.Fatal("a response targeting the closed review must not reach the daemon")
	}
}

// The same refusal fires when nothing is parked, instead of the generic
// not-at-a-gate error.
func TestAxiRespond_StepReviewAfterCloseWithNoGateParkedIsRefusedAsTooLate(t *testing.T) {
	var responded atomic.Bool
	fx := newAxiTimeoutFixture(t, axiTimeoutOpts{
		respond: func(context.Context, json.RawMessage) (interface{}, error) {
			responded.Store(true)
			return &ipc.RespondResult{OK: true}, nil
		},
	})
	fx.setGetRun(func(context.Context, int) (*ipc.RunInfo, error) { return fx.closedReviewRun(), nil })
	chdir(t, t.TempDir())

	out, err := executeCmd("axi", "respond", "--run", "run-timeout", "--step", "review", "--action", "fix", "--findings", "review-1", "--wait", "3s")
	var ee *exitError
	if !errors.As(err, &ee) || ee.code != 2 {
		t.Fatalf("error = %v, want exit 2\n%s", err, out)
	}
	if !strings.Contains(out, "too late") {
		t.Fatalf("output missing the distinct too-late refusal:\n%s", out)
	}
	if strings.Contains(out, "not parked at a gate") {
		t.Fatalf("output still carries the generic not-parked refusal:\n%s", out)
	}
	if responded.Load() {
		t.Fatal("a response targeting the closed review must not reach the daemon")
	}
}

// Responding to the parked later gate still works: the refusal only covers the
// closed review.
func TestAxiRespond_LaterGateStillAnswersWhenReviewIsClosed(t *testing.T) {
	var responded atomic.Bool
	var gotStep types.StepName
	fx := newAxiTimeoutFixture(t, axiTimeoutOpts{
		respond: func(_ context.Context, raw json.RawMessage) (interface{}, error) {
			var params ipc.RespondParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			gotStep = params.Step
			responded.Store(true)
			return &ipc.RespondResult{OK: true}, nil
		},
	})
	fx.setGetRun(func(context.Context, int) (*ipc.RunInfo, error) {
		if responded.Load() {
			return fx.completed(), nil
		}
		return fx.pastReviewRun(), nil
	})
	chdir(t, t.TempDir())

	out, err := executeCmd("axi", "respond", "--run", "run-timeout", "--step", "test", "--action", "approve", "--wait", "3s")
	if err != nil {
		t.Fatalf("respond to the parked test gate: %v\n%s", err, out)
	}
	if !responded.Load() || gotStep != types.StepTest {
		t.Fatalf("responded step = %q (sent %v), want the test gate answered", gotStep, responded.Load())
	}
}

// The executor's too-late response arrives as a structured daemon result, not
// a transport error: the CLI renders it with its help at exit 2.
func TestAxiRespond_RendersTheExecutorTooLateResult(t *testing.T) {
	var responded atomic.Bool
	fx := newAxiTimeoutFixture(t, axiTimeoutOpts{
		respond: func(context.Context, json.RawMessage) (interface{}, error) {
			responded.Store(true)
			return &ipc.RespondResult{OK: false, Refusal: pipeline.ReviewTooLateMessage(types.StepStatusCompleted), Help: pipeline.ReviewTooLateHelp}, nil
		},
	})
	fx.setGetRun(func(context.Context, int) (*ipc.RunInfo, error) {
		if responded.Load() {
			return fx.completed(), nil
		}
		return fx.awaiting(), nil
	})
	chdir(t, t.TempDir())

	out, err := executeCmd("axi", "respond", "--run", "run-timeout", "--step", "review", "--action", "fix", "--findings", "review-1", "--wait", "3s")
	var ee *exitError
	if !errors.As(err, &ee) || ee.code != 2 {
		t.Fatalf("error = %v, want exit 2\n%s", err, out)
	}
	if !strings.Contains(out, "too late") || !strings.Contains(out, "fresh pipeline pass") {
		t.Fatalf("output missing the too-late refusal and its help:\n%s", out)
	}
}

// retryChainRun builds one run in a retry chain: each continuation's Review
// row is a carried row without its findings payload, and only the original
// run's Review row has one.
func retryChainRun(id string, status types.RunStatus, retryOf *ipc.RunRetryInfo, payload string) *ipc.RunInfo {
	reviewFindings := (*string)(nil)
	if payload != "" {
		reviewFindings = &payload
	}
	run := &ipc.RunInfo{
		ID:      id,
		Branch:  "feature/timeout",
		Status:  status,
		RetryOf: retryOf,
		Steps: []ipc.StepResultInfo{
			{StepName: types.StepRebase, Status: types.StepStatusCompleted},
			{StepName: types.StepReview, Status: types.StepStatusCompleted, FindingsJSON: reviewFindings},
			{StepName: types.StepTest, Status: types.StepStatusRunning},
		},
	}
	return run
}

// After TWO retries every intermediate Review row is a carried row without a
// findings payload, so the unnamed late fix must follow the retry chain to the
// original review row before refusing. A one-hop lookup stops at the first
// carried row and degrades to the generic refusal the issue calls out.
func TestAxiRespond_UnnamedLateFixAfterTwoRetriesIsRefusedAsTooLate(t *testing.T) {
	var responded atomic.Bool
	payload := `{"findings":[{"id":"journal-version-deduplication","severity":"error","file":"x.js","line":1,"description":"d","action":"ask-user"}]}`
	r0 := retryChainRun("run-r0", types.RunFailed, nil, payload)
	r1 := retryChainRun("run-r1", types.RunFailed, &ipc.RunRetryInfo{RunID: "run-r0"}, "")
	r2 := retryChainRun("run-r2", types.RunRunning, &ipc.RunRetryInfo{RunID: "run-r1"}, "")
	runs := map[string]*ipc.RunInfo{"run-r0": r0, "run-r1": r1, "run-r2": r2}
	newAxiTimeoutFixture(t, axiTimeoutOpts{
		respond: func(context.Context, json.RawMessage) (interface{}, error) {
			responded.Store(true)
			return &ipc.RespondResult{OK: true}, nil
		},
		getRunByID: func(id string) (*ipc.RunInfo, error) {
			run, ok := runs[id]
			if !ok {
				return nil, errors.New("run not found: " + id)
			}
			return run, nil
		},
	})
	chdir(t, t.TempDir())

	out, err := executeCmd("axi", "respond", "--run", "run-r2", "--action", "fix", "--findings", "journal-version-deduplication", "--wait", "3s")
	var ee *exitError
	if !errors.As(err, &ee) || ee.code != 2 {
		t.Fatalf("error = %v, want exit 2\n%s", err, out)
	}
	if !strings.Contains(out, "too late") {
		t.Fatalf("output missing the distinct too-late refusal:\n%s", out)
	}
	if strings.Contains(out, "not parked at a gate") {
		t.Fatalf("output still carries the generic not-parked refusal:\n%s", out)
	}
	if responded.Load() {
		t.Fatal("a response targeting the closed review must not reach the daemon")
	}
}

// A retry chain that cycles terminates at the hop bound and keeps the generic
// refusal instead of hanging or refusing as too late.
func TestAxiRespond_UnnamedLateFixOnACycledRetryChainKeepsTheGenericRefusal(t *testing.T) {
	var responded atomic.Bool
	r1 := retryChainRun("run-r1", types.RunFailed, nil, "")
	r2 := retryChainRun("run-r2", types.RunRunning, &ipc.RunRetryInfo{RunID: "run-r1"}, "")
	r1.RetryOf = &ipc.RunRetryInfo{RunID: "run-r2"}
	runs := map[string]*ipc.RunInfo{"run-r1": r1, "run-r2": r2}
	newAxiTimeoutFixture(t, axiTimeoutOpts{
		respond: func(context.Context, json.RawMessage) (interface{}, error) {
			responded.Store(true)
			return &ipc.RespondResult{OK: true}, nil
		},
		getRunByID: func(id string) (*ipc.RunInfo, error) {
			run, ok := runs[id]
			if !ok {
				return nil, errors.New("run not found: " + id)
			}
			return run, nil
		},
	})
	chdir(t, t.TempDir())

	out, err := executeCmd("axi", "respond", "--run", "run-r2", "--action", "fix", "--findings", "journal-version-deduplication", "--wait", "3s")
	var ee *exitError
	if !errors.As(err, &ee) || ee.code != 1 {
		t.Fatalf("error = %v, want the generic exit 1 refusal\n%s", err, out)
	}
	if strings.Contains(out, "too late") {
		t.Fatalf("a cycled chain must not refuse as too late:\n%s", out)
	}
	if responded.Load() {
		t.Fatal("a response must not reach the daemon when the run is not parked")
	}
}
