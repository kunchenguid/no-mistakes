package pipeline

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/scm"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// parkedPRTerminal is how the parked-gate wait reports that the run's PR
// merged or closed while a gate of a step without its own reconciler was
// parked (issue #1914). It travels as an error so every caller of the wait
// reaches failRun, which ends the run through endRunOnTerminalPR instead of
// failing it. The caller fills in the step result and its duration.
type parkedPRTerminal struct {
	step         types.StepName
	stepResultID string
	durationMS   int64
	parkedMS     int64
	observation  ParkedPRObservation
}

func (t *parkedPRTerminal) Error() string {
	if reason := t.cancelReason(); reason != "" {
		return reason
	}
	return fmt.Sprintf("PR merged at the run's head while %s was parked", t.step)
}

// cancelReason is empty only for a merge proven to have delivered the run's
// own head; every other terminal PR ends the run cancelled, never completed.
func (t *parkedPRTerminal) cancelReason() string {
	switch {
	case t.observation.State == scm.PRStateClosed:
		return types.RunCancelReasonPRClosed
	case t.observation.MergedAtRunHead:
		return ""
	default:
		return types.RunCancelReasonPRMergedUnvalidated
	}
}

func (t *parkedPRTerminal) skipReason() string {
	if t.observation.State == scm.PRStateMerged {
		return types.StepSkipReasonPRMergedWhileParked
	}
	return fmt.Sprintf("PR %s while the %s gate was parked", strings.ToLower(string(t.observation.State)), t.step)
}

func (t *parkedPRTerminal) logLine() string {
	if reason := t.cancelReason(); reason != "" {
		return fmt.Sprintf("PR has been %s; ending the run parked at %s (%s)", t.observation.State, t.step, reason)
	}
	return fmt.Sprintf("PR has been merged at the run's head; ending the run parked at %s", t.step)
}

// parkedGatePRObserver returns the observer that watches the run's PR while
// step's gate is parked, or nil when the gate needs none: the step reconciles
// its own gate (CI), the run has no PR yet, no step can read the PR, or the gate
// holds a protected-path refusal, which no automatic path may clear.
func (e *Executor) parkedGatePRObserver(step Step, sctx *StepContext, findingsJSON string) ParkedGatePRObserver {
	if _, reconciles := step.(ApprovalGateReconciler); reconciles {
		return nil
	}
	if sctx == nil || sctx.Run == nil || sctx.Run.PRURL == nil || strings.TrimSpace(*sctx.Run.PRURL) == "" {
		return nil
	}
	if HasProtectedPathRefusal(findingsJSON) || HasUnansweredReviewQuestion(findingsJSON) || HasUnreadableReviewQuestionHistory(findingsJSON) {
		return nil
	}
	steps, err := e.db.GetStepsByRun(sctx.Run.ID)
	if err != nil {
		return nil
	}
	bound := false
	for _, result := range steps {
		if result.StepName != types.StepPR || result.CarriedFrom != nil || result.Status == types.StepStatusSkipped {
			continue
		}
		if result.Status == types.StepStatusCompleted {
			bound = true
			break
		}
		rounds, err := e.db.GetRoundsByStep(result.ID)
		if err == nil && len(rounds) > 0 {
			bound = true
		}
	}
	if !bound {
		return nil
	}
	for _, candidate := range e.steps {
		if observer, ok := candidate.(ParkedGatePRObserver); ok {
			return observer
		}
	}
	return nil
}

// observeParkedGatePR runs one observation under the same bound as gate
// reconciliation.
func (e *Executor) observeParkedGatePR(ctx context.Context, observer ParkedGatePRObserver, sctx *StepContext) (ParkedPRObservation, error) {
	timeout := e.gateReconcileTimeout
	if timeout <= 0 {
		timeout = defaultGateReconcileTimeout
	}
	observeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	copyCtx := *sctx
	copyCtx.Ctx = observeCtx
	observation, err := observer.ObserveParkedGatePR(&copyCtx)
	if errors.Is(err, ErrFatalGateReconciliation) || err == nil && (observation.State == scm.PRStateClosed || observation.State == scm.PRStateMerged) {
		status, statusErr := git.Run(observeCtx, sctx.WorkDir, "status", "--porcelain", "--untracked-files=all", "--ignore-submodules=none")
		if statusErr != nil || status != "" {
			return ParkedPRObservation{}, fmt.Errorf("worktree cleanliness could not be established")
		}
		if _, verified := e.reconcileTerminalRunHead(sctx.Run); !verified {
			return ParkedPRObservation{}, fmt.Errorf("worktree custody could not be established")
		}
	}
	if errors.Is(err, ErrFatalGateReconciliation) {
		return ParkedPRObservation{}, fmt.Errorf("%w: observe parked PR: provider contract violation", ErrFatalGateReconciliation)
	}
	if err != nil || !observation.MergedAtRunHead {
		return observation, err
	}
	recorded, err := e.db.GetRun(sctx.Run.ID)
	if err != nil {
		return ParkedPRObservation{}, err
	}
	if recorded == nil {
		return ParkedPRObservation{}, fmt.Errorf("run no longer exists")
	}
	if len(recorded.ClosingIssueRefs) > 0 {
		steps, err := e.db.GetStepsByRun(recorded.ID)
		if err != nil {
			return ParkedPRObservation{}, err
		}
		for _, step := range steps {
			if step.StepName == types.StepPR && step.Status == types.StepStatusCompleted {
				return observation, nil
			}
		}
		return ParkedPRObservation{}, fmt.Errorf("--closes references have not been published by the PR step")
	}
	return observation, nil
}

// endRunOnTerminalPR ends a run whose PR merged or closed while it was parked.
// The parked step and every step that never ran are recorded skipped, because
// none of them approved anything: a merge at the run's proven head completes
// the run, and a close or a merge at any other head cancels it with a reason.
func (e *Executor) endRunOnTerminalPR(run *db.Run, repo *db.Repo, terminal *parkedPRTerminal) error {
	reason := terminal.cancelReason()
	status := types.RunCompleted
	if reason != "" {
		status = types.RunCancelled
	}
	var pending []types.StepName
	if steps, err := e.db.GetStepsByRun(run.ID); err == nil {
		for _, step := range steps {
			if step.Status == types.StepStatusPending {
				pending = append(pending, step.StepName)
			}
		}
	}
	verifiedHead, verified := e.reconcileTerminalRunHead(run)
	if !verified {
		verifiedHead = ""
	}
	prState := strings.ToLower(string(terminal.observation.State))
	if err := e.db.EndRunOnTerminalPR(run.ID, terminal.stepResultID, prState, status, reason, terminal.skipReason(), terminal.durationMS, terminal.parkedMS, verifiedHead); err != nil {
		failure := fmt.Errorf("end run after its PR was %s: %w", prState, err)
		if dbErr := e.db.CompleteRunAwaitingAgent(run.ID, terminal.parkedMS); dbErr != nil {
			slog.Warn("failed to complete awaiting-agent state in db", "step", terminal.step, "run", run.ID, "error", dbErr)
		}
		if dbErr := e.db.FailStep(terminal.stepResultID, failure.Error(), terminal.durationMS); dbErr != nil {
			slog.Warn("failed to mark step as failed in db", "step", terminal.step, "run", run.ID, "error", dbErr)
		}
		duration := terminal.durationMS
		e.emitStepEventWithFindingsAndError(ipc.EventStepCompleted, run, repo, terminal.step, string(types.StepStatusFailed), "", failure.Error(), &duration)
		return e.failRun(run, repo, failure)
	}
	duration := terminal.durationMS
	e.emitStepEventWithFindingsAndError(ipc.EventStepCompleted, run, repo, terminal.step, string(types.StepStatusSkipped), "", "", &duration)
	for _, name := range pending {
		e.emitStepEventWithFindingsAndError(ipc.EventStepCompleted, run, repo, name, string(types.StepStatusSkipped), "", "", nil)
	}
	if verified {
		run.HeadSHA = verifiedHead
	}
	run.Status = status
	run.PRState = &prState
	if reason != "" {
		run.Error = &reason
	}
	e.emitRunEvent(ipc.EventRunCompleted, run, repo)
	if reason != "" {
		slog.Info("ended parked run after its PR became terminal", "run", run.ID, "step", terminal.step, "pr_state", prState, "reason", reason)
		return terminal
	}
	if e.onPRMerged != nil {
		e.onPRMerged(context.Background(), run.ID)
	}
	return nil
}
