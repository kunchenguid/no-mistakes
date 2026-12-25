package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

func TestInvocationFailureAgentMarksOnlyALiveInvocationsOwnError(t *testing.T) {
	providerErr := errors.New("claude exited with status 1: provider processing error")
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name   string
		ctx    context.Context
		err    error
		marked bool
	}{
		{name: "provider error", ctx: context.Background(), err: providerErr, marked: true},
		{name: "success", ctx: context.Background()},
		{name: "context already ended", ctx: cancelled, err: providerErr},
		{name: "cancellation", ctx: context.Background(), err: fmt.Errorf("run: %w", context.Canceled)},
		{name: "deadline", ctx: context.Background(), err: fmt.Errorf("run: %w", context.DeadlineExceeded)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inner := &fallbackUsageAgent{name: "inner", err: tc.err}
			_, err := (&invocationFailureAgent{inner: inner}).Run(tc.ctx, agent.RunOpts{})
			if got := errors.Is(err, ErrAgentInvocationFailed); got != tc.marked {
				t.Fatalf("marked = %v, want %v (err=%v)", got, tc.marked, err)
			}
			if tc.err != nil && (err == nil || err.Error() != tc.err.Error()) {
				t.Fatalf("error text changed: got %v, want %v", err, tc.err)
			}
		})
	}
}

func TestExecutor_RecordsAnAgentInvocationFailureAsTheStepsCause(t *testing.T) {
	providerErr := errors.New("codex exited with status 1: usage limit reached")
	callAgent := func(sctx *StepContext) (*StepOutcome, error) {
		if _, err := sctx.Agent.Run(sctx.Ctx, agent.RunOpts{Prompt: "review"}); err != nil {
			return nil, fmt.Errorf("review agent: %w", err)
		}
		return &StepOutcome{}, nil
	}
	hang := func(ctx context.Context, _ agent.RunOpts) (*agent.Result, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	for _, tc := range []struct {
		name  string
		agent agent.Agent
		step  func(*StepContext) (*StepOutcome, error)
		cause bool
	}{
		{name: "direct agent call", agent: &fallbackUsageAgent{name: "codex", err: providerErr}, step: callAgent, cause: true},
		{name: "budgeted agent seam", agent: &fallbackUsageAgent{name: "codex", err: providerErr}, cause: true, step: func(sctx *StepContext) (*StepOutcome, error) {
			if _, err := sctx.RunAgent(agent.RunOpts{Prompt: "review"}); err != nil {
				return nil, fmt.Errorf("review agent: %w", err)
			}
			return &StepOutcome{}, nil
		}},
		{name: "agent timeout", agent: &hangingAgent{name: "hang", runFn: hang}, step: callAgent},
		{name: "the step's own verdict", agent: &fallbackUsageAgent{name: "codex", result: &agent.Result{}}, step: func(sctx *StepContext) (*StepOutcome, error) {
			if _, err := callAgent(sctx); err != nil {
				return nil, err
			}
			return nil, errors.New("tests failed")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, p, run, repo := setupTest(t)
			step := &adaptiveCallStep{name: types.StepReview, fn: tc.step}
			cfg := &config.Config{AgentTimeout: 50 * time.Millisecond}
			if err := NewExecutor(database, p, cfg, tc.agent, []Step{step}, nil).Execute(context.Background(), run, repo, t.TempDir()); err == nil {
				t.Fatal("execute succeeded, want the step to fail")
			}
			steps, err := database.GetStepsByRun(run.ID)
			if err != nil {
				t.Fatal(err)
			}
			got := steps[0].FailureCause != nil && *steps[0].FailureCause == db.StepFailureCauseAgentInvocation
			if steps[0].Status != types.StepStatusFailed || got != tc.cause {
				t.Fatalf("step status=%s agent-invocation cause=%v, want failed with cause=%v (error %v)", steps[0].Status, got, tc.cause, steps[0].Error)
			}
		})
	}
}

// failedSourceRun records a run that failed at failedStep on an agent
// invocation error: every step before it completed, every step after it never
// ran, except those named in skipped.
func failedSourceRun(t *testing.T, database *db.DB, repo *db.Repo, steps []types.StepName, failedStep types.StepName, skipped ...types.StepName) *db.Run {
	t.Helper()
	run, err := database.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatal(err)
	}
	failedAt := -1
	for i, name := range steps {
		sr, err := database.InsertStepResult(run.ID, name)
		if err != nil {
			t.Fatal(err)
		}
		isSkipped := false
		for _, s := range skipped {
			isSkipped = isSkipped || s == name
		}
		switch {
		case isSkipped:
			err = database.CompleteStepWithStatus(sr.ID, types.StepStatusSkipped, 0, 0, "")
		case name == failedStep:
			failedAt = i
			err = database.FailStepWithCause(sr.ID, "agent exited", 10, db.StepFailureCauseAgentInvocation)
		case failedAt < 0:
			err = database.CompleteStepWithStatus(sr.ID, types.StepStatusCompleted, 0, 10, "")
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := database.UpdateRunErrorStatus(run.ID, "step failed", types.RunFailed); err != nil {
		t.Fatal(err)
	}
	return run
}

func stepsNamed(names ...types.StepName) []Step {
	steps := make([]Step, len(names))
	for i, name := range names {
		steps[i] = newPassStep(name)
	}
	return steps
}

func TestPlanRetryCheckpointRefusesAnUnprovenBoundary(t *testing.T) {
	core := []types.StepName{types.StepRebase, types.StepReview, types.StepTest, types.StepDocument}
	for _, tc := range []struct {
		name   string
		mutate func(t *testing.T, database *db.DB, run *db.Run) []Step
		want   string
	}{
		{name: "provable", want: ""},
		{name: "cause not recorded", want: "did not fail on an agent invocation error", mutate: func(t *testing.T, database *db.DB, run *db.Run) []Step {
			steps, _ := database.GetStepsByRun(run.ID)
			if err := database.FailStep(steps[1].ID, "review agent: findings unreadable", 10); err != nil {
				t.Fatal(err)
			}
			return nil
		}},
		{name: "a second failed step", want: "both failed", mutate: func(t *testing.T, database *db.DB, run *db.Run) []Step {
			steps, _ := database.GetStepsByRun(run.ID)
			if err := database.FailStepWithCause(steps[3].ID, "agent exited", 1, db.StepFailureCauseAgentInvocation); err != nil {
				t.Fatal(err)
			}
			return nil
		}},
		{name: "a step ran after the failure", want: "after the failed step", mutate: func(t *testing.T, database *db.DB, run *db.Run) []Step {
			steps, _ := database.GetStepsByRun(run.ID)
			if err := database.CompleteStepWithStatus(steps[2].ID, types.StepStatusCompleted, 0, 1, ""); err != nil {
				t.Fatal(err)
			}
			return nil
		}},
		{name: "a step before the failure never completed", want: "before the failed step", mutate: func(t *testing.T, database *db.DB, run *db.Run) []Step {
			steps, _ := database.GetStepsByRun(run.ID)
			if err := database.UpdateStepStatus(steps[0].ID, types.StepStatusRunning); err != nil {
				t.Fatal(err)
			}
			return nil
		}},
		{name: "no step failed", want: "no step failed", mutate: func(t *testing.T, database *db.DB, run *db.Run) []Step {
			steps, _ := database.GetStepsByRun(run.ID)
			for _, step := range steps[1:] {
				if err := database.CompleteStepWithStatus(step.ID, types.StepStatusCompleted, 0, 1, ""); err != nil {
					t.Fatal(err)
				}
			}
			return nil
		}},
		{name: "step sequence changed", want: "but the pipeline's is", mutate: func(t *testing.T, database *db.DB, run *db.Run) []Step {
			return stepsNamed(types.StepIntent, types.StepReview, types.StepTest, types.StepDocument)
		}},
		{name: "step count changed", want: "recorded 4 steps but its pipeline has 5", mutate: func(t *testing.T, database *db.DB, run *db.Run) []Step {
			return stepsNamed(append(core, types.StepLint)...)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, _, _, repo := setupTest(t)
			run := failedSourceRun(t, database, repo, core, types.StepReview)
			steps := stepsNamed(core...)
			if tc.mutate != nil {
				if replaced := tc.mutate(t, database, run); replaced != nil {
					steps = replaced
				}
			}
			checkpoint, err := PlanRetryCheckpoint(database, run, steps)
			if tc.want == "" {
				if err != nil || checkpoint.Index != 1 || checkpoint.Failed().StepName != types.StepReview || checkpoint.Round != 1 {
					t.Fatalf("checkpoint = %+v, err = %v; want review at index 1, round 1", checkpoint, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestPlanRetryCheckpointNeverCarriesTestOrALaterStep(t *testing.T) {
	core := []types.StepName{types.StepRebase, types.StepReview, types.StepTest, types.StepDocument}
	database, _, _, repo := setupTest(t)
	atTest := failedSourceRun(t, database, repo, core, types.StepTest)
	if checkpoint, err := PlanRetryCheckpoint(database, atTest, stepsNamed(core...)); err != nil || checkpoint.Failed().StepName != types.StepTest {
		t.Fatalf("a failure at Test must be retryable: checkpoint=%+v err=%v", checkpoint, err)
	}
	afterTest := failedSourceRun(t, database, repo, core, types.StepDocument)
	_, err := PlanRetryCheckpoint(database, afterTest, stepsNamed(core...))
	if err == nil || !strings.Contains(err.Error(), "cannot carry test") {
		t.Fatalf("err = %v, want a refusal to carry Test", err)
	}
}

func TestExecutor_RetryCarriesTheStepsBeforeTheFailedOneAndRestartsIt(t *testing.T) {
	database, p, _, repo := setupTest(t)
	names := []types.StepName{types.StepRebase, types.StepReview, types.StepTest, types.StepDocument, types.StepLint}
	source := failedSourceRun(t, database, repo, names, types.StepTest, types.StepDocument)
	sourceSteps, err := database.GetStepsByRun(source.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.InsertStepRound(sourceSteps[1].ID, 1, "initial", nil, nil, 10); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunReviewApprovedHeadSHA(source.ID, "reviewed"); err != nil {
		t.Fatal(err)
	}

	continuation, err := database.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatal(err)
	}
	steps := make([]*mockStep, len(names))
	pipelineSteps := make([]Step, len(names))
	for i, name := range names {
		steps[i] = newPassStep(name)
		pipelineSteps[i] = steps[i]
	}
	exec := NewExecutor(database, p, &config.Config{}, nil, pipelineSteps, nil)
	exec.SetRetrySource(source.ID)
	if err := exec.Execute(context.Background(), continuation, repo, t.TempDir()); err != nil {
		t.Fatalf("execute: %v", err)
	}

	for i, want := range []int{0, 0, 1, 0, 1} {
		if got := steps[i].callCount(); got != want {
			t.Errorf("%s executed %d times, want %d", names[i], got, want)
		}
	}
	rows, err := database.GetStepsByRun(continuation.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i, row := range rows[:2] {
		if row.Status != types.StepStatusCompleted || row.CarriedFrom == nil || *row.CarriedFrom != sourceSteps[i].ID || row.RoundsStepID() != sourceSteps[i].ID {
			t.Errorf("%s = %+v, want completed and carried from %s", row.StepName, row, sourceSteps[i].ID)
		}
	}
	if rows[3].Status != types.StepStatusSkipped {
		t.Errorf("document = %s, want the source run's skip kept", rows[3].Status)
	}
	rounds, err := database.GetRoundsByStep(rows[2].ID)
	if err != nil || len(rounds) != 1 || rounds[0].Trigger != "retry" {
		t.Fatalf("test rounds = %+v (err %v), want one retry round", rounds, err)
	}
	if lint, _ := database.GetRoundsByStep(rows[4].ID); len(lint) != 1 || lint[0].Trigger != "initial" {
		t.Errorf("lint rounds = %+v, want one initial round", lint)
	}
	got, err := database.GetRun(continuation.ID)
	if err != nil || got.Status != types.RunCompleted || got.ReviewApprovedHeadSHA == nil || *got.ReviewApprovedHeadSHA != "reviewed" {
		t.Fatalf("continuation = %+v (err %v), want completed with the carried review approval", got, err)
	}
}

func TestExecutor_ResumeFallsBackWhenTheCheckpointChanges(t *testing.T) {
	database, p, run, repo := setupTest(t)
	source := failedSourceRun(t, database, repo, []types.StepName{types.StepReview, types.StepTest}, types.StepTest)
	shared := filepath.Join(p.EvidenceDir(), source.ID)
	if err := os.MkdirAll(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	artifact := filepath.Join(shared, "source.txt")
	if err := os.WriteFile(artifact, []byte("source evidence"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := database.SetRunEvidenceDir(run.ID, shared); err != nil {
		t.Fatal(err)
	}
	if err := database.InsertRunRetry(db.RunRetry{RunID: run.ID, SourceRunID: source.ID, StepName: types.StepTest}); err != nil {
		t.Fatal(err)
	}
	review, test, lint := newPassStep(types.StepReview), newPassStep(types.StepTest), newPassStep(types.StepLint)
	exec := NewExecutor(database, p, &config.Config{RerunResume: true}, nil, []Step{review, test, lint}, nil)
	exec.SetResumeSource(source.ID)
	if err := exec.Execute(context.Background(), run, repo, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	for _, step := range []*mockStep{review, test, lint} {
		if step.callCount() != 1 {
			t.Fatalf("step %s ran %d times, want full validation", step.Name(), step.callCount())
		}
	}
	if link, err := database.GetRunRetry(run.ID); err != nil || link != nil {
		t.Fatalf("fallback retained retry link: %+v, %v", link, err)
	}
	got, err := database.GetRun(run.ID)
	if err != nil || got.Status != types.RunCompleted || got.EvidencePath() != filepath.Join(p.EvidenceDir(), run.ID) {
		t.Fatalf("fallback run = %+v, %v", got, err)
	}
	if data, err := os.ReadFile(artifact); err != nil || string(data) != "source evidence" {
		t.Fatalf("source evidence changed: %q, %v", data, err)
	}
}

func TestExecutor_RetryFailsClosedWhenTheSourceNoLongerMatchesThePipeline(t *testing.T) {
	database, p, _, repo := setupTest(t)
	source := failedSourceRun(t, database, repo, []types.StepName{types.StepRebase, types.StepReview, types.StepTest}, types.StepReview)
	continuation, err := database.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatal(err)
	}
	review := newPassStep(types.StepReview)
	exec := NewExecutor(database, p, &config.Config{}, nil, []Step{newPassStep(types.StepRebase), review, newPassStep(types.StepTest), newPassStep(types.StepDocument)}, nil)
	exec.SetRetrySource(source.ID)
	err = exec.Execute(context.Background(), continuation, repo, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "retry run "+source.ID) {
		t.Fatalf("execute = %v, want a refusal naming the source run", err)
	}
	if review.callCount() != 0 {
		t.Fatalf("review executed %d times after the plan was refused", review.callCount())
	}
	if rows, _ := database.GetStepsByRun(continuation.ID); len(rows) != 0 {
		t.Fatalf("refused continuation recorded %d steps", len(rows))
	}
}

var deliverySteps = []types.StepName{types.StepReview, types.StepTest, types.StepPush, types.StepPR, types.StepCI}

// publishedSourceRun records a run that pushed its head and then failed at
// failedStep with an ordinary error, recording no agent invocation cause.
func TestResumeStampComparisonCoversEveryCarriedStep(t *testing.T) {
	core := []types.StepName{types.StepRebase, types.StepReview, types.StepTest, types.StepDocument, types.StepLint}
	database, _, _, repo := setupTest(t)
	source := failedSourceRun(t, database, repo, core, types.StepLint)
	candidate := &db.ValidationStamp{HeadSHA: "head", Destination: "origin:remote", BaseRef: "release", BaseSHA: "base", TrustedConfigSHA: "trusted", ConfigDigest: "config"}
	checkpoint, err := PlanResumeCheckpoint(database, source, stepsNamed(core...))
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range checkpoint.Steps[:checkpoint.Index] {
		stamp := *candidate
		if row.StepName == types.StepTest {
			const sha256EmptyInput = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
			stamp.EvidenceDigest = sha256EmptyInput
		}
		data, err := json.Marshal(stamp)
		if err != nil {
			t.Fatal(err)
		}
		value := string(data)
		if err := database.SetStepValidationStamp(row.ID, &value); err != nil {
			t.Fatal(err)
		}
	}
	evidence := t.TempDir()
	checkpoint, err = PlanResumeCheckpoint(database, source, stepsNamed(core...))
	if err != nil {
		t.Fatal(err)
	}
	if err := ProveResumeStamps(context.Background(), checkpoint, candidate, evidence); err != nil {
		t.Fatal(err)
	}
	for _, row := range checkpoint.Steps[:checkpoint.Index] {
		t.Run(string(row.StepName), func(t *testing.T) {
			invalid, mismatch := "invalid JSON", `{"HeadSHA":"other"}`
			for _, bad := range []*string{nil, &invalid, &mismatch} {
				if err := database.SetStepValidationStamp(row.ID, bad); err != nil {
					t.Fatal(err)
				}
				changed, err := PlanResumeCheckpoint(database, source, stepsNamed(core...))
				if err != nil {
					t.Fatal(err)
				}
				if err := ProveResumeStamps(context.Background(), changed, candidate, evidence); err == nil {
					t.Fatal("a missing or mismatched carried stamp was accepted")
				}
			}
			if err := database.SetStepValidationStamp(row.ID, row.ValidationStamp); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPlanResumeCheckpointAcceptsOnlyPrePushValidationFailures(t *testing.T) {
	core := []types.StepName{types.StepRebase, types.StepReview, types.StepTest, types.StepDocument, types.StepLint}
	steps := stepsNamed(core...)
	database, _, _, repo := setupTest(t)
	for _, failed := range []types.StepName{types.StepReview, types.StepTest, types.StepDocument, types.StepLint} {
		run := failedSourceRun(t, database, repo, core, failed)
		rows, _ := database.GetStepsByRun(run.ID)
		for _, row := range rows {
			if row.StepName == failed {
				if err := database.FailStep(row.ID, "2 tests failed", 1); err != nil {
					t.Fatal(err)
				}
			}
		}
		checkpoint, err := PlanResumeCheckpoint(database, run, steps)
		if err != nil || checkpoint.Failed().StepName != failed || !checkpoint.Resume {
			t.Fatalf("failed %s: checkpoint=%+v err=%v", failed, checkpoint, err)
		}
	}
	for _, tc := range []struct {
		name   string
		failed types.StepName
		skip   []types.StepName
		pushed bool
	}{
		{name: "before Review", failed: types.StepRebase},
		{name: "skipped", failed: types.StepLint, skip: []types.StepName{types.StepDocument}},
		{name: "pushed", failed: types.StepLint, pushed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := failedSourceRun(t, database, repo, core, tc.failed, tc.skip...)
			if tc.pushed {
				if err := database.UpdateRunPublication(run.ID, db.PushBinding{HeadSHA: run.HeadSHA, TargetKind: "upstream", TargetFingerprint: "fp", Ref: "refs/heads/feature"}); err != nil {
					t.Fatal(err)
				}
				run, _ = database.GetRun(run.ID)
			}
			if _, err := PlanResumeCheckpoint(database, run, steps); err == nil {
				t.Fatal("unsafe checkpoint accepted")
			}
		})
	}
}

func publishedSourceRun(t *testing.T, database *db.DB, repo *db.Repo, failedStep types.StepName) *db.Run {
	t.Helper()
	run := failedSourceRun(t, database, repo, deliverySteps, failedStep)
	rows, err := database.GetStepsByRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.StepName == failedStep {
			if err := database.FailStep(row.ID, "gh: GraphQL: Bad Gateway", 10); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := database.UpdateRunPublication(run.ID, db.PushBinding{HeadSHA: run.HeadSHA, TargetKind: "upstream", TargetFingerprint: "fp", Ref: "refs/heads/feature"}); err != nil {
		t.Fatal(err)
	}
	published, err := database.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	return published
}

func TestPlanRetryCheckpointContinuesOnlyThePushedRunsDelivery(t *testing.T) {
	for _, tc := range []struct {
		name   string
		failed types.StepName
		mutate func(t *testing.T, database *db.DB, run *db.Run) *db.Run
		want   string
	}{
		{name: "pr failed", failed: types.StepPR},
		{name: "ci failed", failed: types.StepCI},
		{name: "a validation step failed", failed: types.StepTest, want: "only a failed pr or ci step can continue, but step test failed"},
		{name: "push was skipped", failed: types.StepPR, want: "step push did not complete", mutate: func(t *testing.T, database *db.DB, run *db.Run) *db.Run {
			rows, _ := database.GetStepsByRun(run.ID)
			if err := database.CompleteStepWithStatus(rows[2].ID, types.StepStatusSkipped, 0, 0, ""); err != nil {
				t.Fatal(err)
			}
			return run
		}},
		{name: "head moved past the pushed head", failed: types.StepCI, want: "is not the head it last pushed", mutate: func(t *testing.T, database *db.DB, run *db.Run) *db.Run {
			run.HeadSHA = "unpushed"
			return run
		}},
		{name: "a push is in flight", failed: types.StepCI, want: "is not the head it last pushed", mutate: func(t *testing.T, database *db.DB, run *db.Run) *db.Run {
			run.PushActive = true
			return run
		}},
		{name: "ci already ran a fix round", failed: types.StepCI, want: "already ran fix round 2", mutate: func(t *testing.T, database *db.DB, run *db.Run) *db.Run {
			rows, _ := database.GetStepsByRun(run.ID)
			for round, trigger := range []string{"initial", "auto_fix"} {
				if _, err := database.InsertStepRound(rows[4].ID, round+1, trigger, nil, nil, 10); err != nil {
					t.Fatal(err)
				}
			}
			return run
		}},
		{name: "ci fix attempt errored after its selection was saved", failed: types.StepCI, want: "already ran fix round 1", mutate: func(t *testing.T, database *db.DB, run *db.Run) *db.Run {
			rows, _ := database.GetStepsByRun(run.ID)
			round, err := database.InsertStepRound(rows[4].ID, 1, "initial", nil, nil, 10)
			if err != nil {
				t.Fatal(err)
			}
			ids := `["ci-1"]`
			if err := database.SetStepRoundSelection(round.ID, &ids, db.RoundSelectionSourceAutoFix); err != nil {
				t.Fatal(err)
			}
			return run
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, _, _, repo := setupTest(t)
			run := publishedSourceRun(t, database, repo, tc.failed)
			if tc.mutate != nil {
				run = tc.mutate(t, database, run)
			}
			checkpoint, err := PlanRetryCheckpoint(database, run, stepsNamed(deliverySteps...))
			if tc.want == "" {
				if err != nil || checkpoint.Failed().StepName != tc.failed {
					t.Fatalf("checkpoint = %+v, err = %v; want a continuation of %s", checkpoint, err, tc.failed)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestExecutor_DeliveryRetryCarriesPushAndRestartsPR(t *testing.T) {
	database, p, _, repo := setupTest(t)
	source := publishedSourceRun(t, database, repo, types.StepPR)
	sourceSteps, err := database.GetStepsByRun(source.ID)
	if err != nil {
		t.Fatal(err)
	}
	continuation, err := database.InsertRun(repo.ID, "feature", source.HeadSHA, "def456")
	if err != nil {
		t.Fatal(err)
	}
	steps := make([]*mockStep, len(deliverySteps))
	pipelineSteps := make([]Step, len(deliverySteps))
	for i, name := range deliverySteps {
		steps[i] = newPassStep(name)
		pipelineSteps[i] = steps[i]
	}
	exec := NewExecutor(database, p, &config.Config{}, nil, pipelineSteps, nil)
	exec.SetRetrySource(source.ID)
	if err := exec.Execute(context.Background(), continuation, repo, t.TempDir()); err != nil {
		t.Fatalf("execute: %v", err)
	}
	for i, want := range []int{0, 0, 0, 1, 1} {
		if got := steps[i].callCount(); got != want {
			t.Errorf("%s executed %d times, want %d", deliverySteps[i], got, want)
		}
	}
	rows, err := database.GetStepsByRun(continuation.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i, row := range rows[:3] {
		if row.Status != types.StepStatusCompleted || row.CarriedFrom == nil || *row.CarriedFrom != sourceSteps[i].ID {
			t.Errorf("%s = %+v, want completed and carried from %s", row.StepName, row, sourceSteps[i].ID)
		}
	}
	if rounds, err := database.GetRoundsByStep(rows[3].ID); err != nil || len(rounds) != 1 || rounds[0].Trigger != "retry" {
		t.Fatalf("pr rounds = %+v (err %v), want one retry round", rounds, err)
	}
}

func TestExecutor_DeliveryRetryNeverStartsACIFixRound(t *testing.T) {
	database, p, _, repo := setupTest(t)
	source := publishedSourceRun(t, database, repo, types.StepCI)
	continuation, err := database.InsertRun(repo.ID, "feature", source.HeadSHA, "def456")
	if err != nil {
		t.Fatal(err)
	}
	ciCalls := 0
	pipelineSteps := make([]Step, len(deliverySteps))
	for i, name := range deliverySteps {
		pipelineSteps[i] = newPassStep(name)
		if name == types.StepCI {
			pipelineSteps[i] = &adaptiveCallStep{name: name, fn: func(sctx *StepContext) (*StepOutcome, error) {
				ciCalls++
				if sctx.Fixing || !sctx.DeliveryRetry {
					t.Errorf("ci round %d: Fixing = %v, DeliveryRetry = %v; want a plain delivery round", ciCalls, sctx.Fixing, sctx.DeliveryRetry)
				}
				return &StepOutcome{NeedsApproval: true, AutoFixable: true, Findings: `{"findings":[{"severity":"error","file":"main.go","description":"red check","action":"auto-fix"}],"summary":"1 issue"}`}, nil
			}}
		}
	}
	cfg := &config.Config{AutoFix: config.AutoFix{CI: 3}}
	exec := NewExecutor(database, p, cfg, nil, pipelineSteps, nil)
	exec.SetRetrySource(source.ID)
	done := make(chan error, 1)
	go func() { done <- exec.Execute(context.Background(), continuation, repo, t.TempDir()) }()
	deadline := time.Now().Add(5 * time.Second)
	for exec.Respond(types.StepCI, types.ActionApprove, nil) != nil {
		select {
		case err := <-done:
			t.Fatalf("executor ended before the ci gate parked: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("ci gate never parked")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := <-done; err != nil {
		t.Fatalf("execute: %v", err)
	}
	if ciCalls != 1 {
		t.Fatalf("ci executed %d times, want 1: a delivery retry must not start an auto_fix.ci round", ciCalls)
	}
}

func TestExecutor_RecoveredDeliveryRetryStillRefusesCIFix(t *testing.T) {
	database, p, _, repo := setupTest(t)
	source := publishedSourceRun(t, database, repo, types.StepCI)
	continuation, err := database.InsertRun(repo.ID, "feature", source.HeadSHA, "def456")
	if err != nil {
		t.Fatal(err)
	}
	if err := database.InsertRunRetry(db.RunRetry{
		RunID:             continuation.ID,
		SourceRunID:       source.ID,
		StepName:          types.StepCI,
		SourceRound:       1,
		CheckpointHeadSHA: source.HeadSHA,
	}); err != nil {
		t.Fatal(err)
	}

	findings := `{"findings":[{"id":"ci-1","severity":"error","description":"red check","action":"auto-fix"}],"summary":"1 issue"}`
	if err := database.UpdateRunStatus(continuation.ID, types.RunRunning); err != nil {
		t.Fatal(err)
	}
	for _, name := range deliverySteps {
		stepResult, err := database.InsertStepResult(continuation.ID, name)
		if err != nil {
			t.Fatal(err)
		}
		if name != types.StepCI {
			if err := database.CompleteStepWithStatus(stepResult.ID, types.StepStatusCompleted, 0, 10, ""); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := database.StartStep(stepResult.ID); err != nil {
			t.Fatal(err)
		}
		if err := database.SetStepFindings(stepResult.ID, findings); err != nil {
			t.Fatal(err)
		}
		if _, err := database.InsertStepRound(stepResult.ID, 1, "retry", &findings, nil, 10); err != nil {
			t.Fatal(err)
		}
		if err := database.UpdateStepStatusWithDuration(stepResult.ID, types.StepStatusAwaitingApproval, 10); err != nil {
			t.Fatal(err)
		}
	}
	if err := database.SetRunAwaitingAgent(continuation.ID); err != nil {
		t.Fatal(err)
	}
	continuation, err = database.GetRun(continuation.ID)
	if err != nil {
		t.Fatal(err)
	}

	ci := &adaptiveCallStep{
		name: types.StepCI,
		fn: func(sctx *StepContext) (*StepOutcome, error) {
			if !sctx.Fixing {
				return nil, fmt.Errorf("recovered CI gate did not enter fix mode")
			}
			if !sctx.DeliveryRetry {
				t.Error("recovered delivery retry lost delivery-only mode")
			}
			return nil, errors.New("a delivery retry never publishes a CI repair")
		},
	}
	steps := []Step{newPassStep(types.StepReview), newPassStep(types.StepTest), newPassStep(types.StepPush), newPassStep(types.StepPR), ci}
	exec := NewExecutor(database, p, &config.Config{AutoFix: config.AutoFix{CI: 3}}, nil, steps, nil)
	done := make(chan error, 1)
	go func() { done <- exec.Resume(context.Background(), continuation, repo, t.TempDir()) }()

	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := exec.Respond(types.StepCI, types.ActionFix, []string{"ci-1"}); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("recovered delivery retry ended before accepting Fix: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("recovered delivery retry never accepted Fix")
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "delivery retry never publishes a CI repair") {
			t.Fatalf("recovered Fix error = %v, want delivery-only refusal", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("recovered delivery retry did not refuse Fix")
	}
}
