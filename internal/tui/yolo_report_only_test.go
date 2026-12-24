package tui

import (
	"slices"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// Intent (issue #1794): yolo never sends a report-only check to the fixer, and
// waits for a person when nothing else is left.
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
			if msg := cmd(); msg != nil {
				t.Fatalf("automatic response failed: %v", msg)
			}
			calls := snapshot()
			if len(calls) != 1 || calls[0].Action != tc.action || !slices.Equal(calls[0].FindingIDs, tc.ids) || !calls[0].Unattended {
				t.Fatalf("calls = %+v, want one %s of %v", calls, tc.action, tc.ids)
			}
		})
	}
}

// Intent (issue #1794): a request the daemon withheld whole ran no fixer, so
// yolo may still send its one fix; a refused one is never followed by approval.
func TestModel_Yolo_UndispatchedFixIsNotSpent(t *testing.T) {
	const gate = `{"findings":[{"id":"ci-1","severity":"error","description":"test","action":"auto-fix","category":"ci-check"}]}`
	for _, tc := range []struct {
		name   string
		result ipc.RespondResult
		next   types.ApprovalAction // what yolo sends at the next park; "" for nothing
	}{
		{name: "withheld whole", result: ipc.RespondResult{OK: true, NothingDispatched: true}, next: types.ActionFix},
		{name: "dispatched", result: ipc.RespondResult{OK: true}, next: types.ActionApprove},
		{name: "refused", result: ipc.RespondResult{Refusal: "cannot tell what may be repaired"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sock, client, snapshot := captureRespondResult(t, tc.result)
			run := testRun()
			findings := gate
			run.Steps = []ipc.StepResultInfo{{StepName: types.StepCI, Status: types.StepStatusAwaitingApproval, FindingsJSON: &findings}}
			m := NewModel(sock, client, run)
			m.yoloMode = true
			cmd := m.maybeAutoApproveCmd()
			if cmd == nil {
				t.Fatal("yolo sent nothing")
			}
			var follow tea.Cmd
			if msg := cmd(); msg != nil {
				updated, next := m.Update(msg)
				m, follow = updated.(Model), next
			} else {
				follow = m.maybeAutoApproveCmd()
			}
			if tc.next == "" {
				if follow != nil || m.maybeAutoApproveCmd() != nil {
					t.Fatal("yolo answered again after a refusal")
				}
				return
			}
			if follow == nil {
				t.Fatal("yolo sent nothing at the next park")
			}
			follow()
			calls := snapshot()
			if len(calls) != 2 || calls[1].Action != tc.next {
				t.Fatalf("calls = %+v, want a second %s", calls, tc.next)
			}
		})
	}
}
