package tui

import (
	"slices"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// Intent (issue #1794): yolo never sends a report-only check to the fixer, and
// never approves a gate that holds one.
func TestModel_Yolo_NeverSendsReportOnlyChecksToTheFixer(t *testing.T) {
	const reportOnly = `{"id":"ci-1","severity":"warning","description":"preview","action":"ask-user","category":"ci-report-only"}`
	const setupOnly = `{"id":"ci-1","severity":"warning","description":"preview","action":"ask-user","category":"ci-transient-report-only"}`
	for _, tc := range []struct {
		name     string
		findings string
		action   types.ApprovalAction
		ids      []string
		// fixReview parks the gate after a fix round.
		fixReview bool
	}{
		{name: "alone it waits", findings: `{"findings":[` + reportOnly + `]}`},
		{name: "a setup failure alone waits", findings: `{"findings":[` + setupOnly + `]}`},
		{name: "it waits at a fix review too", findings: `{"findings":[` + reportOnly + `]}`, fixReview: true},
		{name: "a mixed gate waits at a fix review", findings: `{"findings":[` + reportOnly + `,{"id":"ci-2","severity":"error","description":"test","action":"auto-fix","category":"ci-check"}]}`, fixReview: true},
		{name: "a listed review bot waits", findings: `{"findings":[{"id":"ci-1","severity":"warning","description":"bot","action":"ask-user","category":"ci-review-bot-report-only"}]}`},
		{
			name:     "a setup failure stays behind the fix",
			findings: `{"findings":[` + setupOnly + `,{"id":"ci-2","severity":"error","description":"test","action":"auto-fix","category":"ci-check"}]}`,
			action:   types.ActionFix,
			ids:      []string{"ci-2"},
		},
		{
			name:     "beside a real failure only that one is fixed",
			findings: `{"findings":[` + reportOnly + `,{"id":"ci-2","severity":"error","description":"test","action":"auto-fix","category":"ci-check"}]}`,
			action:   types.ActionFix,
			ids:      []string{"ci-2"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sock, client, snapshot := captureRespond(t)
			run := testRun()
			status := types.StepStatusAwaitingApproval
			if tc.fixReview {
				status = types.StepStatusFixReview
			}
			run.Steps = []ipc.StepResultInfo{{StepName: types.StepCI, Status: status, FindingsJSON: &tc.findings}}
			m := NewModel(sock, client, run)
			m.yoloMode = true
			m.stepDiffLoaded[types.StepCI] = true
			cmd := m.maybeAutoApproveCmd()
			if tc.action == "" {
				if cmd != nil {
					t.Fatal("yolo answered a gate that only has report-only checks")
				}
				return
			}
			if cmd == nil {
				t.Fatal("yolo sent nothing")
			}
			if reply, ok := cmd().(yoloReplyMsg); ok && reply.err != nil {
				t.Fatalf("automatic response failed: %v", reply.err)
			}
			calls := snapshot()
			if len(calls) != 1 || calls[0].Action != tc.action || !slices.Equal(calls[0].FindingIDs, tc.ids) || !calls[0].Unattended {
				t.Fatalf("calls = %+v, want one %s of %v", calls, tc.action, tc.ids)
			}
		})
	}
}

// Rule (issue #1794): yolo's one fix is spent only when a fixer ran. It never
// answers the same gate twice, whichever of the reply and the next gate arrives
// first.
func TestModel_Yolo_WaitsForTheReplyAndANewerGate(t *testing.T) {
	const gate = `{"findings":[{"id":"ci-1","severity":"error","description":"test","action":"auto-fix","category":"ci-check"}]}`
	const nextGate = `{"findings":[{"id":"ci-7","severity":"error","description":"lint","action":"auto-fix","category":"ci-check"}]}`
	for _, tc := range []struct {
		name   string
		result ipc.RespondResult
		next   types.ApprovalAction // what yolo sends at the next gate; "" for nothing
	}{
		{name: "withheld whole", result: ipc.RespondResult{OK: true, NothingDispatched: true}, next: types.ActionFix},
		{name: "dispatched", result: ipc.RespondResult{OK: true}},
		{name: "refused", result: ipc.RespondResult{Refusal: "cannot tell what may be repaired"}},
	} {
		for _, replyFirst := range []bool{true, false} {
			order := "gate first"
			if replyFirst {
				order = "reply first"
			}
			t.Run(tc.name+", "+order, func(t *testing.T) {
				sock, client, snapshot := captureRespondResult(t, tc.result)
				run := testRun()
				findings := gate
				run.Steps = []ipc.StepResultInfo{{StepName: types.StepCI, Status: types.StepStatusAwaitingApproval, FindingsJSON: &findings}}
				m := NewModel(sock, client, run)
				m.yoloMode = true
				step := types.StepCI
				park := func(findings string) {
					status := string(types.StepStatusAwaitingApproval)
					m.applyEvent(ipc.Event{Type: ipc.EventStepCompleted, RunID: run.ID, StepName: &step, Status: &status, Findings: &findings})
				}
				advance := func() {
					m.applyEvent(ipc.Event{Type: ipc.EventStepStarted, RunID: run.ID, StepName: &step})
					park(nextGate)
				}
				var sent []tea.Cmd
				collect := func(cmd tea.Cmd) {
					if cmd != nil {
						sent = append(sent, cmd)
					}
				}
				first := m.maybeAutoApproveCmd()
				if first == nil {
					t.Fatal("yolo sent nothing")
				}
				reply := first()
				deliver := func() {
					updated, follow := m.Update(reply)
					m = updated.(Model)
					collect(follow)
				}
				if replyFirst {
					deliver()
					park(gate) // the old gate, delivered again
					collect(m.maybeAutoApproveCmd())
					if len(sent) != 0 {
						t.Fatal("yolo answered the gate it had already answered")
					}
					advance()
					collect(m.maybeAutoApproveCmd())
				} else {
					advance()
					collect(m.maybeAutoApproveCmd())
					if len(sent) != 0 {
						t.Fatal("yolo answered before the daemon replied")
					}
					deliver()
				}
				if tc.next == "" {
					if len(sent) != 0 {
						t.Fatal("yolo answered a gate it had to leave alone")
					}
					if calls := snapshot(); len(calls) != 1 || calls[0].Action != types.ActionFix {
						t.Fatalf("calls = %+v, want only the first fix", calls)
					}
					return
				}
				if len(sent) != 1 {
					t.Fatalf("yolo sent %d responses at the next gate, want one", len(sent))
				}
				sent[0]()
				calls := snapshot()
				if len(calls) != 2 || calls[1].Action != tc.next || !slices.Equal(calls[1].FindingIDs, []string{"ci-7"}) {
					t.Fatalf("calls = %+v, want a second %s for the new gate", calls, tc.next)
				}
			})
		}
	}
}

// Rule (issue #1794): a gate only the reconciled snapshot carries is answered
// like one an event carries: once, after the reply, and never for report-only
// checks alone.
func TestModel_Yolo_AnswersAGateOnlyTheSnapshotCarries(t *testing.T) {
	const gate = `{"findings":[{"id":"ci-1","severity":"error","description":"test","action":"auto-fix","category":"ci-check"}]}`
	const required = `{"findings":[{"id":"ci-7","severity":"error","description":"lint","action":"auto-fix","category":"ci-check"}]}`
	const reportOnly = `{"findings":[{"id":"ci-8","severity":"warning","description":"preview","action":"ask-user","category":"ci-report-only"}]}`
	for _, tc := range []struct {
		name       string
		next       string
		replyFirst bool
		answered   bool
		rounds     int // the snapshot's round count, which events never carry
	}{
		{name: "required, after the reply", next: required, replyFirst: true, answered: true},
		{name: "required, before the reply", next: required, answered: true},
		{name: "report-only", next: reportOnly, replyFirst: true},
		{name: "the same gate with its round count", next: gate, rounds: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sock, client, snapshot := captureRespondResult(t, ipc.RespondResult{OK: true, NothingDispatched: tc.rounds == 0})
			run := testRun()
			findings, next := gate, tc.next
			run.Steps = []ipc.StepResultInfo{{StepName: types.StepCI, Status: types.StepStatusAwaitingApproval, FindingsJSON: &findings}}
			m := NewModel(sock, client, run)
			m.yoloMode = true
			first := m.maybeAutoApproveCmd()
			if first == nil {
				t.Fatal("yolo sent nothing")
			}
			reply := first()
			var sent []tea.Cmd
			update := func(msg tea.Msg) {
				updated, cmd := m.Update(msg)
				m = updated.(Model)
				if cmd != nil {
					sent = append(sent, cmd)
				}
			}
			if tc.replyFirst {
				update(reply)
			}
			reconciled := *run
			reconciled.Steps = []ipc.StepResultInfo{{StepName: types.StepCI, Status: types.StepStatusAwaitingApproval, RoundCount: tc.rounds, FindingsJSON: &next}}
			update(runReconciledMsg{run: &reconciled, subscriptionID: m.subscriptionID})
			if !tc.replyFirst {
				if len(sent) != 0 {
					t.Fatal("yolo answered before the daemon replied")
				}
				update(reply)
			}
			if !tc.answered {
				if len(sent) != 0 {
					t.Fatal("yolo answered a gate it had to leave alone")
				}
				return
			}
			if len(sent) != 1 {
				t.Fatalf("yolo sent %d responses at the reconciled gate, want one", len(sent))
			}
			sent[0]()
			calls := snapshot()
			if len(calls) != 2 || calls[1].Action != types.ActionFix || !slices.Equal(calls[1].FindingIDs, []string{"ci-7"}) {
				t.Fatalf("calls = %+v, want one fix of ci-7", calls)
			}
		})
	}
}

// Rule (issue #1794): a new round with identical findings is a new gate even
// when its running event is missed, and a duplicate of the answered round is
// not. The daemon's execution time for a step grows with each round, and both
// the event and the snapshot carry it.
func TestModel_Yolo_AnswersANewRoundWithIdenticalFindings(t *testing.T) {
	const gate = `{"findings":[{"id":"ci-1","severity":"error","description":"test","action":"auto-fix","category":"ci-check"}]}`
	for _, tc := range []struct {
		name       string
		executedMS int64
		rounds     int
		answered   bool
	}{
		{name: "the next round", executedMS: 900, rounds: 2, answered: true},
		{name: "the same round with its round count", executedMS: 400, rounds: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sock, client, _ := captureRespondResult(t, ipc.RespondResult{OK: true, NothingDispatched: true})
			run := testRun()
			run.Steps = []ipc.StepResultInfo{{StepName: types.StepCI, Status: types.StepStatusRunning}}
			m := NewModel(sock, client, run)
			m.yoloMode = true
			step, status, findings, parkedMS := types.StepCI, string(types.StepStatusAwaitingApproval), gate, int64(400)
			m.applyEvent(ipc.Event{Type: ipc.EventStepCompleted, RunID: run.ID, StepName: &step, Status: &status, Findings: &findings, DurationMS: &parkedMS})
			first := m.maybeAutoApproveCmd()
			if first == nil {
				t.Fatal("yolo sent nothing")
			}
			updated, _ := m.Update(first())
			m = updated.(Model)
			reconciled := *run
			reconciled.Steps = []ipc.StepResultInfo{{StepName: types.StepCI, Status: types.StepStatusAwaitingApproval, DurationMS: &tc.executedMS, RoundCount: tc.rounds, FindingsJSON: &findings}}
			_, cmd := m.Update(runReconciledMsg{run: &reconciled, subscriptionID: m.subscriptionID})
			if answered := cmd != nil; answered != tc.answered {
				t.Fatalf("yolo answered = %t, want %t", answered, tc.answered)
			}
		})
	}
}
