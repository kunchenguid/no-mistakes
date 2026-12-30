package pipeline

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/custody"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/scm"
	"github.com/kunchenguid/no-mistakes/internal/scm/plugin"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// parkedPRTerminal reports that the run's PR merged or closed outside the run
// while a gate of a step without its own reconciler was parked (issue #1914).
// It travels as an error so both callers of the parked wait reach failRun,
// which cancels the run through cancelParkedRunOnTerminalPR. It never goes
// through the parked step's success path: completing Review would approve a
// head it never finished reviewing, so even a merge at the run's own head
// cancels rather than completes.
type parkedPRTerminal struct {
	step         types.StepName
	state        scm.PRState
	verifiedHead string
	stepResultID string
	durationMS   int64
	parkedMS     int64
}

func (t *parkedPRTerminal) Error() string {
	if t.state == scm.PRStateMerged {
		return types.RunCancelReasonPRMergedWhileParked
	}
	return types.RunCancelReasonPRClosedWhileParked
}

// unfinishedGitOperations are the state files Git leaves while a rebase,
// merge, cherry-pick, revert, or bisect is in progress.
var unfinishedGitOperations = []string{"rebase-merge", "rebase-apply", "MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "BISECT_LOG", "sequencer"}

// ErrParkedPRStateUnresolved is the observer's answer for a PR state that is
// neither open, merged, nor closed (for example GitLab's transient locked).
var ErrParkedPRStateUnresolved = errors.New("unresolved PR state")

// errParkedPrepareTimedOut keeps the gate parked when the work-preservation
// checks do not finish within gate_reconcile_timeout.
var errParkedPrepareTimedOut = errors.New("the work-preservation checks did not finish within gate_reconcile_timeout")

// ParkedPRReadError is a failed parked-gate PR read. Its message is the
// operation and an error class only, never the provider's own text: provider
// output can carry credential-bearing URLs (a plugin's rejected PR URL), and
// this message reaches the step log, the IPC log stream, and the daemon log.
type ParkedPRReadError struct {
	Op  string
	Err error
}

func (e *ParkedPRReadError) Error() string { return e.Op + ": " + parkedPRErrorClass(e.Err) }
func (e *ParkedPRReadError) Unwrap() error { return e.Err }

func parkedPRErrorClass(err error) string {
	switch {
	case err == nil:
		return "no error"
	case errors.Is(err, ErrParkedPRStateUnresolved):
		return "unresolved PR state"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, plugin.ErrTimeout):
		return "timed out"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, plugin.ErrProtocol):
		return "provider protocol violation"
	default:
		return "provider error"
	}
}

// parkedPRLogText is the only text a parked-gate PR read failure logs.
func parkedPRLogText(err error) string {
	var read *ParkedPRReadError
	if errors.As(err, &read) {
		return read.Error()
	}
	return "read PR state: " + parkedPRErrorClass(err)
}

// parkedGatePRObserver returns the observer that watches the run's PR while
// step's gate is parked, or nil when the gate keeps today's plain wait: the
// step reconciles its own gate (CI, unchanged), the run has no PR URL, this run
// never published to the PR (an inherited URL alone is not this run's PR), or
// the gate holds a finding no automatic path may resolve - a protected-path
// refusal, an open review question, or an unreadable question history.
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
	recorded, err := e.db.GetRun(sctx.Run.ID)
	if err != nil || recorded == nil || recorded.LastPushedSHA == nil || strings.TrimSpace(*recorded.LastPushedSHA) == "" {
		return nil
	}
	for _, candidate := range e.steps {
		if observer, ok := candidate.(ParkedGatePRObserver); ok {
			return observer
		}
	}
	return nil
}

// UnsavedWorktreeWork returns an error when dir holds work that removing it
// would lose: a tracked, untracked, or ignored change, or an unfinished Git
// operation. A state it cannot read is an error too. The parked-gate cancel
// checks it before it ends a run, and the daemon checks it again before it
// removes that run's worktree.
//
// Its errors are fixed messages that never wrap command output, because they
// are logged.
func UnsavedWorktreeWork(ctx context.Context, dir string) error {
	status, err := git.Run(ctx, dir, "status", "--porcelain", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return errors.New("could not read the worktree status")
	}
	if strings.TrimSpace(status) != "" {
		return errors.New("the worktree has uncommitted changes")
	}
	// The crash-retry check's predicate: ignored files can hold an agent's
	// partial work.
	if dirty, err := worktreeHasPossibleAgentWork(ctx, dir); err != nil {
		return errors.New("could not read the worktree status")
	} else if dirty {
		return errors.New("the worktree has ignored files that may hold agent work")
	}
	for _, name := range unfinishedGitOperations {
		path, err := git.Run(ctx, dir, "rev-parse", "--git-path", name)
		if err != nil {
			return fmt.Errorf("could not locate %s", name)
		}
		path = strings.TrimSpace(path)
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		if _, err := os.Stat(path); err == nil {
			return fmt.Errorf("the worktree has an unfinished Git operation (%s)", name)
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("could not inspect %s", name)
		}
	}
	return nil
}

// checkParkedRunCancel decides, while the gate claim is held, whether the run
// can be cancelled without losing work, and returns the recorded run and its
// verified worktree head. Unsaved work or an unverifiable head keeps the run
// parked. It writes nothing, so the claim can abandon it at the deadline.
func (e *Executor) checkParkedRunCancel(ctx context.Context, run *db.Run) (*db.Run, string, error) {
	if e.parkedPrepareHook != nil {
		e.parkedPrepareHook(ctx)
	}
	if strings.TrimSpace(e.workDir) == "" {
		return nil, "", errors.New("the run has no worktree to verify")
	}
	if err := UnsavedWorktreeWork(ctx, e.workDir); err != nil {
		return nil, "", err
	}
	if run == nil {
		return nil, "", errors.New("the run head could not be verified")
	}
	recordedRun, err := e.db.GetRun(run.ID)
	if err != nil || recordedRun == nil {
		return nil, "", errors.New("the run head could not be verified")
	}
	recorded, head, verified := e.verifyTerminalRunHead(ctx, recordedRun)
	if !verified {
		return nil, "", errors.New("the run head could not be verified")
	}
	return recorded, head, nil
}

// pinParkedRunHead keeps an unpublished head (for example the CI conflict
// repair that restarted Review) on the run's recovery ref.
// `no-mistakes axi sync --recover` returns it when its custody checks pass;
// blocked_recover_diverged leaves the commit on the ref for manual reconciliation.
// If the pin cannot be written, the run stays parked.
func (e *Executor) pinParkedRunHead(ctx context.Context, recorded *db.Run, head string) error {
	attemptCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), terminalHeadTimeout)
	preserved := e.preserveUnpublishedTerminalHead(attemptCtx, recorded, head)
	cancel()
	if preserved {
		return nil
	}
	checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), terminalHeadTimeout)
	defer cancel()
	target, exists, err := git.DirectRefTarget(checkCtx, e.workDir, custody.RecoveryRef(recorded.ID))
	if err != nil {
		return errors.New("the recovery-ref write ended, but its result could not be verified; the gate remains parked")
	}
	if !exists || target != head {
		return errors.New("the run head could not be preserved")
	}
	return nil
}

// checkParkedGatePR reads the run's PR for a parked non-CI gate and claims the
// gate when the PR merged or closed and the run can be cancelled without losing
// work. Every other result - open, unreadable, or not safe to cancel - logs and
// leaves the gate parked for the next interval.
func (e *Executor) checkParkedGatePR(ctx context.Context, observer ParkedGatePRObserver, step Step, sctx *StepContext) *parkedPRTerminal {
	timeout := e.gateReconcileTimeout
	if timeout <= 0 {
		timeout = defaultGateReconcileTimeout
	}
	attemptCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// detail must be safe to log: parkedPRLogText for a read, or one of the
	// fixed prepare messages.
	logWarning := func(message, detail string) {
		if ctx.Err() != nil {
			return
		}
		if sctx.Log != nil {
			sctx.Log(fmt.Sprintf("warning: %s parked %s gate; preserving it: %s", message, step.Name(), detail))
		} else {
			slog.Warn(message+" parked approval gate; preserving it", "step", step.Name(), "error", detail)
		}
	}
	copyCtx := *sctx
	copyCtx.Ctx = attemptCtx
	state, err := observer.ObserveParkedGatePR(&copyCtx)
	if err != nil {
		logWarning("could not check the PR of the", parkedPRLogText(err))
		return nil
	}
	if state != scm.PRStateMerged && state != scm.PRStateClosed {
		return nil
	}
	terminal := &parkedPRTerminal{step: step.Name(), state: state}
	var recorded *db.Run
	claimed, err := e.claimGateForTerminalPR(attemptCtx, func(checkCtx context.Context) (err error) {
		recorded, terminal.verifiedHead, err = e.checkParkedRunCancel(checkCtx, sctx.Run)
		return err
	}, func() error {
		return e.pinParkedRunHead(ctx, recorded, terminal.verifiedHead)
	})
	if err != nil {
		logWarning(fmt.Sprintf("PR is %s, but not cancelling the", strings.ToLower(string(state))), err.Error())
		return nil
	}
	if !claimed {
		return nil
	}
	if sctx.Log != nil {
		sctx.Log(fmt.Sprintf("PR is %s outside the run; cancelling the run parked at %s", strings.ToLower(string(state)), step.Name()))
	}
	return terminal
}

// claimGateForTerminalPR claims the parked gate only if check and then pin
// succeed while the claim is held, so an operator response that arrives first
// always wins and a refusal leaves the gate parked and answerable. check must
// be read-only: it runs under ctx, and the claim gives up when ctx ends even if
// check is stalled in a call that does not honor it (a file stat, a database
// read). pin writes the recovery ref, so the claim always waits for its result;
// pin bounds itself.
func (e *Executor) claimGateForTerminalPR(ctx context.Context, check func(context.Context) error, pin func() error) (claimed bool, err error) {
	if e.gateClaimGuard != nil {
		release, ok := e.gateClaimGuard()
		if !ok {
			return false, nil
		}
		defer release()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.waiting {
		return false, nil
	}
	if !e.parkedPrepareActive.CompareAndSwap(false, true) {
		return false, nil
	}
	done := make(chan error, 1)
	go func() {
		defer e.parkedPrepareActive.Store(false)
		done <- check(ctx)
	}()
	select {
	case err := <-done:
		if err != nil {
			return false, err
		}
	case <-ctx.Done():
		select {
		case err := <-done:
			if err != nil {
				return false, err
			}
		default:
			return false, errParkedPrepareTimedOut
		}
	}
	if err := pin(); err != nil {
		return false, err
	}
	e.waiting = false
	e.waitingStep = ""
	e.waitingFindings = ""
	e.waitingStepResultID = ""
	return true, nil
}

// cancelParkedRunOnTerminalPR ends the run for a terminal PR observed at a
// parked non-CI gate. The parked step fails with the cancel reason (the step
// did not pass) and the run is cancelled, in one transaction.
func (e *Executor) cancelParkedRunOnTerminalPR(run *db.Run, repo *db.Repo, terminal *parkedPRTerminal) error {
	reason := terminal.Error()
	prState := strings.ToLower(string(terminal.state))
	duration := terminal.durationMS
	if err := e.db.CancelParkedRunOnTerminalPR(run.ID, terminal.stepResultID, prState, reason, terminal.durationMS, terminal.parkedMS, terminal.verifiedHead); err != nil {
		failure := fmt.Errorf("cancel run after its PR was %s: %w", prState, err)
		if dbErr := e.db.FailStep(terminal.stepResultID, failure.Error(), terminal.durationMS); dbErr != nil {
			slog.Warn("failed to mark step as failed in db", "step", terminal.step, "run", run.ID, "error", dbErr)
		}
		if dbErr := e.db.CompleteRunAwaitingAgent(run.ID, terminal.parkedMS); dbErr != nil {
			slog.Warn("failed to complete awaiting-agent state in db", "step", terminal.step, "run", run.ID, "error", dbErr)
		}
		e.emitStepEventWithFindingsAndError(ipc.EventStepCompleted, run, repo, terminal.step, string(types.StepStatusFailed), "", failure.Error(), &duration)
		return e.failRun(run, repo, failure)
	}
	e.emitStepEventWithFindingsAndError(ipc.EventStepCompleted, run, repo, terminal.step, string(types.StepStatusFailed), "", reason, &duration)
	if terminal.verifiedHead != "" {
		run.HeadSHA = terminal.verifiedHead
	}
	run.Status = types.RunCancelled
	run.Error = &reason
	run.PRState = &prState
	e.emitRunEvent(ipc.EventRunCompleted, run, repo)
	slog.Info("cancelled parked run after its PR became terminal", "run", run.ID, "step", terminal.step, "pr_state", prState)
	return terminal
}
