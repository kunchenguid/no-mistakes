package tui

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// TestModel_ApplyEvent_RunCompletedCarriesCIOverride is the consumer half of
// the "TUI hides persisted CI overrides" P1: renderOutcomeBanner reads the
// override reason correctly (see TestOutcomeBanner_CIOverrideShowsReason), but
// before the fix the live run_completed event never populated m.run
// .CIOverrideReason, so the banner showed a plain "✓ Pipeline passed" for an
// overridden run on the event path. Drive the real event (do NOT set the field
// on the fixture) and assert it survives to the banner.
func TestModel_ApplyEvent_RunCompletedCarriesCIOverride(t *testing.T) {
	run := testRun()
	m := NewModel("/tmp/sock", nil, run)
	reason := "live checks for https://github.com/test/repo/pull/42 not all passed: deploy (pending)"

	m.applyEvent(ipc.Event{
		Type:             ipc.EventRunCompleted,
		RunID:            run.ID,
		Status:           ptr(string(types.RunCompleted)),
		CIOverrideReason: ptr(reason),
	})

	banner := stripANSI(renderOutcomeBanner(m.run, m.steps))
	if !strings.Contains(banner, "override") || !strings.Contains(banner, reason) {
		t.Errorf("banner did not carry the override from the run_completed event: %q", banner)
	}
}

func TestModel_ApplyEvent_RunCompletedCarriesTestException(t *testing.T) {
	for _, ciReason := range []string{"", "CI override remains visible"} {
		run := testRun()
		m := NewModel("/tmp/sock", nil, run)
		reason := "Test exception approved: synthetic operator explanation"
		m.applyEvent(ipc.Event{
			Type:               ipc.EventRunCompleted,
			RunID:              run.ID,
			Status:             ptr(string(types.RunCompleted)),
			TestOverrideReason: ptr(reason),
			CIOverrideReason:   ptr(ciReason),
		})
		banner := stripANSI(renderOutcomeBanner(m.run, m.steps))
		if !strings.Contains(banner, "passed with override") || !strings.Contains(banner, reason) || !strings.Contains(banner, ciReason) {
			t.Fatalf("completion banner lost exception evidence: %q", banner)
		}
	}
}

func TestOutcomeBanner_MultilineTestExceptionStaysOnOneLine(t *testing.T) {
	run := testRun()
	run.Status = types.RunCompleted
	run.TestOverrideReason = "configured test command failed with exit code 7\nTest exception approved: first line\nsecond line"
	durationMS := int64(62000)
	banner := stripANSI(renderOutcomeBanner(run, []ipc.StepResultInfo{{StepName: types.StepTest, Status: types.StepStatusCompleted, DurationMS: &durationMS}}))
	want := "⚠ Pipeline passed with override: configured test command failed with exit code 7; Test exception approved: first line; second line  62.0s"
	if banner != want {
		t.Fatalf("banner = %q, want %q", banner, want)
	}
}

func TestModel_ApplyEvent_StepCompletedCarriesCombinedWorkScope(t *testing.T) {
	run := testRun()
	run.Steps = append(run.Steps, ipc.StepResultInfo{StepName: types.StepDocument, Status: types.StepStatusPending})
	m := NewModel("/tmp/sock", nil, run)
	status := string(types.StepStatusCompleted)
	m.applyEvent(ipc.Event{
		Type:      ipc.EventStepCompleted,
		RunID:     run.ID,
		StepName:  ptr(types.StepDocument),
		Status:    &status,
		WorkScope: ipc.WorkScopeDocumentLintHousekeeping,
	})

	for _, step := range m.steps {
		if step.StepName == types.StepDocument {
			if step.WorkScope != ipc.WorkScopeDocumentLintHousekeeping {
				t.Fatalf("work scope = %q, want combined housekeeping", step.WorkScope)
			}
			return
		}
	}
	t.Fatal("document step not found")
}

func TestModel_ApplyEvent_LogChunk(t *testing.T) {
	run := testRun()
	m := NewModel("/tmp/sock", nil, run)

	m.applyEvent(ipc.Event{
		Type:    ipc.EventLogChunk,
		RunID:   run.ID,
		Content: ptr("line1\nline2\n"),
	})

	if len(m.logs) != 2 {
		t.Fatalf("expected 2 log lines, got %d", len(m.logs))
	}
	if m.logs[0] != "line1" || m.logs[1] != "line2" {
		t.Errorf("unexpected log lines: %v", m.logs)
	}
}

func TestModel_ApplyEvent_LogChunk_Truncation(t *testing.T) {
	run := testRun()
	m := NewModel("/tmp/sock", nil, run)

	// Add 110 log lines.
	for i := 0; i < 110; i++ {
		m.applyEvent(ipc.Event{
			Type:    ipc.EventLogChunk,
			RunID:   run.ID,
			Content: ptr("line\n"),
		})
	}

	if len(m.logs) != 100 {
		t.Errorf("expected 100 log lines (truncated), got %d", len(m.logs))
	}
}

func TestModel_HandleKey_Quit(t *testing.T) {
	run := testRun()
	m := NewModel("/tmp/sock", nil, run)

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	model := updated.(Model)
	if !model.quitting {
		t.Error("expected quitting=true after 'q'")
	}
	if cmd == nil {
		t.Error("expected quit command")
	}
}

func TestModel_HandleKey_QuitClearsTerminalTitle(t *testing.T) {
	run := testRun()
	run.Steps[0].Status = types.StepStatusRunning
	m := NewModel("/tmp/sock", nil, run)

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	if cmd == nil {
		t.Fatal("expected quit command")
	}

	msg := cmd()
	if fmt.Sprintf("%T", msg) != "tea.sequenceMsg" {
		t.Fatalf("expected sequence message, got %T", msg)
	}

	cmds := reflect.ValueOf(msg)
	if cmds.Len() != 2 {
		t.Fatalf("expected 2 quit commands, got %d", cmds.Len())
	}

	titleCmd, ok := cmds.Index(0).Interface().(tea.Cmd)
	if !ok {
		t.Fatalf("expected first sequence entry to be tea.Cmd, got %T", cmds.Index(0).Interface())
	}

	titleMsg := titleCmd()
	if fmt.Sprintf("%T", titleMsg) != "tea.setWindowTitleMsg" {
		t.Fatalf("expected title reset message, got %T", titleMsg)
	}
	if fmt.Sprint(titleMsg) != "" {
		t.Fatalf("expected blank title reset, got %q", fmt.Sprint(titleMsg))
	}
}

func TestModel_HandleKey_ApprovalActions_NoAwaitingStep(t *testing.T) {
	run := testRun()
	m := NewModel("/tmp/sock", nil, run)

	// No step awaiting → approval keys should return nil cmd.
	for _, key := range []string{"a", "f", "s", "x"} {
		_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
		if cmd != nil {
			t.Errorf("key %q should return nil cmd when no step awaiting", key)
		}
	}
}

func TestModel_Update_SpinnerTickAdvancesRunningStepIcon(t *testing.T) {
	run := testRun()
	run.Steps[0].Status = types.StepStatusRunning
	m := NewModel("/tmp/sock", nil, run)
	m.width = 80

	before := m.View()
	updated, cmd := m.Update(spinnerTickMsg{})
	after := updated.(Model).View()

	if before == after {
		t.Fatal("expected spinner tick to change the rendered view")
	}
	if cmd == nil {
		t.Fatal("expected spinner tick to schedule another tick")
	}
}

func TestModel_Update_SpinnerTickStopsWhenIdle(t *testing.T) {
	run := testRun()
	m := NewModel("/tmp/sock", nil, run)
	m.width = 80

	before := m.View()
	updated, cmd := m.Update(spinnerTickMsg{})
	after := updated.(Model).View()

	if before != after {
		t.Fatal("expected idle spinner tick to leave the view unchanged")
	}
	if cmd != nil {
		t.Fatal("expected idle spinner tick to stop rescheduling")
	}
}

func TestModel_Update_StepStartedBeginsSpinnerLoop(t *testing.T) {
	run := testRun()
	m := NewModel("/tmp/sock", nil, run)

	updated, cmd := m.Update(eventMsg{event: ipc.Event{
		Type:     ipc.EventStepStarted,
		RunID:    run.ID,
		StepName: ptr(types.StepReview),
	}, subscriptionID: m.subscriptionID})
	model := updated.(Model)

	if model.steps[0].Status != types.StepStatusRunning {
		t.Fatalf("expected review step running, got %s", model.steps[0].Status)
	}
	if cmd == nil {
		t.Fatal("expected step start to schedule spinner ticks")
	}
}

func TestModel_View_NoActiveRun(t *testing.T) {
	m := Model{}
	view := m.View()
	if !strings.Contains(view, "No active run") {
		t.Error("expected 'No active run' in view")
	}
}

func TestModel_View_DetachMessage(t *testing.T) {
	run := testRun()
	m := NewModel("/tmp/sock", nil, run)
	view := stripANSI(m.View())
	if !strings.Contains(view, "q detach") {
		t.Error("expected minimal 'q detach' hint when pipeline is running")
	}
	if !strings.Contains(view, "x abort") {
		t.Error("expected top-level 'x abort' hint when pipeline is running")
	}
	// Should NOT use verbose phrasing.
	if strings.Contains(view, "Press q") {
		t.Error("expected minimal footer, not verbose 'Press q...' phrasing")
	}
}

func TestModel_View_DoneMessage(t *testing.T) {
	run := testRun()
	m := NewModel("/tmp/sock", nil, run)
	m.done = true
	view := stripANSI(m.View())
	if !strings.Contains(view, "q quit") {
		t.Error("expected minimal 'q quit' hint when done")
	}
	// Should NOT use verbose phrasing.
	if strings.Contains(view, "Press q") {
		t.Error("expected minimal footer, not verbose 'Press q...' phrasing")
	}
}

func TestModel_View_LogTail(t *testing.T) {
	run := testRun()
	m := NewModel("/tmp/sock", nil, run)
	m.logs = []string{"log line 1", "log line 2", "log line 3"}
	view := m.View()
	if !strings.Contains(view, "log line 1") {
		t.Error("expected log lines in view")
	}
}

func TestModel_View_LogTailTruncated(t *testing.T) {
	run := testRun()
	m := NewModel("/tmp/sock", nil, run)
	for i := 0; i < 10; i++ {
		m.logs = append(m.logs, "log line")
	}
	view := m.View()
	// View should only show last 5 lines, so count occurrences.
	count := strings.Count(view, "log line")
	if count != 5 {
		t.Errorf("expected 5 log lines in view, got %d", count)
	}
}

func TestModel_View_Error(t *testing.T) {
	run := testRun()
	m := NewModel("/tmp/sock", nil, run)
	m.err = &ipc.RPCError{Code: -1, Message: "test error"}
	view := m.View()
	if !strings.Contains(view, "test error") {
		t.Error("expected error in view")
	}
}

func TestModel_ConnectedMsg(t *testing.T) {
	run := testRun()
	m := NewModel("/tmp/sock", nil, run)

	ch := make(chan ipc.Event, 1)
	cancel := func() {}

	updated, _ := m.Update(connectedMsg{events: ch, cancelSub: cancel, subscriptionID: m.subscriptionID})
	model := updated.(Model)
	if model.events == nil {
		t.Error("expected events channel to be set")
	}
}

func TestModel_WindowSize(t *testing.T) {
	run := testRun()
	m := NewModel("/tmp/sock", nil, run)

	updated, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	model := updated.(Model)
	if model.width != 120 || model.height != 40 {
		t.Errorf("expected 120x40, got %dx%d", model.width, model.height)
	}
}

// --- Review/Findings tests ---

func TestOutcomeBanner_ParkedPRMergeReportsSkippedValidation(t *testing.T) {
	for _, live := range []bool{false, true} {
		t.Run(fmt.Sprintf("live=%v", live), func(t *testing.T) {
			run := testRun()
			run.Status = types.RunCompleted
			run.Steps = []ipc.StepResultInfo{{StepName: types.StepReview, Status: types.StepStatusSkipped, SkipReason: types.StepSkipReasonPRMergedWhileParked}}
			m := NewModel("", nil, run)
			if live {
				run.Status = types.RunRunning
				m.steps[0].Status = types.StepStatusAwaitingApproval
				m.steps[0].SkipReason = ""
				m.applyEvent(ipc.Event{Type: ipc.EventStepCompleted, RunID: run.ID, StepName: ptr(types.StepReview), Status: ptr(string(types.StepStatusSkipped)), SkipReason: ptr(types.StepSkipReasonPRMergedWhileParked)})
				m.applyEvent(ipc.Event{Type: ipc.EventRunCompleted, RunID: run.ID, Status: ptr(string(types.RunCompleted))})
			}
			banner := stripANSI(renderOutcomeBanner(m.run, m.steps))
			if !strings.Contains(banner, "PR merged") || !strings.Contains(banner, "validation steps skipped") || strings.Contains(banner, "Pipeline passed") {
				t.Fatalf("misleading merge outcome: %q", banner)
			}
		})
	}
}
