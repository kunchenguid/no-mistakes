package steps

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

type envCIStep struct {
	*CIStep
	env []string
}

func (s *envCIStep) Execute(sctx *pipeline.StepContext) (*pipeline.StepOutcome, error) {
	sctx.Env = s.env
	return s.CIStep.Execute(sctx)
}

func (s *envCIStep) VerifyApprovalOverride(sctx *pipeline.StepContext) (string, error) {
	sctx.Env = s.env
	return s.CIStep.VerifyApprovalOverride(sctx)
}

func (s *envCIStep) ContinueAfterApproval(sctx *pipeline.StepContext, findings string) bool {
	sctx.Env = s.env
	continues := s.CIStep.ContinueAfterApproval(sctx, findings)
	s.env = append(s.env, "FAKE_CLI_MERGEABLE=MERGEABLE")
	return continues
}

func (s *envCIStep) ReconcileApprovalGate(sctx *pipeline.StepContext, findings string) (bool, error) {
	return false, nil
}

func TestCIStep_EarlyApprovalOverrideSurvivesTheContinuedMonitor(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name              string
		recovered, redBot bool
	}{
		{name: "live"},
		{name: "recovered", recovered: true},
		{name: "live red bot with missing requirement", redBot: true},
		{name: "recovered red bot with missing requirement", recovered: true, redBot: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pending := append(fakeCIGH(t, "OPEN", checksJSON(earlyBuildPassed, slowCheckPending, greptilePassed)), greenGreptileCommentJSON)
			sctx, ag, _, _, head := newGreenReviewBotContext(t, config.CIReviewBotCommentsAlways, pending)
			sctx.Config.CI.ReviewBotCommentsEarly = true
			sctx.Config.CI.ReleaseAfterChecksPass = true

			p := paths.WithRoot(t.TempDir())
			if err := p.EnsureDirs(); err != nil {
				t.Fatal(err)
			}
			repo, err := sctx.DB.InsertRepo(sctx.WorkDir, "https://github.com/test/repo", "main")
			if err != nil {
				t.Fatal(err)
			}
			run, err := sctx.DB.InsertRun(repo.ID, "refs/heads/feature", head, sctx.Run.BaseSHA)
			if err != nil {
				t.Fatal(err)
			}
			if err := sctx.DB.UpdateRunPRURL(run.ID, *sctx.Run.PRURL); err != nil {
				t.Fatal(err)
			}
			if run, err = sctx.DB.GetRun(run.ID); err != nil {
				t.Fatal(err)
			}

			newStep := func() *envCIStep {
				return &envCIStep{CIStep: &CIStep{waitForNextPoll: func(context.Context, time.Duration) error { return nil }}, env: pending}
			}
			start := func(step *envCIStep, resume bool) (*pipeline.Executor, context.CancelCauseFunc, chan error) {
				executor := pipeline.NewExecutor(sctx.DB, p, sctx.Config, ag, []pipeline.Step{step}, nil)
				ctx, cancel := context.WithCancelCause(context.Background())
				t.Cleanup(func() { cancel(nil) })
				done := make(chan error, 1)
				go func() {
					if resume {
						done <- executor.Resume(ctx, run, repo, sctx.WorkDir)
						return
					}
					done <- executor.Execute(ctx, run, repo, sctx.WorkDir)
				}()
				return executor, cancel, done
			}
			waitForGate := func() {
				t.Helper()
				deadline := time.Now().Add(30 * time.Second)
				for time.Now().Before(deadline) {
					steps, err := sctx.DB.GetStepsByRun(run.ID)
					if err != nil {
						t.Fatal(err)
					}
					current, err := sctx.DB.GetRun(run.ID)
					if err != nil {
						t.Fatal(err)
					}
					if len(steps) == 1 && steps[0].Status == types.StepStatusAwaitingApproval && current.AwaitingAgentSince != nil {
						return
					}
					time.Sleep(20 * time.Millisecond)
				}
				t.Fatal("CI step never parked")
			}

			step := newStep()
			executor, cancel, done := start(step, false)
			waitForGate()
			if tc.recovered {
				cancel(pipeline.ErrDaemonShutdown)
				<-done
				if run, err = sctx.DB.GetRun(run.ID); err != nil {
					t.Fatal(err)
				}
				step = newStep()
				executor, _, done = start(step, true)
			}
			step.env = append(fakeCIGHMergeable(t, "OPEN", checksJSON(earlyBuildPassed, greptilePassed), "UNKNOWN"), greenGreptileCommentJSON)
			wantOverride := "passed but"
			if tc.redBot {
				step.env = append(fakeCIGHMergeable(t, "OPEN", checksJSON(earlyBuildPassed, greptileFailed), "MERGEABLE"), greenGreptileCommentJSON, "FAKE_CLI_REQUIRED_CONTEXT=slow")
				wantOverride = "not all passed"
			}

			deadline := time.Now().Add(30 * time.Second)
			for {
				err = executor.Respond(types.StepCI, types.ActionApprove, nil)
				if err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("Respond error = %v", err)
				}
				time.Sleep(20 * time.Millisecond)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("run error = %v", err)
				}
			case <-time.After(30 * time.Second):
				t.Fatal("run did not finish")
			}

			steps, err := sctx.DB.GetStepsByRun(run.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(steps) != 1 || steps[0].Status != types.StepStatusCompleted {
				t.Fatalf("steps = %+v, want one completed CI step", steps)
			}
			if reason := steps[0].OverrideReason; reason == nil || !strings.Contains(*reason, wantOverride) {
				t.Fatalf("override reason = %v, want the approval over the unresolved review-bot comment", reason)
			}
		})
	}
}
