package tui

import (
	"slices"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// Intent (issue #1794): yolo never sends a report-only check to the fixer.
func TestModel_Yolo_NeverSendsReportOnlyChecksToTheFixer(t *testing.T) {
	const reportOnly = `{"id":"ci-1","severity":"warning","description":"preview","action":"ask-user","category":"ci-report-only"}`
	const setupOnly = `{"id":"ci-1","severity":"warning","description":"preview","action":"ask-user","category":"ci-transient-report-only"}`
	for _, tc := range []struct {
		name     string
		findings string
		action   types.ApprovalAction
		ids      []string
	}{
		{name: "alone it is accepted", findings: `{"findings":[` + reportOnly + `]}`, action: types.ActionApprove},
		{name: "a setup failure alone is accepted", findings: `{"findings":[` + setupOnly + `]}`, action: types.ActionApprove},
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
			run.Steps = []ipc.StepResultInfo{{StepName: types.StepCI, Status: types.StepStatusAwaitingApproval, FindingsJSON: &tc.findings}}
			m := NewModel(sock, client, run)
			m.yoloMode = true
			m.stepDiffLoaded[types.StepCI] = true
			cmd := m.maybeAutoApproveCmd()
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
