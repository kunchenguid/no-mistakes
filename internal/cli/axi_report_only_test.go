package cli

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/types"
)

// Rule (issue #1794): --yes never sends a report-only check to the fixer. It
// fixes the other findings only when at least one of them is actionable.
//
// Every gate of up to four findings drawn from the four shapes a CI gate holds.
func TestGateResolution_NeverSelectsReportOnlyChecks(t *testing.T) {
	t.Parallel()
	shapes := []types.Finding{
		{Action: types.ActionAskUser, Category: types.FindingCategoryCIReportOnly},
		{Action: types.ActionAutoFix, Category: types.FindingCategoryCICheck},
		{Action: types.ActionAskUser, Category: types.FindingCategoryCIReviewBot},
		{Action: types.ActionNoOp},
	}
	gates := [][]types.Finding{nil}
	for first, size := 0, 1; size <= 4; size++ {
		last := len(gates)
		for _, prefix := range gates[first:last] {
			for _, shape := range shapes {
				shape.ID = fmt.Sprintf("ci-%d", size)
				shape.Severity, shape.Description = types.FindingSeverityWarning, "d"
				gates = append(gates, append(slices.Clone(prefix), shape))
			}
		}
		first = last
	}
	for _, items := range gates {
		raw, err := json.Marshal(types.Findings{Items: items})
		if err != nil {
			t.Fatal(err)
		}
		var others []string
		actionable := false
		for _, item := range items {
			if item.Category == types.FindingCategoryCIReportOnly {
				continue
			}
			others = append(others, item.ID)
			actionable = actionable || item.Action != types.ActionNoOp
		}
		wantAction, wantIDs := types.ActionApprove, []string(nil)
		if actionable {
			wantAction, wantIDs = types.ActionFix, others
		}
		action, ids := gateResolution(stepView{Name: "ci", Status: string(types.StepStatusAwaitingApproval), FindingsJSON: string(raw)}, false)
		if action != wantAction || !slices.Equal(ids, wantIDs) {
			t.Fatalf("gate %s: got %s %v, want %s %v", raw, action, ids, wantAction, wantIDs)
		}
	}
}
