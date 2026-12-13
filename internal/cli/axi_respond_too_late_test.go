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
