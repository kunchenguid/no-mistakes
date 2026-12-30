package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/kunchenguid/no-mistakes/internal/cimonitor"
	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

func ciRunView(ciStatus types.StepStatus) runView {
	return runView{
		ID:     "run-1",
		Branch: "feature/x",
		Status: string(types.RunRunning),
		Steps: []stepView{
			{Name: string(types.StepPR), Status: string(types.StepStatusCompleted)},
			{Name: string(types.StepCI), Status: string(ciStatus)},
		},
	}
}

func TestDriveRun_HealthyWaitStaysWithinRequestBudget(t *testing.T) {
	root := makeSocketSafeTempDir(t)
	socketPath := filepath.Join(root, "axi-drive.sock")
	srv := ipc.NewServer()
	var getRunCalls atomic.Int32
	var subscribeCalls atomic.Int32
	srv.Handle(ipc.MethodGetRun, func(_ context.Context, _ json.RawMessage) (interface{}, error) {
		getRunCalls.Add(1)
		return &ipc.GetRunResult{Run: &ipc.RunInfo{
			ID:     "run-1",
			Status: types.RunRunning,
		}}, nil
	})
	srv.HandleStream(ipc.MethodSubscribe, func(ctx context.Context, _ json.RawMessage) (ipc.StreamFunc, error) {
		subscribeCalls.Add(1)
		return func(func(interface{}) error) error {
			<-ctx.Done()
			return nil
		}, nil
	})
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(socketPath) }()
	t.Cleanup(func() {
		srv.Close()
		select {
		case <-errCh:
		case <-time.After(time.Second):
			t.Error("IPC server did not stop")
		}
	})

	var client *ipc.Client
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		var err error
		client, err = ipc.Dial(socketPath)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if client == nil {
		t.Fatal("IPC server did not become ready")
	}
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Millisecond)
	defer cancel()
	_, _, err := driveRun(ctx, io.Discard, client, socketPath, "run-1", false)
	if err == nil || err != context.DeadlineExceeded {
		t.Fatalf("driveRun error = %v, want context deadline", err)
	}
	if got := getRunCalls.Load(); got != 1 {
		t.Fatalf("healthy 900ms wait made %d get_run requests, want exactly 1 initial reconciliation", got)
	}
	if got := subscribeCalls.Load(); got != 1 {
		t.Fatalf("healthy 900ms wait made %d subscriptions, want 1", got)
	}
}

func TestRunReconciler_SubscribeFirstAndCoalescesDuplicateDelayedEvents(t *testing.T) {
	events := make(chan ipc.Event, 4)
	source := &scriptedRunStateSource{
		subscriptions: []scriptedSubscription{{events: events}},
		runs: []*ipc.RunInfo{
			{ID: "run-1", Status: types.RunRunning},
			{ID: "run-1", Status: types.RunCompleted},
		},
	}
	reconciler := newRunReconciler(source, "run-1")
	defer reconciler.Close()

	first, err := reconciler.Next(context.Background())
	if err != nil || first.Status != types.RunRunning {
		t.Fatalf("initial Next = %#v, %v", first, err)
	}
	events <- ipc.Event{Type: ipc.EventRunUpdated, RunID: "run-1"}
	events <- ipc.Event{Type: ipc.EventRunUpdated, RunID: "run-1"}    // duplicate
	events <- ipc.Event{Type: ipc.EventStepCompleted, RunID: "run-1"} // delayed old transition
	terminal, err := reconciler.Next(context.Background())
	if err != nil || terminal.Status != types.RunCompleted {
		t.Fatalf("event Next = %#v, %v", terminal, err)
	}

	source.mu.Lock()
	defer source.mu.Unlock()
	if got := strings.Join(source.operations, ","); got != "subscribe,reconcile,reconcile" {
		t.Fatalf("operations = %s, want subscribe-first and one coalesced event reconciliation", got)
	}
}

func TestDriveRunDetectsTerminalStateAfterReconnect(t *testing.T) {
	firstEvents := make(chan ipc.Event)
	close(firstEvents)
	source := &scriptedRunStateSource{
		subscriptions: []scriptedSubscription{{events: firstEvents}, {events: make(chan ipc.Event)}},
		runs: []*ipc.RunInfo{
			{ID: "run-1", Status: types.RunRunning},
			{ID: "run-1", Status: types.RunCompleted},
		},
	}
	reconciler := newRunReconciler(source, "run-1")
	defer reconciler.Close()

	run, ciReady, err := driveRunWithReconciler(context.Background(), io.Discard, nil, reconciler, "run-1", false)
	if err != nil {
		t.Fatal(err)
	}
	if ciReady || run == nil || run.Status != types.RunCompleted {
		t.Fatalf("drive result = %#v, ciReady=%v; want completed terminal run", run, ciReady)
	}
}

func TestRunReconciler_ReconnectsBeforeReconcilingDisconnectedTransition(t *testing.T) {
	firstEvents := make(chan ipc.Event)
	secondEvents := make(chan ipc.Event)
	source := &scriptedRunStateSource{
		subscriptions: []scriptedSubscription{{events: firstEvents}, {events: secondEvents}},
		runs: []*ipc.RunInfo{
			{ID: "run-1", Status: types.RunRunning},
			{ID: "run-1", Status: types.RunFailed},
		},
	}
	reconciler := newRunReconciler(source, "run-1")
	defer reconciler.Close()
	if _, err := reconciler.Next(context.Background()); err != nil {
		t.Fatal(err)
	}
	close(firstEvents)

	run, err := reconciler.Next(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != types.RunFailed {
		t.Fatalf("status after reconnect = %s, want failed", run.Status)
	}
	source.mu.Lock()
	defer source.mu.Unlock()
	if got := strings.Join(source.operations, ","); got != "subscribe,reconcile,subscribe,reconcile" {
		t.Fatalf("operations = %s, want reconnect before reconciliation", got)
	}
}

func TestRunReconciler_LogWakeupDoesNotSpendDatabaseRequest(t *testing.T) {
	events := make(chan ipc.Event, 1)
	events <- ipc.Event{Type: ipc.EventLogChunk, RunID: "run-1"}
	source := &scriptedRunStateSource{
		subscriptions: []scriptedSubscription{{events: events}},
		runs:          []*ipc.RunInfo{{ID: "run-1", Status: types.RunRunning}},
	}
	reconciler := newRunReconciler(source, "run-1")
	defer reconciler.Close()
	if _, err := reconciler.Next(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := reconciler.Next(context.Background()); err != nil {
		t.Fatal(err)
	}

	source.mu.Lock()
	defer source.mu.Unlock()
	if got := strings.Join(source.operations, ","); got != "subscribe,reconcile" {
		t.Fatalf("log wakeup operations = %s, want no second database reconciliation", got)
	}
}

func TestRunReconciler_HeartbeatRecoversMissedTerminalEvent(t *testing.T) {
	events := make(chan ipc.Event)
	source := &scriptedRunStateSource{
		subscriptions: []scriptedSubscription{{events: events}},
		runs: []*ipc.RunInfo{
			{ID: "run-1", Status: types.RunRunning},
			{ID: "run-1", Status: types.RunCompleted},
		},
	}
	reconciler := newRunReconciler(source, "run-1")
	reconciler.heartbeatInterval = 10 * time.Millisecond
	defer reconciler.Close()
	if _, err := reconciler.Next(context.Background()); err != nil {
		t.Fatal(err)
	}

	started := time.Now()
	run, err := reconciler.Next(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != types.RunCompleted {
		t.Fatalf("heartbeat status = %s, want completed", run.Status)
	}
	if elapsed := time.Since(started); elapsed < reconciler.heartbeatInterval {
		t.Fatalf("heartbeat reconciled too early after %v", elapsed)
	}
}

func TestRunReconciler_ReconnectAndReconcileFailuresStayVisible(t *testing.T) {
	t.Run("reconnect failure", func(t *testing.T) {
		events := make(chan ipc.Event)
		source := &scriptedRunStateSource{
			subscriptions: []scriptedSubscription{
				{events: events},
				{err: errors.New("socket unavailable")},
				{err: errors.New("socket unavailable")},
			},
			runs: []*ipc.RunInfo{{ID: "run-1", Status: types.RunRunning}},
		}
		reconciler := newRunReconciler(source, "run-1")
		reconciler.reconnectInterval = time.Millisecond
		reconciler.reconnectTimeout = 3 * time.Millisecond
		defer reconciler.Close()
		if _, err := reconciler.Next(context.Background()); err != nil {
			t.Fatal(err)
		}
		close(events)
		_, err := reconciler.Next(context.Background())
		if err == nil || !strings.Contains(err.Error(), "socket unavailable") {
			t.Fatalf("reconnect error = %v, want actionable socket failure", err)
		}
	})

	t.Run("reconcile failure", func(t *testing.T) {
		source := &scriptedRunStateSource{
			subscriptions: []scriptedSubscription{{events: make(chan ipc.Event)}},
			reconcileErr:  errors.New("database unavailable"),
		}
		reconciler := newRunReconciler(source, "run-1")
		defer reconciler.Close()
		_, err := reconciler.Next(context.Background())
		if err == nil || !strings.Contains(err.Error(), "database unavailable") {
			t.Fatalf("reconcile error = %v, want actionable database failure", err)
		}
	})
}

type scriptedSubscription struct {
	events <-chan ipc.Event
	err    error
}

type scriptedRunStateSource struct {
	mu            sync.Mutex
	operations    []string
	subscriptions []scriptedSubscription
	runs          []*ipc.RunInfo
	reconcileErr  error
}

func (s *scriptedRunStateSource) Subscribe(context.Context, string) (<-chan ipc.Event, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.operations = append(s.operations, "subscribe")
	if len(s.subscriptions) == 0 {
		return nil, nil, errors.New("no scripted subscription")
	}
	next := s.subscriptions[0]
	if len(s.subscriptions) > 1 {
		s.subscriptions = s.subscriptions[1:]
	}
	if next.err != nil {
		return nil, nil, next.err
	}
	return next.events, func() {}, nil
}

func (s *scriptedRunStateSource) Reconcile(context.Context, string) (*ipc.RunInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.operations = append(s.operations, "reconcile")
	if s.reconcileErr != nil {
		return nil, s.reconcileErr
	}
	if len(s.runs) == 0 {
		return nil, nil
	}
	next := s.runs[0]
	if len(s.runs) > 1 {
		s.runs = s.runs[1:]
	}
	return next, nil
}

func TestCIReadyToMerge(t *testing.T) {
	tests := []struct {
		name     string
		rv       runView
		ciReady  bool
		wantStop bool
	}{
		{
			name:     "ci running and checks passed",
			rv:       ciRunView(types.StepStatusRunning),
			ciReady:  true,
			wantStop: true,
		},
		{
			name:     "ci running but checks not passed yet",
			rv:       ciRunView(types.StepStatusRunning),
			wantStop: false,
		},
		{
			name:     "checks passed but ci step already completed",
			rv:       ciRunView(types.StepStatusCompleted),
			wantStop: false,
		},
		{
			name:     "no ci step in run",
			rv:       runView{Status: string(types.RunRunning), Steps: []stepView{{Name: string(types.StepPR), Status: string(types.StepStatusCompleted)}}},
			wantStop: false,
		},
		{
			name:     "declared no_ci with zero checks is ready",
			rv:       ciRunView(types.StepStatusRunning),
			ciReady:  true,
			wantStop: true,
		},
		{
			name:     "ready-looking agent output is ignored without persisted readiness",
			rv:       ciRunView(types.StepStatusRunning),
			wantStop: false,
		},
		{
			name:     "PR 607 generic empty checks never ready",
			rv:       ciRunView(types.StepStatusRunning),
			wantStop: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.rv.CIReady = tt.ciReady
			if got := ciReadyToMerge(tt.rv); got != tt.wantStop {
				t.Errorf("ciReadyToMerge() = %v, want %v", got, tt.wantStop)
			}
		})
	}
}

func TestDriveRun_YesLeavesRefusalGatesAwaitingResponse(t *testing.T) {
	socketPath := filepath.Join(makeSocketSafeTempDir(t), "refusal.sock")
	srv := ipc.NewServer()
	var responses atomic.Int32
	srv.Handle(ipc.MethodRespond, func(_ context.Context, _ json.RawMessage) (interface{}, error) {
		responses.Add(1)
		return nil, errors.New("unexpected automatic response to a refusal gate")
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
	for time.Now().Before(deadline) {
		var err error
		client, err = ipc.Dial(socketPath)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if client == nil {
		t.Fatal("IPC server did not become ready")
	}
	defer client.Close()

	protectedPath := pipeline.ProtectedPathOutcome(&pipeline.ProtectedPathError{Path: "package.lock", Rule: "*.lock"}).Findings
	unvalidatedWork := findingsJSON(t, []types.Finding{
		{ID: types.FindingIDTestAgentTimeout, Severity: "warning", Action: types.ActionAskUser, Description: "budget cut"},
		{ID: types.FindingIDTestAgentUnvalidatedWork, Severity: "error", Action: types.ActionAskUser, Description: "uncommitted changes to fix_test.go"},
	}, "Test agent exceeded its invocation budget")
	for _, refusal := range []struct {
		step     types.StepName
		findings string
		awaiting string
		want     string
	}{
		{types.StepCI, protectedPath, "1 awaiting", "package.lock"},
		{types.StepTest, unvalidatedWork, "2 awaiting", "fix_test.go"},
		{types.StepReview, `{"findings":[{"id":"review-fix-rounds-exhausted","severity":"warning","action":"ask-user","description":"Review used 1/1 fix rounds"}]}`, "1 awaiting", "Review used 1/1 fix rounds"},
	} {
		for _, status := range []types.StepStatus{types.StepStatusAwaitingApproval, types.StepStatusFixReview} {
			t.Run(string(refusal.step)+"/"+string(status), func(t *testing.T) {
				parked := &ipc.RunInfo{
					ID: "run-1", Status: types.RunRunning,
					Steps: []ipc.StepResultInfo{{StepName: refusal.step, Status: status, FindingsJSON: &refusal.findings}},
				}
				source := &scriptedRunStateSource{
					subscriptions: []scriptedSubscription{{events: make(chan ipc.Event)}},
					runs:          []*ipc.RunInfo{parked},
				}
				reconciler := newRunReconciler(source, parked.ID)
				defer reconciler.Close()
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				var progress bytes.Buffer
				run, ciReady, err := driveRunWithReconciler(ctx, &progress, client, reconciler, parked.ID, true)
				if err != nil || run != parked || ciReady || responses.Load() != 0 {
					t.Fatalf("--yes resolved a refusal gate: run=%+v ciReady=%v responses=%d err=%v", run, ciReady, responses.Load(), err)
				}
				if !strings.Contains(progress.String(), "explicit response") {
					t.Fatalf("missing explicit-response guidance: %s", progress.String())
				}
				var output bytes.Buffer
				cmd := &cobra.Command{}
				cmd.SetOut(&output)
				if err := renderDriveResult(cmd, run, ciReady); err != nil {
					t.Fatal(err)
				}
				for _, want := range []string{"gate:", refusal.awaiting, refusal.want, string(status)} {
					if !strings.Contains(output.String(), want) {
						t.Errorf("parked output missing %q: %s", want, output.String())
					}
				}
				t.Logf("AXI output with --yes (automatic IPC responses: %d):\n%s%s", responses.Load(), progress.String(), output.String())
			})
		}
	}
}

// TestDriveRun_YesParksWhenErrorsRemainAfterFix drives --yes through its one fix
// round. The second read repeats the original gate, as a delayed event does:
// --yes must wait it out rather than report the pre-fix errors as the result.
func TestDriveRun_YesParksWhenErrorsRemainAfterFix(t *testing.T) {
	const (
		errorFindings   = `{"findings":[{"id":"review-1","severity":"error","description":"data loss","action":"ask-user"}],"summary":"1 error"}`
		warningFindings = `{"findings":[{"id":"review-2","severity":"warning","description":"naming","action":"ask-user"}],"summary":"1 warning"}`
	)
	reviewRun := func(status types.StepStatus, findings string) *ipc.RunInfo {
		return &ipc.RunInfo{ID: "run-1", Status: types.RunRunning, Steps: []ipc.StepResultInfo{
			{StepName: types.StepReview, Status: status, FindingsJSON: &findings},
		}}
	}
	for _, tt := range []struct {
		name        string
		status      types.StepStatus // the gate after the fix
		afterFix    string
		wantActions []types.ApprovalAction
		wantParked  bool
	}{
		{"error stays parked", types.StepStatusFixReview, errorFindings, []types.ApprovalAction{types.ActionFix}, true},
		{"error after a validation restart stays parked", types.StepStatusAwaitingApproval, errorFindings, []types.ApprovalAction{types.ActionFix}, true},
		{"warning is accepted", types.StepStatusFixReview, warningFindings, []types.ApprovalAction{types.ActionFix, types.ActionApprove}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			socketPath := filepath.Join(makeSocketSafeTempDir(t), "fix.sock")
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
			for deadline := time.Now().Add(5 * time.Second); client == nil && time.Now().Before(deadline); {
				var err error
				if client, err = ipc.Dial(socketPath); err != nil {
					client = nil
					time.Sleep(10 * time.Millisecond)
				}
			}
			if client == nil {
				t.Fatal("IPC server did not become ready")
			}
			defer client.Close()

			afterFix := reviewRun(tt.status, tt.afterFix)
			completed := &ipc.RunInfo{ID: "run-1", Status: types.RunCompleted}
			source := &scriptedRunStateSource{
				subscriptions: []scriptedSubscription{{events: make(chan ipc.Event)}},
				runs: []*ipc.RunInfo{
					reviewRun(types.StepStatusAwaitingApproval, errorFindings),
					reviewRun(types.StepStatusAwaitingApproval, errorFindings),
					reviewRun(types.StepStatusFixing, errorFindings),
					afterFix,
					completed,
				},
			}
			reconciler := newRunReconciler(source, "run-1")
			reconciler.heartbeatInterval = time.Millisecond
			defer reconciler.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var progress bytes.Buffer
			run, _, err := driveRunWithReconciler(ctx, &progress, client, reconciler, "run-1", true)
			if err != nil {
				t.Fatal(err)
			}
			want := completed
			if tt.wantParked {
				want = afterFix
			}
			if run != want {
				t.Fatalf("returned run = %+v, want %+v", run, want)
			}
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(actions, tt.wantActions) {
				t.Fatalf("automatic responses = %v, want %v", actions, tt.wantActions)
			}
			if got := strings.Contains(progress.String(), "error findings remain after a fix round"); got != tt.wantParked {
				t.Fatalf("parked notice shown = %v, want %v: %s", got, tt.wantParked, progress.String())
			}
		})
	}
}

// TestDriveRun_YesReattachedAfterFixRounds starts a fresh --yes driver at an
// ordinary gate a validation restart re-parked. Only the snapshot's round counts
// tell it that somebody already requested this step's fix.
func TestDriveRun_YesReattachedAfterFixRounds(t *testing.T) {
	for _, tt := range []struct {
		name                 string
		severity             string
		fixRounds, autoFixes int
		wantActions          []types.ApprovalAction // empty: the gate stays parked
	}{
		{"error after a requested fix stays parked", types.FindingSeverityError, 2, 1, nil},
		{"error after only automatic fixes gets its one fix", types.FindingSeverityError, 2, 2, []types.ApprovalAction{types.ActionFix}},
		{"warning after a requested fix is still fixed", types.FindingSeverityWarning, 2, 1, []types.ApprovalAction{types.ActionFix}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			socketPath := filepath.Join(makeSocketSafeTempDir(t), "reattach.sock")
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
			for deadline := time.Now().Add(5 * time.Second); client == nil && time.Now().Before(deadline); {
				var err error
				if client, err = ipc.Dial(socketPath); err != nil {
					client = nil
					time.Sleep(10 * time.Millisecond)
				}
			}
			if client == nil {
				t.Fatal("IPC server did not become ready")
			}
			defer client.Close()

			findings := `{"findings":[{"id":"ci-1","severity":"` + tt.severity + `","description":"build","action":"auto-fix","category":"ci-check","check":"build"}]}`
			parked := &ipc.RunInfo{ID: "run-1", Status: types.RunRunning, Steps: []ipc.StepResultInfo{{
				StepName: types.StepCI, Status: types.StepStatusAwaitingApproval, FindingsJSON: &findings,
				RoundCount: 4, FixRoundCount: tt.fixRounds, AutoFixRoundCount: tt.autoFixes,
			}}}
			completed := &ipc.RunInfo{ID: "run-1", Status: types.RunCompleted}
			source := &scriptedRunStateSource{
				subscriptions: []scriptedSubscription{{events: make(chan ipc.Event)}},
				runs:          []*ipc.RunInfo{parked, completed},
			}
			reconciler := newRunReconciler(source, "run-1")
			reconciler.heartbeatInterval = time.Millisecond
			defer reconciler.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			run, _, err := driveRunWithReconciler(ctx, io.Discard, client, reconciler, "run-1", true)
			if err != nil {
				t.Fatal(err)
			}
			want := completed
			if len(tt.wantActions) == 0 {
				want = parked
			}
			if run != want {
				t.Fatalf("returned run = %+v, want %+v", run, want)
			}
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(actions, tt.wantActions) {
				t.Fatalf("automatic responses = %v, want %v", actions, tt.wantActions)
			}
		})
	}
}

func TestGateResolution(t *testing.T) {
	tests := []struct {
		name         string
		gate         stepView
		alreadyFixed bool
		wantAction   types.ApprovalAction
		wantIDs      []string
	}{
		{
			name: "actionable findings are fixed with every finding selected",
			gate: stepView{
				Name:         "review",
				Status:       string(types.StepStatusAwaitingApproval),
				FindingsJSON: `{"findings":[{"id":"review-1","severity":"warning","description":"design choice","action":"ask-user"},{"id":"review-2","severity":"info","description":"fyi","action":"no-op"}],"summary":"2"}`,
			},
			wantAction: types.ActionFix,
			wantIDs:    []string{"review-1", "review-2"},
		},
		{
			name: "only non-actionable findings are approved",
			gate: stepView{
				Name:         "test",
				Status:       string(types.StepStatusAwaitingApproval),
				FindingsJSON: `{"findings":[{"id":"test-1","severity":"info","description":"fyi","action":"no-op"}],"summary":"1"}`,
			},
			wantAction: types.ActionApprove,
		},
		{
			name: "no findings are approved",
			gate: stepView{
				Name:         "push",
				Status:       string(types.StepStatusAwaitingApproval),
				FindingsJSON: ``,
			},
			wantAction: types.ActionApprove,
		},
		{
			name: "already fixed step is approved (no fix loop)",
			gate: stepView{
				Name:         "review",
				Status:       string(types.StepStatusFixReview),
				FindingsJSON: `{"findings":[{"id":"review-1","severity":"warning","description":"still here","action":"ask-user"}],"summary":"1"}`,
			},
			alreadyFixed: true,
			wantAction:   types.ActionApprove,
		},
		{
			name: "reattached fix review is approved without in-memory fix state",
			gate: stepView{
				Name:         "review",
				Status:       string(types.StepStatusFixReview),
				FindingsJSON: `{"findings":[{"id":"review-1","severity":"warning","description":"still here","action":"ask-user"}],"summary":"1"}`,
			},
			wantAction: types.ActionApprove,
		},
		{
			name: "actionable findings without ids are approved rather than fixing nothing",
			gate: stepView{
				Name:         "review",
				Status:       string(types.StepStatusAwaitingApproval),
				FindingsJSON: `{"findings":[{"severity":"warning","description":"no id","action":"ask-user"}],"summary":"1"}`,
			},
			wantAction: types.ActionApprove,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			action, ids, _ := gateResolution(tt.gate, tt.alreadyFixed)
			t.Logf("auto-resolution action=%s finding_ids=%v", action, ids)
			if action != tt.wantAction {
				t.Fatalf("action = %s, want %s", action, tt.wantAction)
			}
			if len(ids) != len(tt.wantIDs) {
				t.Fatalf("ids = %v, want %v", ids, tt.wantIDs)
			}
			for i := range ids {
				if ids[i] != tt.wantIDs[i] {
					t.Fatalf("ids = %v, want %v", ids, tt.wantIDs)
				}
			}
		})
	}
}

func TestRenderDriveResult_ChecksPassed(t *testing.T) {
	run := &ipc.RunInfo{
		ID:      "run-1",
		Branch:  "feature/x",
		Status:  types.RunRunning, // not terminal: daemon keeps monitoring until merge
		HeadSHA: "abcdef1234567890",
		PRURL:   strptr("https://github.com/user/repo/pull/42"),
		Steps: []ipc.StepResultInfo{
			{StepName: types.StepCI, Status: types.StepStatusRunning},
		},
	}

	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)

	if err := renderDriveResult(cmd, run, true); err != nil {
		t.Fatalf("checks-passed must exit 0, got error: %v", err)
	}

	got := out.String()
	for _, want := range []string{
		"outcome: checks-passed",
		"CI checks passed",
		"https://github.com/user/repo/pull/42",
		"merge",
		"Summarize this pipeline run for the user",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("checks-passed output missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "outcome: passed\n") {
		t.Errorf("checks-passed must not report a terminal passed outcome:\n%s", got)
	}
	if strings.Contains(got, "declares no CI") {
		t.Errorf("all-green path must not claim no_ci declaration:\n%s", got)
	}
	// No fixes were applied, so neither the fixes table nor the
	// acknowledge-your-misses instruction should appear.
	for _, reject := range []string{"fixes[", "acknowledge"} {
		if strings.Contains(got, reject) {
			t.Errorf("checks-passed output without fixes must not contain %q:\n%s", reject, got)
		}
	}
}

func TestRenderDriveResult_DeclaredNoCIChecksPassed(t *testing.T) {
	run := &ipc.RunInfo{
		ID:          "run-1",
		Branch:      "feature/x",
		Status:      types.RunRunning,
		HeadSHA:     "abcdef1234567890",
		PRURL:       strptr("https://github.com/user/repo/pull/42"),
		CIReadyNoCI: true,
		Steps: []ipc.StepResultInfo{
			{StepName: types.StepCI, Status: types.StepStatusRunning},
		},
	}

	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)

	// PR 607-shaped empty generic marker is not an authoritative readiness state.
	pr607Logs := []string{
		"monitoring CI for PR #607 (timeout: 4h0m0s)...",
		"mergeable state still pending: PENDING",
		"mergeable state still pending: PENDING",
		"no CI checks reported - still monitoring until merged or closed",
	}
	if cimonitor.ChecksPassed(pr607Logs) || ciReadyToMerge(runViewFromIPC(run)) {
		t.Fatal("PR 607 empty-checks sequence must not be agent-facing ready")
	}

	run.CIReady = true
	if err := renderDriveResult(cmd, run, true); err != nil {
		t.Fatalf("declared no_ci checks-passed must exit 0, got error: %v", err)
	}
	got := out.String()
	for _, want := range []string{
		"outcome: checks-passed",
		"declares no CI",
		"no_ci: true",
		"https://github.com/user/repo/pull/42",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("declared no_ci output missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "CI checks passed - the PR is ready") {
		t.Errorf("declared no_ci path must not silently equate empty results with green:\n%s", got)
	}
}

func TestRenderDriveResult_ChecksPassedWithFixes(t *testing.T) {
	run := &ipc.RunInfo{
		ID:      "run-1",
		Branch:  "feature/x",
		Status:  types.RunRunning,
		HeadSHA: "abcdef1234567890",
		PRURL:   strptr("https://github.com/user/repo/pull/42"),
		Steps: []ipc.StepResultInfo{
			{StepName: types.StepReview, Status: types.StepStatusCompleted, FixSummaries: []string{"handle nil pointer in executor"}},
			{StepName: types.StepTest, Status: types.StepStatusCompleted, FixSummaries: []string{""}},
			{StepName: types.StepCI, Status: types.StepStatusRunning},
		},
	}

	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)

	if err := renderDriveResult(cmd, run, true); err != nil {
		t.Fatalf("checks-passed must exit 0, got error: %v", err)
	}

	got := out.String()
	for _, want := range []string{
		"outcome: checks-passed",
		"fixes[2]{step,summary}:",
		"review,handle nil pointer in executor",
		"test,fix attempted (no result recorded)",
		"Summarize this pipeline run for the user",
		"acknowledge the misses and list each fix so the user can review them",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("checks-passed output missing %q in:\n%s", want, got)
		}
	}
}

func TestRenderDriveResult_TerminalPassedUnaffected(t *testing.T) {
	run := &ipc.RunInfo{
		ID:     "run-1",
		Branch: "feature/x",
		Status: types.RunCompleted,
		Steps:  []ipc.StepResultInfo{{StepName: types.StepCI, Status: types.StepStatusCompleted}},
	}
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)

	if err := renderDriveResult(cmd, run, false); err != nil {
		t.Fatalf("terminal passed must exit 0, got error: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "outcome: passed") {
		t.Errorf("expected terminal passed outcome, got:\n%s", got)
	}
	if !strings.Contains(got, "Summarize this pipeline run for the user") {
		t.Errorf("terminal passed output missing the summarize instruction:\n%s", got)
	}
}

func TestRenderDriveResult_TerminalPassedWithFixes(t *testing.T) {
	run := &ipc.RunInfo{
		ID:     "run-1",
		Branch: "feature/x",
		Status: types.RunCompleted,
		Steps: []ipc.StepResultInfo{
			{StepName: types.StepLint, Status: types.StepStatusCompleted, FixSummaries: []string{"remove unused import"}},
			{StepName: types.StepCI, Status: types.StepStatusCompleted},
		},
	}
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)

	if err := renderDriveResult(cmd, run, false); err != nil {
		t.Fatalf("terminal passed must exit 0, got error: %v", err)
	}
	got := out.String()
	for _, want := range []string{
		"outcome: passed",
		"fixes[1]{step,summary}:",
		"lint,remove unused import",
		"acknowledge the misses and list each fix so the user can review them",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("terminal passed output missing %q in:\n%s", want, got)
		}
	}
}

func TestRenderDriveResult_NoChangeFixRoundIsNotReportedAsAFix(t *testing.T) {
	run := &ipc.RunInfo{
		ID:     "run-1",
		Branch: "feature/x",
		Status: types.RunCompleted,
		Steps: []ipc.StepResultInfo{
			{StepName: types.StepTest, Status: types.StepStatusCompleted, FixSummaries: []string{"no changes applied"}},
			{StepName: types.StepCI, Status: types.StepStatusCompleted},
		},
	}
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)

	if err := renderDriveResult(cmd, run, false); err != nil {
		t.Fatalf("terminal passed must exit 0, got error: %v", err)
	}
	got := out.String()
	for _, unwanted := range []string{"fixes[", "acknowledge the misses"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("a round that changed nothing must not be reported as a fix, found %q in:\n%s", unwanted, got)
		}
	}
}

func TestRenderDriveResult_FailedHasNoSummarizeInstruction(t *testing.T) {
	run := &ipc.RunInfo{
		ID:     "run-1",
		Branch: "feature/x",
		Status: types.RunFailed,
		Steps: []ipc.StepResultInfo{
			{StepName: types.StepTest, Status: types.StepStatusFailed, FixSummaries: []string{"partial fix"}},
		},
	}
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)

	err := renderDriveResult(cmd, run, false)
	if err == nil {
		t.Fatal("failed outcome must exit non-zero")
	}
	got := out.String()
	if strings.Contains(got, "Summarize this pipeline run for the user") {
		t.Errorf("failed outcome must not carry the success summary instruction:\n%s", got)
	}
}

// A stream gap is state-bearing for the reconciler: it forces exactly one
// authoritative read, which is how a transition the daemon had to coalesce
// away reaches AXI. Subscribe-first behaviour and the single-read budget are
// unchanged.
func TestRunReconciler_StreamGapForcesOneAuthoritativeRead(t *testing.T) {
	events := make(chan ipc.Event, 4)
	source := &scriptedRunStateSource{
		subscriptions: []scriptedSubscription{{events: events}},
		runs: []*ipc.RunInfo{
			{ID: "run-1", Status: types.RunRunning, StateRev: 3},
			{ID: "run-1", Status: types.RunCompleted, StateRev: 71},
		},
	}
	reconciler := newRunReconciler(source, "run-1")
	defer reconciler.Close()
	// Disable the slow lost-event backstop so only the gap can wake the
	// reconciler; otherwise the heartbeat would mask a missing gap route.
	reconciler.heartbeatInterval = time.Hour

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	first, err := reconciler.Next(ctx)
	if err != nil || first.Status != types.RunRunning {
		t.Fatalf("initial Next = %#v, %v", first, err)
	}
	events <- ipc.Event{Type: ipc.EventStreamGap, RunID: "run-1", StateRev: 71}
	after, err := reconciler.Next(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != types.RunCompleted {
		t.Fatalf("post-gap status = %q, want the authoritative terminal state", after.Status)
	}
	source.mu.Lock()
	defer source.mu.Unlock()
	if got := strings.Join(source.operations, ","); got != "subscribe,reconcile,reconcile" {
		t.Fatalf("operations = %s, want exactly one extra reconciliation for the gap", got)
	}
}

// An event type this build does not recognise must be treated as state-bearing
// rather than ignored, so a future producer cannot strand a consumer.
func TestRunReconciler_UnknownEventTypeIsTreatedAsStateBearing(t *testing.T) {
	events := make(chan ipc.Event, 2)
	source := &scriptedRunStateSource{
		subscriptions: []scriptedSubscription{{events: events}},
		runs: []*ipc.RunInfo{
			{ID: "run-1", Status: types.RunRunning},
			{ID: "run-1", Status: types.RunCompleted},
		},
	}
	reconciler := newRunReconciler(source, "run-1")
	defer reconciler.Close()
	reconciler.heartbeatInterval = time.Hour

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := reconciler.Next(ctx); err != nil {
		t.Fatal(err)
	}
	events <- ipc.Event{Type: ipc.EventType("some_future_event"), RunID: "run-1"}
	after, err := reconciler.Next(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != types.RunCompleted {
		t.Fatalf("status after unknown event = %q, want a reconciliation", after.Status)
	}
}

// TestDriveRun_YesLeavesAnOpenReviewQuestionAwaitingAnAnswer is the regression
// for the hole --yes used to open in the review conversation.
//
// An open question is an ask-user warning on the ordinary findings channel, so
// HasActionableFindings counted it and gateResolution selected its id like any
// other finding and returned ActionFix. The fixer was then handed "Review
// question awaiting an answer: ..." as work, guessed an answer and edited code;
// the rereview re-emitted the still-open question and the second gate was
// approved as already-fixed. The stated property that no verdict can release a
// gate with questions open held only for the explicit answer path.
//
// Asserting zero IPC responses is the whole point: any response at all - fix or
// approve - is the bug, because a question is resolved by an answer.
func TestDriveRun_YesLeavesAnOpenReviewQuestionAwaitingAnAnswer(t *testing.T) {
	socketPath := filepath.Join(makeSocketSafeTempDir(t), "review-question.sock")
	srv := ipc.NewServer()
	var responses atomic.Int32
	srv.Handle(ipc.MethodRespond, func(_ context.Context, _ json.RawMessage) (interface{}, error) {
		responses.Add(1)
		return nil, errors.New("unexpected automatic response to an open review question")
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
	for time.Now().Before(deadline) {
		var err error
		client, err = ipc.Dial(socketPath)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if client == nil {
		t.Fatal("IPC server did not become ready")
	}
	defer client.Close()

	// One open question beside an ordinary auto-fixable finding, which is the
	// mixed gate the reviewer actually produces: the presence of other
	// actionable work must not let --yes resolve the question with it.
	findings := `{"findings":[` +
		`{"id":"question-q1","severity":"warning","description":"Review question awaiting an answer: keep the legacy route?","action":"ask-user","category":"review-question"},` +
		`{"id":"f1","severity":"warning","description":"ordinary finding","action":"auto-fix"}` +
		`],"summary":"one open question"}`
	for _, status := range []types.StepStatus{types.StepStatusAwaitingApproval, types.StepStatusFixReview} {
		t.Run(string(status), func(t *testing.T) {
			parked := &ipc.RunInfo{
				ID: "run-1", Status: types.RunRunning,
				Steps: []ipc.StepResultInfo{{StepName: types.StepReview, Status: status, FindingsJSON: &findings}},
			}
			source := &scriptedRunStateSource{
				subscriptions: []scriptedSubscription{{events: make(chan ipc.Event)}},
				runs:          []*ipc.RunInfo{parked},
			}
			reconciler := newRunReconciler(source, parked.ID)
			defer reconciler.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var progress bytes.Buffer
			run, ciReady, err := driveRunWithReconciler(ctx, &progress, client, reconciler, parked.ID, true)
			if err != nil || run != parked || ciReady || responses.Load() != 0 {
				t.Fatalf("--yes resolved a gate with an open review question: run=%+v ciReady=%v responses=%d err=%v", run, ciReady, responses.Load(), err)
			}
			// The operator has to be told what to do instead, or --yes just
			// looks like it hung.
			for _, want := range []string{"explicit answer", "axi answer"} {
				if !strings.Contains(progress.String(), want) {
					t.Fatalf("progress missing %q: %s", want, progress.String())
				}
			}
		})
	}
}

// A gate with no review question is unaffected: --yes still resolves ordinary
// ask-user findings as standing consent, which is what it is for.
func TestDriveRun_YesStillResolvesAGateWithoutAReviewQuestion(t *testing.T) {
	findings := `{"findings":[{"id":"f1","severity":"warning","description":"ordinary finding","action":"ask-user"}],"summary":"one issue"}`
	parsed, err := types.ParseFindingsJSON(findings)
	if err != nil {
		t.Fatal(err)
	}
	if types.HasReviewQuestion(parsed) {
		t.Fatal("an ordinary ask-user finding was mistaken for a review question")
	}
	// The ID prefix alone must never trigger the carve-out; only the category.
	prefixed := `{"findings":[{"id":"question-q1","severity":"warning","description":"agent named it that way","action":"ask-user"}],"summary":"one issue"}`
	parsed, err = types.ParseFindingsJSON(prefixed)
	if err != nil {
		t.Fatal(err)
	}
	if types.HasReviewQuestion(parsed) {
		t.Fatal("a finding was treated as a review question on its ID prefix alone")
	}
}

// TestDriveRun_YesLeavesAnUnreadableQuestionHistoryAwaitingAHuman covers the
// gate the review step parks when the reviewer's question history could not be
// read in full. That marker deliberately carries no review-question category -
// an answer is exactly what the daemon refuses for such a conversation - so the
// carve-out above does not reach it, and without its own predicate
// gateResolution selected its id, returned ActionFix, and handed the fixer
// "Decide this gate yourself" as work; the rereview re-emitted the identical
// marker and the fix_review gate was then approved as already-fixed, so the
// possibly-dropped major question reached nobody.
func TestDriveRun_YesLeavesAnUnreadableQuestionHistoryAwaitingAHuman(t *testing.T) {
	socketPath := filepath.Join(makeSocketSafeTempDir(t), "unreadable-history.sock")
	srv := ipc.NewServer()
	var responses atomic.Int32
	srv.Handle(ipc.MethodRespond, func(_ context.Context, _ json.RawMessage) (interface{}, error) {
		responses.Add(1)
		return nil, errors.New("unexpected automatic response to an unreadable question history")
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
	for time.Now().Before(deadline) {
		var err error
		client, err = ipc.Dial(socketPath)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if client == nil {
		t.Fatal("IPC server did not become ready")
	}
	defer client.Close()

	findings := `{"findings":[` +
		`{"id":"review-questions-unreadable","severity":"warning","description":"The reviewer's question history could not be read in full. Decide this gate yourself.","action":"ask-user"},` +
		`{"id":"f1","severity":"warning","description":"ordinary finding","action":"auto-fix"}` +
		`],"summary":"unreadable question history"}`
	for _, status := range []types.StepStatus{types.StepStatusAwaitingApproval, types.StepStatusFixReview} {
		t.Run(string(status), func(t *testing.T) {
			parked := &ipc.RunInfo{
				ID: "run-1", Status: types.RunRunning,
				Steps: []ipc.StepResultInfo{{StepName: types.StepReview, Status: status, FindingsJSON: &findings}},
			}
			source := &scriptedRunStateSource{
				subscriptions: []scriptedSubscription{{events: make(chan ipc.Event)}},
				runs:          []*ipc.RunInfo{parked},
			}
			reconciler := newRunReconciler(source, parked.ID)
			defer reconciler.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var progress bytes.Buffer
			run, ciReady, err := driveRunWithReconciler(ctx, &progress, client, reconciler, parked.ID, true)
			if err != nil || run != parked || ciReady || responses.Load() != 0 {
				t.Fatalf("--yes resolved a gate parked on an unreadable question history: run=%+v ciReady=%v responses=%d err=%v", run, ciReady, responses.Load(), err)
			}
			// It must NOT be sold as an answer: the daemon refuses one here.
			if strings.Contains(progress.String(), "axi answer") {
				t.Fatalf("progress told the operator to answer a conversation the daemon refuses: %s", progress.String())
			}
			if !strings.Contains(progress.String(), "could not be read in full") {
				t.Fatalf("progress does not name the cause: %s", progress.String())
			}
		})
	}
}
