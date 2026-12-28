package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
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
	if m.applySnapshot(&ipc.RunInfo{
		ID: m.runID, Status: types.RunRunning, StateRev: 4, Steps: []ipc.StepResultInfo{initial},
	}) {
		t.Fatal("snapshot sampled before the heartbeat must be rejected")
	}
	if out := m.View(); strings.Contains(out, "stalled") || !strings.Contains(out, spinnerFrames[0]) {
		t.Fatalf("an older snapshot must not undo fresh progress:\n%s", out)
	}
}

func TestModelGapReconcilesStepActivity(t *testing.T) {
	now := time.Now().Unix()
	old, fresh := now-660, now-30
	step := ipc.StepResultInfo{
		ID: "step-1", RunID: "run-1", StepName: types.StepReview, Status: types.StepStatusRunning, LastActivityAt: &old,
	}
	m := NewModel("", nil, &ipc.RunInfo{ID: "run-1", Status: types.RunRunning, Steps: []ipc.StepResultInfo{step}})
	if out := m.View(); !strings.Contains(out, "Review stalled") {
		t.Fatalf("expected a stalled step before the heartbeat, got:\n%s", out)
	}
	step.LastActivityAt = &fresh
	m.reconcile = func(context.Context) (*ipc.RunInfo, error) {
		return &ipc.RunInfo{ID: "run-1", Status: types.RunRunning, StateRev: 5, Steps: []ipc.StepResultInfo{step}}, nil
	}
	updated, cmd := m.Update(eventMsg{
		event: ipc.Event{Type: ipc.EventStreamGap, RunID: "run-1", StateRev: 5}, subscriptionID: m.subscriptionID,
	})
	m = updated.(Model)
	updated, _ = m.Update(reconciledFrom(t, cmd))
	m = updated.(Model)
	if out := m.View(); strings.Contains(out, "stalled") || !strings.Contains(out, spinnerFrames[0]) {
		t.Fatalf("reconciliation must pick up the coalesced heartbeat:\n%s", out)
	}
}

func TestRenderPipelineView_StalledFixFitsNarrowBox(t *testing.T) {
	run := &ipc.RunInfo{ID: "run-1", Branch: "feature", Status: types.RunRunning}
	elapsed := int64((45 * time.Minute) / time.Millisecond)
	steps := []ipc.StepResultInfo{{
		RunID: run.ID, StepName: types.StepReview, Status: types.StepStatusFixing, DurationMS: &elapsed,
		ReportedFindings: 8, FixedFindings: 4,
	}}
	stalls := map[types.StepName]time.Duration{types.StepReview: 2*24*time.Hour + 3*time.Hour}
	for _, tc := range []struct {
		width, fixed, reported int
		label                  string
	}{
		{32, 4, 8, "4/8 fixed"},
		{32, 10, 12, "10/12"},
		{80, 10, 12, "10/12 fixed"},
	} {
		width := tc.width
		steps[0].FixedFindings, steps[0].ReportedFindings = tc.fixed, tc.reported
		out := stripANSI(renderPipelineView(run, steps, width, 0, 40, stalls))
		if !strings.Contains(out, "Review") || !strings.Contains(out, "stalled") || !strings.Contains(out, tc.label) || (tc.label == "10/12" && strings.Contains(out, "10/12 fixed")) {
			t.Fatalf("width %d must retain the step, stall marker, and fixed count:\n%s", width, out)
		}
		if width == 80 && !strings.Contains(out, "stalled 2d3h") {
			t.Fatalf("wide row must retain the compact stall age:\n%s", out)
		}
		for _, line := range strings.Split(out, "\n") {
			if got := lipgloss.Width(line); got != width {
				t.Fatalf("box width %d, row width %d: %q", width, got, line)
			}
		}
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

func TestModelCIMonitorIsNotStalled(t *testing.T) {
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
	m.quietWarning = 90 * time.Second
	ready := false
	m.applyEvent(ipc.Event{Type: ipc.EventCIReadinessChanged, CIReady: &ready})
	if out := m.View(); strings.Contains(out, "stalled") || strings.Contains(out, "✓ Checks passed") || !strings.Contains(out, "Monitoring CI checks") {
		t.Fatalf("pending CI should keep its monitoring presentation:\n%s", out)
	}
}
