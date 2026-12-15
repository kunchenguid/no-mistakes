package steps

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/scm"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// parkedObserverEnvStep is reconcileEnvStep that also forwards the CI step's
// parked-gate PR observer with the fake CLI environment.
type parkedObserverEnvStep struct {
	reconcileEnvStep
	observed chan parkedObserverResult
}

type parkedObserverResult struct {
	observation pipeline.ParkedPRObservation
	err         error
}

func (s parkedObserverEnvStep) ObserveParkedGatePR(ctx *pipeline.StepContext) (pipeline.ParkedPRObservation, error) {
	ctx.Env = s.env
	observation, err := s.step.(pipeline.ParkedGatePRObserver).ObserveParkedGatePR(ctx)
	if s.observed != nil {
		select {
		case s.observed <- parkedObserverResult{observation, err}:
		case <-ctx.Ctx.Done():
		}
	}
	return observation, err
}

// parkingReviewStep stands in for a Review (or Test) pass that a CI conflict
// repair restarted: it parks at an ordinary approval gate that nobody answers.
// It implements neither ApprovalGateReconciler nor ApprovalGateResumer, which
// is exactly the shape issue #1914 left without any PR lifecycle check.
type parkingReviewStep struct{ name types.StepName }

func (s parkingReviewStep) Name() types.StepName { return s.name }
func (s parkingReviewStep) Execute(*pipeline.StepContext) (*pipeline.StepOutcome, error) {
	return &pipeline.StepOutcome{
		NeedsApproval: true,
		Findings:      `{"findings":[{"id":"review-1","severity":"warning","description":"needs a decision","action":"ask-user"}],"summary":"waiting"}`,
	}, nil
}

// TestParkedNonCIGateEndsWhenThePRBecomesTerminal is the #1914 regression: a
// run that already has a PR and parks at a gate of a step other than CI must
// end when the PR merges or closes outside the run, instead of staying running
// with pr_state=open forever.
func TestParkedNonCIGateEndsWhenThePRBecomesTerminal(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		state      string
		mergedHead func(runHead string) string
		wantStatus types.RunStatus
		wantError  string
		wantPR     string
	}{
		{name: "merged at the run head", state: "MERGED", mergedHead: func(h string) string { return h }, wantStatus: types.RunCompleted, wantPR: "merged"},
		{name: "merged at another head", state: "MERGED", mergedHead: func(string) string { return "0123456789abcdef0123456789abcdef01234567" }, wantStatus: types.RunCancelled, wantError: types.RunCancelReasonPRMergedUnvalidated, wantPR: "merged"},
		{name: "closed", state: "CLOSED", wantStatus: types.RunCancelled, wantError: types.RunCancelReasonPRClosed, wantPR: "closed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			database, p, run, repo, dir, statePath, env := setupCIGateReconcileTest(t)
			if tc.mergedHead != nil {
				env = withEnv(env, "FAKE_CLI_PR_HEAD_SHA", tc.mergedHead(run.HeadSHA))
			}
			exec := pipeline.NewExecutor(database, p, &config.Config{Agent: types.AgentClaude, CITimeout: 80 * time.Millisecond}, &mockAgent{name: "test"}, []pipeline.Step{
				reconcileEnvStep{step: &PRStep{}, env: env},
				parkingReviewStep{name: types.StepReview},
				parkedObserverEnvStep{reconcileEnvStep: reconcileEnvStep{step: &CIStep{pollIntervalOverride: 10 * time.Millisecond}, env: env}},
			}, nil)
			exec.SetGateReconcileTimings(20*time.Millisecond, 5*time.Second)

			done := make(chan error, 1)
			go func() { done <- exec.Execute(context.Background(), run, repo, dir) }()
			waitForStepNamed(t, database, run.ID, types.StepReview, types.StepStatusAwaitingApproval)
			if err := os.WriteFile(statePath, []byte(tc.state+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatalf("run parked at review did not end after the PR became %s", tc.state)
			}

			persisted, err := database.GetRun(run.ID)
			if err != nil {
				t.Fatal(err)
			}
			gotError := ""
			if persisted.Error != nil {
				gotError = *persisted.Error
			}
			gotPR := ""
			if persisted.PRState != nil {
				gotPR = *persisted.PRState
			}
			if persisted.Status != tc.wantStatus || gotError != tc.wantError || gotPR != tc.wantPR || persisted.AwaitingAgentSince != nil {
				t.Fatalf("run = status %s error %q pr_state %q awaiting %v, want status %s error %q pr_state %q", persisted.Status, gotError, gotPR, persisted.AwaitingAgentSince, tc.wantStatus, tc.wantError, tc.wantPR)
			}
			if persisted.TerminalHeadVerifiedAt == nil || persisted.HeadSHA != run.HeadSHA || persisted.ParkedMS <= 0 {
				t.Fatalf("terminal custody or parked duration missing: %+v", persisted)
			}
			steps, err := database.GetStepsByRun(run.ID)
			if err != nil {
				t.Fatal(err)
			}
			for _, step := range steps {
				if step.StepName != types.StepPR && step.Status != types.StepStatusSkipped {
					t.Fatalf("step %s = %s after the PR ended the run, want skipped", step.StepName, step.Status)
				}
			}
		})
	}
}

// TestParkedNonCIGateStaysParkedWhileThePRIsOpenOrUnreadable keeps the new
// check fail-closed: only a terminal PR observation may end a parked run.
func TestParkedNonCIGateStaysParkedWhileThePRIsOpenOrUnreadable(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"OPEN", "ERROR", "UNKNOWN"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			database, p, run, repo, dir, statePath, env := setupCIGateReconcileTest(t)
			observed := make(chan parkedObserverResult, 4)
			exec := pipeline.NewExecutor(database, p, &config.Config{Agent: types.AgentClaude, CITimeout: 80 * time.Millisecond}, &mockAgent{name: "test"}, []pipeline.Step{
				reconcileEnvStep{step: &PRStep{}, env: env},
				parkingReviewStep{name: types.StepReview},
				parkedObserverEnvStep{reconcileEnvStep: reconcileEnvStep{step: &CIStep{pollIntervalOverride: 10 * time.Millisecond}, env: env}, observed: observed},
			}, nil)
			exec.SetGateReconcileTimings(20*time.Millisecond, 5*time.Second)

			if err := os.WriteFile(statePath, []byte(state+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- exec.Execute(ctx, run, repo, dir) }()
			waitForStepNamed(t, database, run.ID, types.StepReview, types.StepStatusAwaitingApproval)
			deadline := time.NewTimer(5 * time.Second)
			defer deadline.Stop()
			for reads := 0; reads < 2; {
				select {
				case result := <-observed:
					matches := state == "ERROR" && result.err != nil && strings.Contains(result.err.Error(), "gh pr view: exit status 1") ||
						state == "UNKNOWN" && result.err != nil && strings.Contains(result.err.Error(), "UNKNOWN") ||
						state == "OPEN" && result.err == nil && result.observation.State == scm.PRStateOpen
					if matches {
						reads++
					}
				case <-deadline.C:
					t.Fatalf("observer did not finish reading PR state %s", state)
				}
			}

			persisted, err := database.GetRun(run.ID)
			if err != nil {
				t.Fatal(err)
			}
			if persisted.Status != types.RunRunning || persisted.AwaitingAgentSince == nil {
				t.Fatalf("PR state %s ended the parked run: status=%s awaiting=%v", state, persisted.Status, persisted.AwaitingAgentSince)
			}
			if err := exec.Respond(types.StepReview, types.ActionAbort, nil); err != nil {
				t.Fatal(err)
			}
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("abort did not finish the preserved gate")
			}
		})
	}
}

func waitForStepNamed(t *testing.T, database *db.DB, runID string, name types.StepName, status types.StepStatus) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		steps, err := database.GetStepsByRun(runID)
		if err == nil {
			for _, step := range steps {
				if step.StepName == name && step.Status == status {
					return
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("step %s did not reach %s", name, status)
}

func withEnv(env []string, key, value string) []string {
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if !strings.HasPrefix(entry, key+"=") {
			out = append(out, entry)
		}
	}
	return append(out, key+"="+value)
}
