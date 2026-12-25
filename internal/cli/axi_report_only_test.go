package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// Rule (issue #1794): --yes never sends a report-only check to the fixer. It
// fixes the other findings only when at least one of them is actionable, and
// then lists each report-only one as ignored, which the daemon keeps open. It
// never approves a gate that holds a report-only one, after its fix either.
//
// Every gate of up to four findings drawn from the five shapes a CI gate holds.
func TestGateResolution_NeverSelectsReportOnlyChecks(t *testing.T) {
	t.Parallel()
	// What --yes owes each shape, written down beside it: sent to the fixer or
	// listed as ignored, and whether it alone is a reason to fix the gate.
	shapes := []struct {
		finding            types.Finding
		selected, warrants bool
	}{
		{finding: types.Finding{Action: types.ActionAskUser, Category: types.FindingCategoryCIReportOnly}},
		{finding: types.Finding{Action: types.ActionAskUser, Category: types.FindingCategoryCITransientReportOnly}},
		{finding: types.Finding{Action: types.ActionAutoFix, Category: types.FindingCategoryCICheck}, selected: true, warrants: true},
		{finding: types.Finding{Action: types.ActionAskUser, Category: types.FindingCategoryCIReviewBot}, selected: true, warrants: true},
		{finding: types.Finding{Action: types.ActionNoOp}, selected: true},
	}
	gates := [][]int{nil}
	for first, size := 0, 1; size <= 4; size++ {
		last := len(gates)
		for _, prefix := range gates[first:last] {
			for shape := range shapes {
				gates = append(gates, append(slices.Clone(prefix), shape))
			}
		}
		first = last
	}
	for _, gate := range gates {
		var items []types.Finding
		var selected, notSelected []string
		warranted, held := false, false
		for position, shape := range gate {
			item := shapes[shape].finding
			item.ID = fmt.Sprintf("ci-%d", position+1)
			item.Severity, item.Description = types.FindingSeverityWarning, "d"
			items = append(items, item)
			if shapes[shape].selected {
				selected = append(selected, item.ID)
			} else {
				notSelected = append(notSelected, item.ID)
				held = true
			}
			warranted = warranted || shapes[shape].warrants
		}
		raw, err := json.Marshal(types.Findings{Items: items})
		if err != nil {
			t.Fatal(err)
		}
		settled := types.ActionApprove
		if held {
			settled = ""
		}
		wantAction, wantIDs, wantDeclined := settled, []string(nil), []string(nil)
		if warranted {
			wantAction, wantIDs, wantDeclined = types.ActionFix, selected, notSelected
		}
		action, ids, declined := gateResolution(stepView{Name: "ci", Status: string(types.StepStatusAwaitingApproval), FindingsJSON: string(raw)}, false)
		if action != wantAction || !slices.Equal(ids, wantIDs) || !slices.Equal(declined, wantDeclined) {
			t.Fatalf("gate %s: got %s %v declining %v, want %s %v declining %v", raw, action, ids, declined, wantAction, wantIDs, wantDeclined)
		}
		for _, after := range []struct {
			status types.StepStatus
			fixed  bool
		}{{types.StepStatusFixReview, false}, {types.StepStatusAwaitingApproval, true}} {
			action, ids, declined := gateResolution(stepView{Name: "ci", Status: string(after.status), FindingsJSON: string(raw)}, after.fixed)
			if action != settled || ids != nil || declined != nil {
				t.Fatalf("gate %s after a fix (%s): got %q %v declining %v, want %q", raw, after.status, action, ids, declined, settled)
			}
		}
	}
}

// Intent (issue #1794): a person chose the report-only check at a mixed gate and
// the daemon stopped before the fixer ran. Reattaching with --yes must still get
// that repair dispatched, without declining or claiming the person's choice.
func TestDriveRun_YesKeepsAnEarlierReportOnlyChoice(t *testing.T) {
	socketPath := filepath.Join(makeSocketSafeTempDir(t), "earlier-choice.sock")
	srv := ipc.NewServer()
	var mu sync.Mutex
	var responses []ipc.RespondParams
	srv.Handle(ipc.MethodRespond, func(_ context.Context, raw json.RawMessage) (interface{}, error) {
		var params ipc.RespondParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		mu.Lock()
		defer mu.Unlock()
		responses = append(responses, params)
		if slices.Contains(params.IgnoreFindingIDs, "ci-1") {
			return &ipc.RespondResult{Refusal: "ci-1 was already chosen to fix", DeclinedEarlierFix: []string{"ci-1"}}, nil
		}
		return &ipc.RespondResult{OK: true}, nil
	})
	done := make(chan error, 1)
	go func() { done <- srv.Serve(socketPath) }()
	t.Cleanup(func() {
		srv.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("IPC server did not stop")
		}
	})
	var client *ipc.Client
	deadline := time.Now().Add(5 * time.Second)
	for client == nil {
		dialed, err := ipc.Dial(socketPath)
		if err == nil {
			client = dialed
		} else if time.Now().After(deadline) {
			t.Fatalf("IPC server did not become ready: %v", err)
		} else {
			time.Sleep(10 * time.Millisecond)
		}
	}
	defer client.Close()

	findings := `{"findings":[` +
		`{"id":"ci-1","severity":"error","description":"preview","action":"ask-user","category":"ci-report-only","check":"preview"},` +
		`{"id":"ci-2","severity":"error","description":"build","action":"auto-fix","category":"ci-check","check":"build"}` +
		`],"summary":"two failing checks"}`
	parked := &ipc.RunInfo{
		ID: "run-1", Status: types.RunRunning,
		Steps: []ipc.StepResultInfo{{StepName: types.StepCI, Status: types.StepStatusAwaitingApproval, FindingsJSON: &findings}},
	}
	finished := &ipc.RunInfo{ID: "run-1", Status: types.RunCompleted}
	events := make(chan ipc.Event)
	close(events)
	source := &scriptedRunStateSource{
		subscriptions: []scriptedSubscription{{events: events}, {events: make(chan ipc.Event)}},
		runs:          []*ipc.RunInfo{parked, finished},
	}
	reconciler := newRunReconciler(source, parked.ID)
	defer reconciler.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	run, _, err := driveRunWithReconciler(ctx, io.Discard, client, reconciler, parked.ID, true)
	if err != nil || run != finished {
		t.Fatalf("run = %+v err = %v, want the run to continue", run, err)
	}
	mu.Lock()
	defer mu.Unlock()
	last := responses[len(responses)-1]
	if last.Action != types.ActionFix || !slices.Equal(last.FindingIDs, []string{"ci-2"}) || len(last.IgnoreFindingIDs) != 0 || !last.Unattended {
		t.Fatalf("accepted response = %+v, want an unattended fix of ci-2 that omits ci-1", last)
	}
}

// Intent (issue #1794): --yes waits for a person when only report-only checks are
// left, and a fix the daemon withheld whole does not use up its one fix.
func TestDriveRun_YesAroundReportOnlyChecks(t *testing.T) {
	const reportOnly = `{"findings":[{"id":"ci-1","severity":"warning","description":"preview","action":"ask-user","category":"ci-report-only","check":"preview"}]}`
	const failing = `{"findings":[{"id":"ci-2","severity":"error","description":"build","action":"auto-fix","category":"ci-check","check":"build"}]}`
	gate := func(status types.StepStatus, rounds int, findings string) *ipc.RunInfo {
		return &ipc.RunInfo{ID: "run-1", Status: types.RunRunning, Steps: []ipc.StepResultInfo{{StepName: types.StepCI, Status: status, RoundCount: rounds, FindingsJSON: &findings}}}
	}
	const mixed = `{"findings":[{"id":"ci-1","severity":"warning","description":"preview","action":"ask-user","category":"ci-report-only","check":"preview"},{"id":"ci-2","severity":"error","description":"build","action":"auto-fix","category":"ci-check","check":"build"}]}`
	finished := &ipc.RunInfo{ID: "run-1", Status: types.RunCompleted}
	for _, tc := range []struct {
		name     string
		runs     []*ipc.RunInfo
		withheld bool // the daemon dispatches nothing from the first fix
		want     []types.ApprovalAction
		last     *ipc.RunInfo
	}{
		{name: "report-only alone waits", runs: []*ipc.RunInfo{gate(types.StepStatusAwaitingApproval, 1, reportOnly)}},
		{name: "report-only alone waits after a fix", runs: []*ipc.RunInfo{gate(types.StepStatusFixReview, 2, reportOnly)}},
		{
			name: "a mixed gate waits after the one fix",
			runs: []*ipc.RunInfo{gate(types.StepStatusAwaitingApproval, 1, mixed), gate(types.StepStatusAwaitingApproval, 1, mixed), gate(types.StepStatusFixReview, 2, mixed)},
			want: []types.ApprovalAction{types.ActionFix},
			last: gate(types.StepStatusFixReview, 2, mixed),
		},
		{
			name: "a dispatched fix is not repeated",
			runs: []*ipc.RunInfo{gate(types.StepStatusAwaitingApproval, 1, failing), gate(types.StepStatusAwaitingApproval, 2, failing), finished},
			want: []types.ApprovalAction{types.ActionFix},
			last: gate(types.StepStatusAwaitingApproval, 2, failing),
		},
		{
			name:     "a withheld fix is still available",
			withheld: true,
			runs:     []*ipc.RunInfo{gate(types.StepStatusAwaitingApproval, 1, failing), gate(types.StepStatusAwaitingApproval, 2, failing), finished},
			want:     []types.ApprovalAction{types.ActionFix, types.ActionFix},
			last:     finished,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			socketPath := filepath.Join(makeSocketSafeTempDir(t), "yes.sock")
			srv := ipc.NewServer()
			var mu sync.Mutex
			var actions []types.ApprovalAction
			srv.Handle(ipc.MethodRespond, func(_ context.Context, raw json.RawMessage) (interface{}, error) {
				var params ipc.RespondParams
				if err := json.Unmarshal(raw, &params); err != nil {
					return nil, err
				}
				mu.Lock()
				defer mu.Unlock()
				actions = append(actions, params.Action)
				return &ipc.RespondResult{OK: true, NothingDispatched: tc.withheld && len(actions) == 1}, nil
			})
			done := make(chan error, 1)
			go func() { done <- srv.Serve(socketPath) }()
			t.Cleanup(func() {
				srv.Close()
				select {
				case <-done:
				case <-time.After(5 * time.Second):
					t.Error("IPC server did not stop")
				}
			})
			var client *ipc.Client
			deadline := time.Now().Add(5 * time.Second)
			for client == nil {
				dialed, err := ipc.Dial(socketPath)
				if err == nil {
					client = dialed
				} else if time.Now().After(deadline) {
					t.Fatalf("IPC server did not become ready: %v", err)
				} else {
					time.Sleep(10 * time.Millisecond)
				}
			}
			defer client.Close()

			events := make(chan ipc.Event)
			close(events)
			subscriptions := []scriptedSubscription{{events: events}}
			for range tc.runs {
				subscriptions = append(subscriptions, scriptedSubscription{events: events})
			}
			source := &scriptedRunStateSource{subscriptions: subscriptions, runs: slices.Clone(tc.runs)}
			reconciler := newRunReconciler(source, "run-1")
			defer reconciler.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			run, _, err := driveRunWithReconciler(ctx, io.Discard, client, reconciler, "run-1", true)
			last := tc.last
			if last == nil {
				last = tc.runs[0]
			}
			if err != nil || !reflect.DeepEqual(run, last) {
				t.Fatalf("run = %+v err = %v, want %+v", run, err, last)
			}
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(actions, tc.want) {
				t.Fatalf("responses = %v, want %v", actions, tc.want)
			}
		})
	}
}
