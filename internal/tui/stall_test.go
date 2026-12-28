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
		ID: "run-1", Status: types.RunRunning, SupportsStepActivity: true, StateRev: 4, Steps: []ipc.StepResultInfo{initial},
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
		ID: m.runID, Status: types.RunRunning, SupportsStepActivity: true, StateRev: 4, Steps: []ipc.StepResultInfo{initial},
	}) {
		t.Fatal("progress from a revision-stamping daemon must not invalidate a snapshot")
	}
	if out := m.View(); strings.Contains(out, "stalled") || !strings.Contains(out, spinnerFrames[0]) {
		t.Fatalf("an older snapshot must not undo fresh progress:\n%s", out)
	}
	m.applyEvent(ipc.Event{
		Type: ipc.EventStepStarted, RunID: m.runID, StepName: &step, StateRev: 5,
		StepResultID: initial.ID, RoundStartedAt: &old, RoundCount: &initial.RoundCount, LastActivityAt: &old,
	})
	if out := m.View(); strings.Contains(out, "stalled") || !strings.Contains(out, spinnerFrames[0]) {
		t.Fatalf("a buffered start for the same execution must not undo fresh progress:\n%s", out)
	}
}

func TestModelProgressDuringGapRead(t *testing.T) {
	for _, tc := range []struct {
		name           string
		initialStatus  types.StepStatus
		progressRev    int64
		wantFreshClock bool
	}{
		{"same execution", types.StepStatusFixing, 0, true},
		{"missing fix transition", types.StepStatusFixReview, 41, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().Unix()
			old, fresh := now-660, now-30
			step := types.StepReview
			initial := ipc.StepResultInfo{
				ID: "step-1", RunID: "run-1", StepName: step, Status: types.StepStatusRunning,
			}
			m := NewModel("", nil, &ipc.RunInfo{
				ID: "run-1", Status: types.RunRunning, StateRev: 38, SupportsStepActivity: true, Steps: []ipc.StepResultInfo{initial},
			})
			m.fetchStepDiff = func(types.StepName) (string, error) { return "", nil }
			snapshotStep := initial
			snapshotStep.Status = types.StepStatusFixing
			snapshotStep.RoundCount = 2
			snapshotStep.RoundStartedAt, snapshotStep.LastActivityAt = &old, &old
			status := string(tc.initialStatus)
			m.applyEvent(ipc.Event{
				Type: ipc.EventStepCompleted, RunID: m.runID, StateRev: 39, StepName: &step, Status: &status,
				StepResultID: initial.ID, RoundStartedAt: &old, RoundCount: &snapshotStep.RoundCount, LastActivityAt: &old,
			})
			reads := 0
			m.reconcile = func(context.Context) (*ipc.RunInfo, error) {
				reads++
				return &ipc.RunInfo{
					ID: "run-1", Status: types.RunRunning, StateRev: 40, SupportsStepActivity: true,
					Steps: []ipc.StepResultInfo{snapshotStep},
				}, nil
			}
			updated, cmd := m.Update(eventMsg{
				event: ipc.Event{Type: ipc.EventStreamGap, RunID: m.runID, StateRev: 40}, subscriptionID: m.subscriptionID,
			})
			m = updated.(Model)
			result := reconciledFrom(t, cmd)
			updated, _ = m.Update(eventMsg{
				event:          ipc.Event{Type: ipc.EventStepActivity, RunID: m.runID, StepName: &step, LastActivityAt: &fresh, StateRev: tc.progressRev},
				subscriptionID: m.subscriptionID,
			})
			m = updated.(Model)
			updated, _ = m.Update(result)
			m = updated.(Model)
			if m.stateRev != 40 || m.reconcilePending || m.reconcileAgain || reads != 1 {
				t.Fatalf("heartbeat interrupted gap recovery: rev=%d, pending=%t, again=%t, reads=%d", m.stateRev, m.reconcilePending, m.reconcileAgain, reads)
			}
			wantClock := old
			if tc.wantFreshClock {
				wantClock = fresh
			}
			current := findStepResult(t, m, step)
			if current.Status != types.StepStatusFixing || current.LastActivityAt == nil || *current.LastActivityAt != wantClock {
				t.Fatalf("expected the recovered fix with activity at %d, got %#v", wantClock, current)
			}
		})
	}
}

func TestModelSnapshotResetsProgressAcrossExecutions(t *testing.T) {
	started, previous, next := int64(100), int64(150), int64(120)
	step := ipc.StepResultInfo{
		ID: "step-1", StepName: types.StepReview, Status: types.StepStatusFixing,
		RoundCount: 1, RoundStartedAt: &started, LastActivityAt: &previous,
	}
	for _, boundary := range []string{"same-second round", "different round start", "different step result", "different run"} {
		t.Run(boundary, func(t *testing.T) {
			m := NewModel("", nil, &ipc.RunInfo{
				ID: "run-1", Status: types.RunRunning, StateRev: 1, SupportsStepActivity: true, Steps: []ipc.StepResultInfo{step},
			})
			nextRun, nextStep := "run-1", step
			nextStep.LastActivityAt = &next
			switch boundary {
			case "same-second round":
				nextStep.RoundCount++
			case "different round start":
				nextStep.RoundStartedAt = &next
			case "different step result":
				nextStep.ID = "step-2"
			case "different run":
				nextRun = "run-2"
			}
			if !m.applySnapshot(&ipc.RunInfo{
				ID: nextRun, Status: types.RunRunning, StateRev: 2, SupportsStepActivity: true, Steps: []ipc.StepResultInfo{nextStep},
			}) {
				t.Fatal("expected the new execution to be accepted")
			}
			if got := findStepResult(t, m, step.StepName).LastActivityAt; got == nil || *got != next {
				t.Fatalf("new execution inherited the previous clock: got %v, want %d", got, next)
			}
		})
	}
}

func findStepResult(t *testing.T, m Model, step types.StepName) ipc.StepResultInfo {
	t.Helper()
	for _, result := range m.steps {
		if result.StepName == step {
			return result
		}
	}
	t.Fatalf("missing step %s", step)
	return ipc.StepResultInfo{}
}

func TestModelStallRequiresLiveActivitySupport(t *testing.T) {
	old := time.Now().Add(-11 * time.Minute).Unix()
	legacy := ipc.RunInfo{
		ID: "run-1", Status: types.RunRunning, Steps: []ipc.StepResultInfo{{
			StepName: types.StepReview, Status: types.StepStatusRunning, LastActivityAt: &old,
		}},
	}
	m := NewModel("", nil, &legacy)
	checkSpinner := func() {
		t.Helper()
		out := m.View()
		body, hasTitle := strings.CutPrefix(out, setTerminalTitle(spinnerFrames[0]+" Review"))
		if !hasTitle || strings.Contains(body, "stalled") || !strings.Contains(stripANSI(body), spinnerFrames[0]+" Review") {
			t.Fatalf("legacy daemon must keep the active title and row spinners:\n%s", out)
		}
	}
	checkSpinner()

	capable := legacy
	capable.SupportsStepActivity = true
	capable.StateRev = 1
	if !m.applySnapshot(&capable) {
		t.Fatal("expected the capable snapshot to be accepted")
	}
	if out := m.View(); !strings.Contains(out, "Review stalled") || !strings.Contains(out, "- stalled ") {
		t.Fatalf("capable daemon must allow a quiet step to show as stalled:\n%s", out)
	}

	legacy.StateRev = 2
	if !m.applySnapshot(&legacy) {
		t.Fatal("expected the legacy snapshot to be accepted")
	}
	checkSpinner()
}

func TestModelGapReconcilesStepActivity(t *testing.T) {
	now := time.Now().Unix()
	old, fresh := now-660, now-30
	step := ipc.StepResultInfo{
		ID: "step-1", RunID: "run-1", StepName: types.StepReview, Status: types.StepStatusRunning, LastActivityAt: &old,
	}
	m := NewModel("", nil, &ipc.RunInfo{ID: "run-1", Status: types.RunRunning, SupportsStepActivity: true, Steps: []ipc.StepResultInfo{step}})
	if out := m.View(); !strings.Contains(out, "Review stalled") {
		t.Fatalf("expected a stalled step before the heartbeat, got:\n%s", out)
	}
	step.LastActivityAt = &fresh
	m.reconcile = func(context.Context) (*ipc.RunInfo, error) {
		return &ipc.RunInfo{ID: "run-1", Status: types.RunRunning, SupportsStepActivity: true, StateRev: 5, Steps: []ipc.StepResultInfo{step}}, nil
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
	for _, tc := range []struct {
		width, fixed, reported int
		step                   types.StepName
		prefix, count          string
	}{
		{32, 4, 8, types.StepReview, "Review", "4/8 fixed"},
		{32, 10, 12, types.StepReview, "Review", "10/12"},
		{32, 10, 12, "gate.review.policy-check", "gate.rev", "10/12"},
		{80, 10, 12, types.StepReview, "Review", "10/12 fixed"},
	} {
		width := tc.width
		steps[0].StepName = tc.step
		steps[0].FixedFindings, steps[0].ReportedFindings = tc.fixed, tc.reported
		stalls := map[types.StepName]time.Duration{tc.step: 2*24*time.Hour + 3*time.Hour}
		out := stripANSI(renderPipelineView(run, steps, width, 0, 40, stalls))
		var row string
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(line, tc.prefix) {
				row = line
				break
			}
		}
		if !strings.Contains(row, "stalled") || !strings.Contains(row, tc.count) || (tc.count == "10/12" && strings.Contains(row, "10/12 fixed")) {
			t.Fatalf("width %d must retain the step, stall marker, and fixed count on one row:\n%s", width, out)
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
		ID: "run-1", Status: types.RunRunning, SupportsStepActivity: true, Steps: []ipc.StepResultInfo{{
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
		ID: "run-1", Status: types.RunRunning, SupportsStepActivity: true, CIReady: true, Steps: []ipc.StepResultInfo{{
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
