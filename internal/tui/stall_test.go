package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

func TestRenderPipelineViewMarksQuietActiveStepStalled(t *testing.T) {
	last := time.Now().Add(-11 * time.Minute).Unix()
	run := &ipc.RunInfo{ID: "run-stalled", Branch: "feature/review", Status: types.RunRunning}
	steps := []ipc.StepResultInfo{{
		RunID:          run.ID,
		StepName:       types.StepReview,
		Status:         types.StepStatusRunning,
		LastActivityAt: &last,
	}}

	out := renderPipelineView(run, steps, 80, 0, 40)
	if !strings.Contains(out, "stalled") {
		t.Fatalf("a quiet active step must read as stalled:\n%s", out)
	}
	if strings.Contains(out, spinnerFrames[0]) {
		t.Fatalf("a stalled step must not keep its live spinner:\n%s", out)
	}
}

func TestRenderPipelineViewKeepsFreshActiveStepWorking(t *testing.T) {
	last := time.Now().Add(-30 * time.Second).Unix()
	run := &ipc.RunInfo{ID: "run-working", Branch: "feature/working", Status: types.RunRunning}
	steps := []ipc.StepResultInfo{{
		RunID:          run.ID,
		StepName:       types.StepReview,
		Status:         types.StepStatusRunning,
		LastActivityAt: &last,
	}}

	out := renderPipelineView(run, steps, 80, 0, 40)
	if strings.Contains(out, "stalled") {
		t.Fatalf("a recently active step must not be labeled stalled:\n%s", out)
	}
	if !strings.Contains(out, spinnerFrames[0]) {
		t.Fatalf("a recently active step should keep its live spinner:\n%s", out)
	}
}

func TestModelStepActivityRefreshesStallClock(t *testing.T) {
	old := time.Now().Add(-11 * time.Minute).Unix()
	run := &ipc.RunInfo{
		ID:     "run-activity",
		Branch: "feature/review",
		Status: types.RunRunning,
		Steps: []ipc.StepResultInfo{{
			RunID:          "run-activity",
			StepName:       types.StepReview,
			Status:         types.StepStatusRunning,
			LastActivityAt: &old,
		}},
	}
	m := NewModel("", nil, run)
	if !m.stepStalled(m.steps[0]) {
		t.Fatal("setup: quiet step should be stalled")
	}

	at := time.Now().Unix()
	activity := "codex producing output"
	step := types.StepReview
	m.applyEvent(ipc.Event{
		Type:           ipc.EventStepActivity,
		RunID:          run.ID,
		StepName:       &step,
		LastActivityAt: &at,
		LastActivity:   &activity,
	})
	if m.steps[0].LastActivityAt == nil || *m.steps[0].LastActivityAt != at {
		t.Fatalf("LastActivityAt = %v, want %d", m.steps[0].LastActivityAt, at)
	}
	if m.stepStalled(m.steps[0]) {
		t.Fatal("fresh activity must clear the stalled presentation")
	}
	if m.steps[0].LastActivity == nil || *m.steps[0].LastActivity != activity {
		t.Fatalf("LastActivity = %v, want %q", m.steps[0].LastActivity, activity)
	}
}

func TestModelLogChunkRefreshesStallClock(t *testing.T) {
	old := time.Now().Add(-11 * time.Minute).Unix()
	run := &ipc.RunInfo{
		ID:     "run-log-activity",
		Branch: "feature/review",
		Status: types.RunRunning,
		Steps: []ipc.StepResultInfo{{
			RunID:          "run-log-activity",
			StepName:       types.StepReview,
			Status:         types.StepStatusRunning,
			LastActivityAt: &old,
		}},
	}
	m := NewModel("", nil, run)
	step := types.StepReview
	content := "review still working\n"
	m.applyEvent(ipc.Event{Type: ipc.EventLogChunk, RunID: run.ID, StepName: &step, Content: &content})
	if m.stepStalled(m.steps[0]) {
		t.Fatal("a received log chunk must refresh the local stall clock")
	}
}

func TestTerminalTitleMarksStalledStep(t *testing.T) {
	old := time.Now().Add(-11 * time.Minute).Unix()
	run := &ipc.RunInfo{
		ID:     "run-title",
		Branch: "feature/review",
		Status: types.RunRunning,
		Steps: []ipc.StepResultInfo{{
			RunID:          "run-title",
			StepName:       types.StepReview,
			Status:         types.StepStatusRunning,
			LastActivityAt: &old,
		}},
	}
	m := NewModel("", nil, run)
	if got := m.terminalTitle(); !strings.Contains(got, "Review stalled") {
		t.Fatalf("terminalTitle() = %q, want stalled review", got)
	}
}
