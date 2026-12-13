package daemon

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// A response aimed at the Review step after that gate closed comes back as the
// distinct too-late error - the shape the IPC handler reports as a structured
// result rather than a transport failure - and never releases a later gate.
func TestHandleRespondWithOverrides_ReviewAfterCloseIsTooLate(t *testing.T) {
	m, _, runID, exec := liveParkedGateFixture(t)

	if err := m.HandleRespond(runID, types.StepReview, types.ActionApprove, nil); err != nil {
		t.Fatalf("approve the parked review gate: %v", err)
	}
	// The approve response is consumed asynchronously; the too-late refusal is
	// only defined once the review step result actually closed.
	deadline := time.Now().Add(5 * time.Second)
	for {
		steps, err := m.db.GetStepsByRun(runID)
		if err != nil {
			t.Fatal(err)
		}
		closed := false
		for _, s := range steps {
			if s.StepName == types.StepReview && s.Status == types.StepStatusCompleted {
				closed = true
			}
		}
		if closed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the approved review gate never closed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The executor stays registered while the test observes the refused late
	// response.
	_, err := m.HandleRespondWithOverrides(runID, types.StepReview, types.ActionFix, []string{"review-1"}, nil, nil, nil, "")
	var tooLate *pipeline.ReviewTooLateError
	if !errors.As(err, &tooLate) {
		t.Fatalf("late review fix = %v, want the distinct too-late error", err)
	}
	if !strings.Contains(tooLate.Message, "too late") || !strings.Contains(tooLate.Message, string(types.StepStatusCompleted)) {
		t.Fatalf("too-late message = %q, want the closed status named", tooLate.Message)
	}
	if strings.Contains(tooLate.Message, "step mismatch") || strings.Contains(tooLate.Message, "no step awaiting approval") {
		t.Fatalf("too-late message = %q, want more than the generic wording", tooLate.Message)
	}
	// The response consumed nothing: the run stays completed.
	runDeadline := time.Now().Add(5 * time.Second)
	for {
		run, runErr := m.db.GetRun(runID)
		if runErr != nil {
			t.Fatal(runErr)
		}
		if run.Status == types.RunCompleted {
			break
		}
		if time.Now().After(runDeadline) {
			t.Fatalf("run = %s, want completed", run.Status)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if exec.AwaitingApproval() {
		t.Fatal("the too-late response parked a gate")
	}
}
