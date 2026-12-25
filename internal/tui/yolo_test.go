package tui

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/types"
	"github.com/muesli/termenv"
)

func TestModel_Yolo_RefusalGatesSendNoAutomaticResponse(t *testing.T) {
	unvalidatedWork, err := types.MarshalFindingsJSON(types.Findings{Items: []types.Finding{
		{ID: types.FindingIDTestAgentTimeout, Severity: "warning", Action: types.ActionAskUser, Description: "budget cut"},
		{ID: types.FindingIDTestAgentUnvalidatedWork, Severity: "error", Action: types.ActionAskUser, Description: "uncommitted changes to fix_test.go"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, refusal := range []struct {
		step     types.StepName
		findings string
	}{
		{types.StepDocument, pipeline.ProtectedPathOutcome(&pipeline.ProtectedPathError{Path: "ledger.json", Rule: "ledger.json"}).Findings},
		{types.StepTest, unvalidatedWork},
		{types.StepReview, `{"findings":[{"id":"review-fix-rounds-exhausted","severity":"warning","action":"ask-user","description":"Review used 1/1 fix rounds"}]}`},
	} {
		for _, status := range []types.StepStatus{types.StepStatusAwaitingApproval, types.StepStatusFixReview} {
			t.Run(string(refusal.step)+"/"+string(status), func(t *testing.T) {
				sock, client, snapshot := captureRespond(t)
				run := testRun()
				run.Steps = []ipc.StepResultInfo{{StepName: refusal.step, Status: status, FindingsJSON: &refusal.findings}}
				m := NewModel(sock, client, run)
				m.yoloMode = true
				m.stepDiffLoaded[refusal.step] = true
				for range 2 {
					if cmd := m.maybeAutoApproveCmd(); cmd != nil {
						if msg := cmd(); msg != nil {
							t.Fatalf("automatic response failed: %v", msg)
						}
					}
				}
				if calls := snapshot(); len(calls) != 0 {
					t.Fatalf("refusal gate sent automatic responses: %+v", calls)
				}
				if m.yoloFixed[refusal.step] || m.yoloApproved[refusal.step] {
					t.Fatal("refusal consumed yolo bookkeeping without an operator decision")
				}
			})
		}
	}
}

// TestModel_Yolo_OpenReviewQuestionSendsNoAutomaticResponse is the TUI half of
// the carve-out `axi --yes` has. An open question is an ask-user finding on the
// ordinary channel, so without the guard stepHasUnattendedWork counts it,
// the selection picks it up, and the FIXER receives the question text as work -
// then the rereview re-emits the still-open question and yolo approves the
// fix_review gate as already-fixed. Both loop iterations matter: the first is
// the fix that must not be sent, the second the approve that must not follow.
//
// It runs both gate statuses because the bug reached the approve through the
// fix_review status specifically.
func TestModel_Yolo_OpenReviewQuestionSendsNoAutomaticResponse(t *testing.T) {
	for _, status := range []types.StepStatus{types.StepStatusAwaitingApproval, types.StepStatusFixReview} {
		t.Run(string(status), func(t *testing.T) {
			sock, client, snapshot := captureRespond(t)
			run := testRun()
			fj := `{"findings":[{"id":"question-q1","severity":"warning","description":"Review question awaiting an answer: keep the legacy route?","action":"ask-user","category":"review-question"}],"summary":"one open question"}`
			run.Steps = []ipc.StepResultInfo{{StepName: types.StepReview, Status: status, FindingsJSON: &fj}}
			m := NewModel(sock, client, run)
			m.yoloMode = true
			m.stepDiffLoaded[types.StepReview] = true
			for range 2 {
				if cmd := m.maybeAutoApproveCmd(); cmd != nil {
					if msg := cmd(); msg != nil {
						t.Fatalf("automatic response failed: %v", msg)
					}
				}
			}
			if calls := snapshot(); len(calls) != 0 {
				t.Fatalf("an open review question was auto-resolved: %+v", calls)
			}
			if m.yoloFixed[types.StepReview] || m.yoloApproved[types.StepReview] {
				t.Fatal("an open question consumed yolo bookkeeping without an answer")
			}
		})
	}
}

// TestModel_Yolo_UnreadableQuestionHistorySendsNoAutomaticResponse is the TUI
// half of the second carve-out. The unreadable-history marker carries no
// review-question category on purpose - an answer is what the daemon refuses
// there - so the question guard above does not cover it, and without its own
// predicate yolo selected it as ordinary work, handed the FIXER "decide this
// gate yourself", and then approved the fix_review gate as already-fixed.
func TestModel_Yolo_UnreadableQuestionHistorySendsNoAutomaticResponse(t *testing.T) {
	for _, status := range []types.StepStatus{types.StepStatusAwaitingApproval, types.StepStatusFixReview} {
		t.Run(string(status), func(t *testing.T) {
			sock, client, snapshot := captureRespond(t)
			run := testRun()
			fj := `{"findings":[{"id":"review-questions-unreadable","severity":"warning","description":"The reviewer's question history could not be read in full. Decide this gate yourself.","action":"ask-user"}],"summary":"unreadable question history"}`
			run.Steps = []ipc.StepResultInfo{{StepName: types.StepReview, Status: status, FindingsJSON: &fj}}
			m := NewModel(sock, client, run)
			m.yoloMode = true
			m.stepDiffLoaded[types.StepReview] = true
			for range 2 {
				if cmd := m.maybeAutoApproveCmd(); cmd != nil {
					if msg := cmd(); msg != nil {
						t.Fatalf("automatic response failed: %v", msg)
					}
				}
			}
			if calls := snapshot(); len(calls) != 0 {
				t.Fatalf("an unreadable question history was auto-resolved: %+v", calls)
			}
			if m.yoloFixed[types.StepReview] || m.yoloApproved[types.StepReview] {
				t.Fatal("an unreadable question history consumed yolo bookkeeping without a human decision")
			}
		})
	}
}

// A review gate carrying ORDINARY findings is still yolo's to fix, so the guard
// must key on the question category and nothing broader.
func TestModel_Yolo_OrdinaryReviewFindingsAreStillFixed(t *testing.T) {
	sock, client, snapshot := captureRespond(t)
	run := testRun()
	run.Steps[0].Status = types.StepStatusAwaitingApproval
	fj := `{"findings":[{"id":"review-1","severity":"warning","description":"design choice","action":"ask-user"}],"summary":"1 issue"}`
	run.Steps[0].FindingsJSON = &fj
	m := NewModel(sock, client, run)
	m.yoloMode = true

	if cmd := m.maybeAutoApproveCmd(); cmd != nil {
		deliverYoloReply(t, m, cmd)
	}
	calls := snapshot()
	if len(calls) != 1 || calls[0].Action != types.ActionFix {
		t.Fatalf("ordinary review findings were not fixed: %+v", calls)
	}
}

func TestModel_Update_YoloKeyTogglesMode(t *testing.T) {
	run := testRun()
	m := NewModel("/tmp/sock", nil, run)
	if m.yoloMode {
		t.Fatal("expected yolo mode off by default")
	}

	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	model := updated.(Model)
	if !model.yoloMode {
		t.Fatal("expected first y press to enable yolo mode")
	}

	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	model = updated.(Model)
	if model.yoloMode {
		t.Fatal("expected second y press to disable yolo mode")
	}
}

func TestModel_Yolo_AutoApprovesAwaitingStep(t *testing.T) {
	sock := testSocketPath(t)
	srv := startTestIPCServer(t, sock)

	var mu sync.Mutex
	var calls []ipc.RespondParams
	srv.Handle(ipc.MethodRespond, func(_ context.Context, raw json.RawMessage) (interface{}, error) {
		var params ipc.RespondParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		mu.Lock()
		calls = append(calls, params)
		mu.Unlock()
		return &ipc.RespondResult{OK: true}, nil
	})

	client, err := ipc.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	run := testRun()
	run.Steps[0].Status = types.StepStatusAwaitingApproval
	m := NewModel(sock, client, run)
	m.yoloMode = true

	cmd := m.maybeAutoApproveCmd()
	if cmd == nil {
		t.Fatal("expected auto-approve command when yolo on and step awaiting")
	}
	if msg := cmd(); msg != nil {
		t.Fatalf("expected nil msg from auto-approve, got %#v", msg)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 1 {
		t.Fatalf("expected exactly 1 respond call, got %d", len(calls))
	}
	if calls[0].Action != types.ActionApprove {
		t.Fatalf("action = %s, want %s", calls[0].Action, types.ActionApprove)
	}
	if calls[0].Step != types.StepReview {
		t.Fatalf("step = %s, want %s", calls[0].Step, types.StepReview)
	}
}

// captureRespond wires a model-facing IPC server that records every Respond
// call, returning the connected client plus accessors for the captured params.
func captureRespond(t *testing.T) (string, *ipc.Client, func() []ipc.RespondParams) {
	t.Helper()
	return captureRespondResult(t, ipc.RespondResult{OK: true})
}

// captureRespondResult is captureRespond with the daemon's answer chosen.
func captureRespondResult(t *testing.T, result ipc.RespondResult) (string, *ipc.Client, func() []ipc.RespondParams) {
	t.Helper()
	sock := testSocketPath(t)
	srv := startTestIPCServer(t, sock)

	var mu sync.Mutex
	var calls []ipc.RespondParams
	srv.Handle(ipc.MethodRespond, func(_ context.Context, raw json.RawMessage) (interface{}, error) {
		var params ipc.RespondParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		mu.Lock()
		calls = append(calls, params)
		mu.Unlock()
		return &result, nil
	})

	client, err := ipc.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })

	return sock, client, func() []ipc.RespondParams {
		mu.Lock()
		defer mu.Unlock()
		return append([]ipc.RespondParams(nil), calls...)
	}
}

func TestModel_Yolo_FixesActionableFindings(t *testing.T) {
	sock, client, snapshot := captureRespond(t)

	run := testRun()
	run.Steps[0].Status = types.StepStatusAwaitingApproval
	fj := `{"findings":[{"id":"review-1","severity":"warning","description":"design choice","action":"ask-user"}],"summary":"1 issue"}`
	run.Steps[0].FindingsJSON = &fj
	m := NewModel(sock, client, run)
	m.yoloMode = true

	cmd := m.maybeAutoApproveCmd()
	if cmd == nil {
		t.Fatal("expected a yolo command for an awaiting step with actionable findings")
	}
	deliverYoloReply(t, m, cmd)

	calls := snapshot()
	if len(calls) != 1 {
		t.Fatalf("expected 1 respond call, got %d", len(calls))
	}
	t.Logf("yolo response action=%s finding_ids=%v", calls[0].Action, calls[0].FindingIDs)
	if calls[0].Action != types.ActionFix {
		t.Fatalf("action = %s, want %s", calls[0].Action, types.ActionFix)
	}
	if len(calls[0].FindingIDs) != 1 || calls[0].FindingIDs[0] != "review-1" {
		t.Fatalf("FindingIDs = %v, want [review-1]", calls[0].FindingIDs)
	}
}

func TestModel_Yolo_FixesAllActionableFindingsDespiteManualDeselection(t *testing.T) {
	sock, client, snapshot := captureRespond(t)

	run := testRun()
	run.Steps[0].Status = types.StepStatusAwaitingApproval
	fj := `{"findings":[{"id":"review-1","severity":"warning","description":"first","action":"ask-user"},{"id":"review-2","severity":"warning","description":"second","action":"ask-user"}],"summary":"2 issues"}`
	run.Steps[0].FindingsJSON = &fj
	m := NewModel(sock, client, run)
	m.yoloMode = true
	m.findingSelections[types.StepReview] = map[string]bool{"review-1": true}

	cmd := m.maybeAutoApproveCmd()
	if cmd == nil {
		t.Fatal("expected a yolo command for an awaiting step with actionable findings")
	}
	deliverYoloReply(t, m, cmd)

	calls := snapshot()
	if len(calls) != 1 {
		t.Fatalf("expected 1 respond call, got %d", len(calls))
	}
	t.Logf("yolo response action=%s finding_ids=%v", calls[0].Action, calls[0].FindingIDs)
	if calls[0].Action != types.ActionFix {
		t.Fatalf("action = %s, want %s", calls[0].Action, types.ActionFix)
	}
	if got, want := calls[0].FindingIDs, []string{"review-1", "review-2"}; !slices.Equal(got, want) {
		t.Fatalf("FindingIDs = %v, want %v", got, want)
	}
}

func TestModel_Yolo_ApprovesNonActionableFindings(t *testing.T) {
	sock, client, snapshot := captureRespond(t)

	run := testRun()
	run.Steps[0].Status = types.StepStatusAwaitingApproval
	fj := `{"findings":[{"id":"review-1","severity":"info","description":"fyi","action":"no-op"}],"summary":"1 note"}`
	run.Steps[0].FindingsJSON = &fj
	m := NewModel(sock, client, run)
	m.yoloMode = true

	cmd := m.maybeAutoApproveCmd()
	if cmd == nil {
		t.Fatal("expected a yolo command for an awaiting step")
	}
	if msg := cmd(); msg != nil {
		t.Fatalf("expected nil msg, got %#v", msg)
	}

	calls := snapshot()
	if len(calls) != 1 {
		t.Fatalf("expected 1 respond call, got %d", len(calls))
	}
	t.Logf("yolo response action=%s finding_ids=%v", calls[0].Action, calls[0].FindingIDs)
	if calls[0].Action != types.ActionApprove {
		t.Fatalf("action = %s, want %s (non-actionable findings should be approved)", calls[0].Action, types.ActionApprove)
	}
}

func TestModel_Yolo_ApprovesFixReviewAfterFixingOnce(t *testing.T) {
	sock, client, snapshot := captureRespond(t)

	run := testRun()
	run.Steps[0].Status = types.StepStatusAwaitingApproval
	fj := `{"findings":[{"id":"review-1","severity":"warning","description":"design choice","action":"ask-user"}],"summary":"1 issue"}`
	run.Steps[0].FindingsJSON = &fj
	m := NewModel(sock, client, run)
	m.yoloMode = true

	// First gate: actionable findings -> fix.
	if cmd := m.maybeAutoApproveCmd(); cmd != nil {
		m = deliverYoloReply(t, m, cmd)
	} else {
		t.Fatal("expected fix command on first gate")
	}

	// The fix re-runs the step, which re-enters the gate as a fix_review. Yolo
	// must not fix again (that risks an unbounded loop); it accepts the result.
	m.steps[0].Status = types.StepStatusFixReview
	m.stepDiffLoaded[types.StepReview] = true
	if cmd := m.maybeAutoApproveCmd(); cmd != nil {
		cmd()
	} else {
		t.Fatal("expected approve command on fix_review gate")
	}

	calls := snapshot()
	if len(calls) != 2 {
		t.Fatalf("expected 2 respond calls, got %d", len(calls))
	}
	t.Logf("yolo responses first_action=%s first_finding_ids=%v second_action=%s second_finding_ids=%v", calls[0].Action, calls[0].FindingIDs, calls[1].Action, calls[1].FindingIDs)
	if calls[0].Action != types.ActionFix {
		t.Fatalf("first action = %s, want %s", calls[0].Action, types.ActionFix)
	}
	if calls[1].Action != types.ActionApprove {
		t.Fatalf("second action = %s, want %s", calls[1].Action, types.ActionApprove)
	}
}

// Yolo fixes a step once and accepts what is left, but an error that survives
// the fix waits for a person, exactly as under axi --yes.
func TestModel_Yolo_ParksWhenErrorsRemainAfterFix(t *testing.T) {
	sock, client, snapshot := captureRespond(t)
	run := testRun()
	run.Steps[0].Status = types.StepStatusAwaitingApproval
	fj := `{"findings":[{"id":"review-1","severity":"error","description":"data loss","action":"ask-user"}],"summary":"1 issue"}`
	run.Steps[0].FindingsJSON = &fj
	m := NewModel(sock, client, run)
	m.yoloMode = true

	cmd := m.maybeAutoApproveCmd()
	if cmd == nil {
		t.Fatal("expected fix command on first gate")
	}
	m = deliverYoloReply(t, m, cmd)

	m.steps[0].Status = types.StepStatusFixReview
	m.stepDiffLoaded[types.StepReview] = true
	if cmd := m.maybeAutoApproveCmd(); cmd != nil {
		t.Fatal("yolo answered a fix_review gate that still holds an error")
	}
	if m.yoloApproved[types.StepReview] {
		t.Fatal("the parked gate consumed yolo's approval")
	}

	// The person's own approve stays available.
	cmd = m.respondCmd(types.ActionApprove)
	if cmd == nil {
		t.Fatal("explicit approve was blocked")
	}
	if msg := cmd(); msg != nil {
		t.Fatalf("explicit approve failed: %v", msg)
	}
	calls := snapshot()
	if len(calls) != 2 || calls[0].Action != types.ActionFix || calls[1].Action != types.ActionApprove {
		t.Fatalf("responses = %+v, want the automatic fix then the explicit approve", calls)
	}
}

// A fresh TUI attaches at an ordinary gate a validation restart re-parked. Only
// the snapshot's round counts tell yolo that somebody already requested a fix.
func TestModel_Yolo_ReattachedAfterFixRounds(t *testing.T) {
	for _, tt := range []struct {
		name                 string
		severity             string
		fixRounds, autoFixes int
		wantFix              bool // false: the gate stays parked
	}{
		{"error after a requested fix stays parked", types.FindingSeverityError, 2, 1, false},
		{"error after only automatic fixes gets its one fix", types.FindingSeverityError, 2, 2, true},
		{"warning after a requested fix is still fixed", types.FindingSeverityWarning, 2, 1, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			sock, client, snapshot := captureRespond(t)
			run := testRun()
			findings := `{"findings":[{"id":"ci-1","severity":"` + tt.severity + `","description":"build","action":"auto-fix","category":"ci-check"}]}`
			run.Steps = []ipc.StepResultInfo{{
				StepName: types.StepCI, Status: types.StepStatusAwaitingApproval, FindingsJSON: &findings,
				RoundCount: 4, FixRoundCount: tt.fixRounds, AutoFixRoundCount: tt.autoFixes,
			}}
			m := NewModel(sock, client, run)
			m.yoloMode = true

			cmd := m.maybeAutoApproveCmd()
			if !tt.wantFix {
				if cmd != nil {
					t.Fatal("yolo answered a gate whose requested fix left an error")
				}
				return
			}
			if cmd == nil {
				t.Fatal("yolo sent nothing")
			}
			deliverYoloReply(t, m, cmd)
			if calls := snapshot(); len(calls) != 1 || calls[0].Action != types.ActionFix {
				t.Fatalf("responses = %+v, want one fix", calls)
			}
		})
	}
}

func TestModel_Yolo_ApprovesExistingFixReviewWithoutPriorFix(t *testing.T) {
	sock, client, snapshot := captureRespond(t)

	run := testRun()
	run.Steps[0].Status = types.StepStatusFixReview
	fj := `{"findings":[{"id":"review-1","severity":"warning","description":"still here","action":"ask-user"}],"summary":"1 issue"}`
	run.Steps[0].FindingsJSON = &fj
	m := NewModel(sock, client, run)
	m.yoloMode = true
	m.stepDiffLoaded[types.StepReview] = true

	cmd := m.maybeAutoApproveCmd()
	if cmd == nil {
		t.Fatal("expected yolo to approve an existing fix_review gate")
	}
	if msg := cmd(); msg != nil {
		t.Fatalf("expected nil msg, got %#v", msg)
	}

	calls := snapshot()
	if len(calls) != 1 {
		t.Fatalf("expected 1 respond call, got %d", len(calls))
	}
	t.Logf("yolo response action=%s finding_ids=%v", calls[0].Action, calls[0].FindingIDs)
	if calls[0].Action != types.ActionApprove {
		t.Fatalf("action = %s, want %s", calls[0].Action, types.ActionApprove)
	}
}

func TestModel_Yolo_DoesNotAutoApproveTwiceForSameStep(t *testing.T) {
	run := testRun()
	run.Steps[0].Status = types.StepStatusAwaitingApproval
	m := NewModel("/tmp/sock", nil, run)
	m.yoloMode = true

	if cmd := m.maybeAutoApproveCmd(); cmd == nil {
		t.Fatal("expected first auto-approve command")
	}
	if cmd := m.maybeAutoApproveCmd(); cmd != nil {
		t.Fatal("expected no second auto-approve command for the same awaiting step")
	}
}

func TestModel_Yolo_NoAutoApproveWhenOff(t *testing.T) {
	run := testRun()
	run.Steps[0].Status = types.StepStatusAwaitingApproval
	m := NewModel("/tmp/sock", nil, run)

	if cmd := m.maybeAutoApproveCmd(); cmd != nil {
		t.Fatal("expected no auto-approve command when yolo off")
	}
}

func TestModel_View_FooterShowsYoloLabel(t *testing.T) {
	lipgloss.SetColorProfile(termenv.Ascii)
	run := testRun()
	m := NewModel("", nil, run)
	m.width = 120
	m.height = 40

	plain := stripANSI(m.View())
	if !footerContains(plain, "y", "yolo") {
		t.Errorf("footer should show 'y yolo' when yolo off, got:\n%s", plain)
	}

	m.yoloMode = true
	plain = stripANSI(m.View())
	if !footerContains(plain, "y", "end yolo") {
		t.Errorf("footer should show 'y end yolo' when yolo on, got:\n%s", plain)
	}
}

func footerContains(plain string, needles ...string) bool {
	for _, line := range strings.Split(plain, "\n") {
		all := true
		for _, n := range needles {
			if !strings.Contains(line, n) {
				all = false
				break
			}
		}
		if all {
			return true
		}
	}
	return false
}

// deliverYoloReply sends a fix request and hands the daemon's reply back to the
// model, as the program loop does.
func deliverYoloReply(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	reply, ok := cmd().(yoloReplyMsg)
	if !ok || reply.err != nil {
		t.Fatalf("automatic fix reply = %#v, want an accepted one", reply)
	}
	updated, _ := m.Update(reply)
	return updated.(Model)
}
