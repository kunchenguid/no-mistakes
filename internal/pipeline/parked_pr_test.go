package pipeline

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/scm"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// prObserverStep stands in for the CI step's parked-gate PR read and counts
// how often the executor asks.
type prObserverStep struct {
	name  types.StepName
	calls atomic.Int64
}

func (s *prObserverStep) Name() types.StepName                       { return s.name }
func (s *prObserverStep) Execute(*StepContext) (*StepOutcome, error) { return &StepOutcome{}, nil }
func (s *prObserverStep) ObserveParkedGatePR(*StepContext) (scm.PRState, error) {
	s.calls.Add(1)
	return scm.PRStateClosed, nil
}

// findingsParkStep parks at an ordinary gate with the given findings.
type findingsParkStep struct {
	name     types.StepName
	findings string
}

func (s findingsParkStep) Name() types.StepName { return s.name }
func (s findingsParkStep) Execute(*StepContext) (*StepOutcome, error) {
	return &StepOutcome{NeedsApproval: true, Findings: s.findings}, nil
}

const ordinaryParkFindings = `{"findings":[{"id":"review-1","severity":"warning","description":"needs a decision","action":"ask-user"}],"summary":"waiting"}`

type deadlinePRObserver struct{ expire bool }

func (o deadlinePRObserver) ObserveParkedGatePR(sctx *StepContext) (scm.PRState, error) {
	if o.expire {
		<-sctx.Ctx.Done()
	}
	return scm.PRStateClosed, nil
}

func TestExecutor_ParkedGatePRCustodySharesObservationDeadline(t *testing.T) {
	for _, expire := range []bool{false, true} {
		name := "within deadline"
		if expire {
			name = "observation exhausted deadline"
		}
		t.Run(name, func(t *testing.T) {
			database, p, run, _ := setupTest(t)
			dir := t.TempDir()
			initGitRepo(t, dir)
			head, err := git.HeadSHA(context.Background(), dir)
			if err != nil {
				t.Fatal(err)
			}
			if err := database.UpdateRunHeadSHA(run.ID, head); err != nil {
				t.Fatal(err)
			}
			executor := NewExecutor(database, p, nil, nil, nil, nil)
			executor.workDir = dir
			executor.waiting = true
			executor.waitingStep = types.StepReview
			executor.SetGateReconcileTimings(time.Second, time.Second)
			terminal := executor.checkParkedGatePR(context.Background(), deadlinePRObserver{expire: expire},
				findingsParkStep{name: types.StepReview}, &StepContext{Run: run})
			if expire {
				if terminal != nil || !executor.waiting || executor.waitingStep != types.StepReview {
					t.Fatal("an exhausted observation deadline must leave the gate parked")
				}
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				if _, verified := executor.reconcileTerminalRunHeadContext(ctx, run); verified {
					t.Fatal("head verification must honor the custody context cancellation")
				}
			} else if terminal == nil || terminal.verifiedHead != head || executor.waiting {
				t.Fatal("a clean preserved head within the deadline must allow cancellation")
			}
		})
	}
}

// TestExecutor_ParkedGatePRObservationScope pins where the #1914 check does
// not run, so those gates keep today's plain wait: a run with no PR, a PR URL
// this run never published to (an inherited URL), a gate with an open review
// question, and the CI gate, which keeps its own reconciliation unchanged.
func TestExecutor_ParkedGatePRObservationScope(t *testing.T) {
	cases := []struct {
		name     string
		prURL    bool
		pushed   bool
		parked   func(*prObserverStep) []Step
		gateStep types.StepName
	}{
		{name: "no PR URL", pushed: true, gateStep: types.StepReview, parked: func(o *prObserverStep) []Step {
			return []Step{findingsParkStep{name: types.StepReview, findings: ordinaryParkFindings}, o}
		}},
		{name: "inherited PR URL", prURL: true, gateStep: types.StepReview, parked: func(o *prObserverStep) []Step {
			return []Step{findingsParkStep{name: types.StepReview, findings: ordinaryParkFindings}, o}
		}},
		{name: "open review question", prURL: true, pushed: true, gateStep: types.StepReview, parked: func(o *prObserverStep) []Step {
			question := `{"findings":[{"id":"question-q1","severity":"warning","description":"Review question awaiting an answer: keep it?","action":"ask-user","category":"review-question"}],"summary":"one open question"}`
			return []Step{findingsParkStep{name: types.StepReview, findings: question}, o}
		}},
		{name: "self-reconciling CI gate", prURL: true, pushed: true, gateStep: types.StepCI, parked: func(o *prObserverStep) []Step {
			return []Step{o, &reconcilingApprovalStep{name: types.StepCI}}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			database, p, run, repo := setupTest(t)
			if tc.prURL {
				if err := database.UpdateRunPRURL(run.ID, "https://github.com/test/repo/pull/42"); err != nil {
					t.Fatal(err)
				}
			}
			if tc.pushed {
				if err := database.UpdateRunPublication(run.ID, db.PushBinding{HeadSHA: run.HeadSHA, TargetKind: "upstream", TargetFingerprint: "test", Ref: "refs/heads/feature"}); err != nil {
					t.Fatal(err)
				}
			}
			run, err := database.GetRun(run.ID)
			if err != nil {
				t.Fatal(err)
			}
			observerName := types.StepCI
			if tc.gateStep == types.StepCI {
				observerName = types.StepPR
			}
			observer := &prObserverStep{name: observerName}
			exec := NewExecutor(database, p, nil, nil, tc.parked(observer), nil)
			exec.SetGateReconcileTimings(5*time.Millisecond, time.Second)

			done := make(chan error, 1)
			go func() { done <- exec.Execute(context.Background(), run, repo, t.TempDir()) }()
			waitForStepStatus(t, database, run.ID, tc.gateStep, types.StepStatusAwaitingApproval)
			time.Sleep(60 * time.Millisecond)
			if calls := observer.calls.Load(); calls != 0 {
				t.Fatalf("observer called %d times; this gate must keep today's wait", calls)
			}
			if err := exec.Respond(tc.gateStep, types.ActionAbort, nil); err != nil {
				t.Fatal(err)
			}
			<-done
		})
	}
}
