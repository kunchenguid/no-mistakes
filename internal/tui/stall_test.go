package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

func TestModelStepActivityReconcilesStallPresentation(t *testing.T) {
	now := time.Now().Unix()
	old, fresh := now-660, now-30
	step := types.StepReview
	initial := ipc.StepResultInfo{
		ID: "step-1", RunID: "run-1", StepName: step, Status: types.StepStatusRunning,
		RoundStartedAt: &old, LastActivityAt: &old,
	}
	m := NewModel("", nil, &ipc.RunInfo{
		ID: "run-1", Status: types.RunRunning, StateRev: 4, Steps: []ipc.StepResultInfo{initial},
	})
	for _, width := range []int{80, 160} {
		m.width = width
		m.showHelp = width == 160
		out := m.View()
		if !strings.Contains(out, "Review stalled") || !strings.Contains(out, "- stalled ") || strings.Contains(out, spinnerFrames[0]) {
			t.Fatalf("quiet Review must replace both title and row spinners:\n%s", out)
		}
	}

	m.applyEvent(ipc.Event{
		Type: ipc.EventStepActivity, RunID: m.runID, StepName: &step, LastActivityAt: &fresh, StateRev: 5,
	})
	if !m.applySnapshot(&ipc.RunInfo{
		ID: m.runID, Status: types.RunRunning, StateRev: 5, Steps: []ipc.StepResultInfo{initial},
	}) {
		t.Fatal("equal-revision snapshot should reconcile")
	}
	m.applyEvent(ipc.Event{Type: ipc.EventStepActivity, RunID: m.runID, StepName: &step, LastActivityAt: &old, StateRev: 4})
	if out := m.View(); strings.Contains(out, "stalled") || !strings.Contains(out, spinnerFrames[0]) {
		t.Fatalf("an older snapshot or heartbeat must not undo fresh progress:\n%s", out)
	}

	otherRound := old + 1
	initial.RoundStartedAt = &otherRound
	m.applySnapshot(&ipc.RunInfo{
		ID: m.runID, Status: types.RunRunning, StateRev: 5, Steps: []ipc.StepResultInfo{initial},
	})
	if out := m.View(); !strings.Contains(out, "Review stalled") || !strings.Contains(out, "- stalled ") {
		t.Fatalf("another execution must not inherit the previous execution's activity:\n%s", out)
	}
}

func TestModelBufferedStepEventsDoNotRefreshStallClock(t *testing.T) {
	old := time.Now().Add(-11 * time.Minute).Unix()
	step := types.StepReview
	m := NewModel("", nil, &ipc.RunInfo{
		ID: "run-1", Status: types.RunRunning, Steps: []ipc.StepResultInfo{{
			ID: "step-1", StepName: step, Status: types.StepStatusPending,
		}},
	})
	fixing := string(types.StepStatusFixing)
	content := "buffered output\n"
	for _, event := range []ipc.Event{
		{Type: ipc.EventStepStarted, StepName: &step, LastActivityAt: &old},
		{Type: ipc.EventLogChunk, StepName: &step, Content: &content},
		{Type: ipc.EventStepCompleted, StepName: &step, Status: &fixing, LastActivityAt: &old},
	} {
		m.applyEvent(event)
		if out := m.View(); !strings.Contains(out, "Review stalled") || !strings.Contains(out, "- stalled ") {
			t.Fatalf("buffered %s must not fake fresh activity:\n%s", event.Type, out)
		}
	}
	if len(m.logs) != 1 || m.logs[0] != "buffered output" {
		t.Fatalf("buffered log must still be shown, got %v", m.logs)
	}
}

func TestModelReadyCIIsNotStalled(t *testing.T) {
	old := time.Now().Add(-11 * time.Minute).Unix()
	step := types.StepCI
	m := NewModel("", nil, &ipc.RunInfo{
		ID: "run-1", Status: types.RunRunning, CIReady: true, Steps: []ipc.StepResultInfo{{
			ID: "step-1", StepName: step, Status: types.StepStatusRunning, LastActivityAt: &old,
		}},
	})
	if out := m.View(); strings.Contains(out, "stalled") || !strings.Contains(out, setTerminalTitle("✓ Checks passed")) {
		t.Fatalf("ready CI must keep its readiness presentation:\n%s", out)
	}
	ready := false
	m.applyEvent(ipc.Event{Type: ipc.EventCIReadinessChanged, CIReady: &ready})
	if out := m.View(); !strings.Contains(out, "CI stalled") || !strings.Contains(out, "- stalled ") {
		t.Fatalf("non-ready CI should use normal stall presentation:\n%s", out)
	}
}
