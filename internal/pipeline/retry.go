package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// ErrAgentInvocationFailed marks an error an agent invocation itself
// returned while its context was still live: the provider, the transport, or
// the agent process failed. A timeout, a cancellation, and anything a step
// concluded from a successful invocation's output never carry it.
var ErrAgentInvocationFailed = errors.New("agent invocation failed")

type agentInvocationFailure struct{ err error }

func (f *agentInvocationFailure) Error() string { return f.err.Error() }

func (f *agentInvocationFailure) Unwrap() error { return f.err }

func (f *agentInvocationFailure) Is(target error) bool { return target == ErrAgentInvocationFailed }

// invocationFailureAgent is the innermost step-agent decorator, so it sees the
// adapter's own error under the invocation's own context: a deadline or a
// cancellation has already ended that context by the time its error returns,
// which is how both stay unmarked.
type invocationFailureAgent struct {
	inner agent.Agent
}

func (a *invocationFailureAgent) Name() string { return a.inner.Name() }

func (a *invocationFailureAgent) Close() error { return a.inner.Close() }

func (a *invocationFailureAgent) Run(ctx context.Context, opts agent.RunOpts) (*agent.Result, error) {
	result, err := a.inner.Run(ctx, opts)
	if err == nil || ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return result, err
	}
	return result, &agentInvocationFailure{err: err}
}

func (a *invocationFailureAgent) SupportsSessionResume() bool {
	return agent.SupportsSessionResume(a.inner)
}

func (a *invocationFailureAgent) SupportsSessionProvider(provider string) bool {
	return agent.SupportsSessionProvider(a.inner, provider)
}

func (a *invocationFailureAgent) ReportsAgentAttempts() bool {
	return agent.ReportsAgentAttempts(a.inner)
}

func (a *invocationFailureAgent) NeutralizesGateInstructions() bool {
	return agent.NeutralizesGateInstructions(a.inner)
}

// RetryCheckpoint is the boundary a failed run continues from: its failed
// step restarts from the beginning, and the steps before it are carried.
type RetryCheckpoint struct {
	// Index is the failed step's position in the pipeline.
	Index int
	// Steps holds every step record of the failed run, in pipeline order.
	Steps []*db.StepResult
	// Round is the failed step's round that was in flight when it failed.
	Round int
	// Delivery marks the continuation of a run that already pushed.
	Delivery bool
	// Resume marks a rerun's continuation under rerun_resume
	// (PlanResumeCheckpoint).
	Resume bool
}

// CarriesTest reports whether the continuation carries the Test step.
func (c *RetryCheckpoint) CarriesTest() bool {
	for _, row := range c.Steps[:c.Index] {
		if row.StepName == types.StepTest {
			return true
		}
	}
	return false
}

// Failed is the failed step's record.
func (c *RetryCheckpoint) Failed() *db.StepResult { return c.Steps[c.Index] }

// Retry proofs PlanRetryCheckpoint can fail.
const (
	RetryProofCheckpoint    = "durable checkpoint"
	RetryProofCause         = "eligible failure"
	RetryProofEvidence      = "reusable evidence"
	RetryProofPublishedHead = "published head"
)

// RetryRefusal is a failed retry proof: which one, and why.
type RetryRefusal struct {
	Proof  string
	Reason string
}

func (r *RetryRefusal) Error() string { return r.Reason }

func refuseCheckpoint(proof, format string, args ...any) error {
	return &RetryRefusal{Proof: proof, Reason: fmt.Sprintf(format, args...)}
}

// PlanRetryCheckpoint proves that run's record names exactly one safe
// boundary to continue from, against the step sequence steps, and refuses
// with a *RetryRefusal naming the first proof that fails. The record must hold one row per step in
// that order: completed or skipped rows, then exactly one failed row, then
// rows that never ran. A run that never pushed continues only from a step
// that failed on an agent invocation error, and no carried row may be Test or
// a later step, because Test's evidence and every later step's work are not
// kept after a run ends. A run that pushed continues only its delivery (see
// planDeliveryCheckpoint).
func PlanRetryCheckpoint(database *db.DB, run *db.Run, steps []Step) (*RetryCheckpoint, error) {
	rows, failed, err := checkpointRows(database, run, steps)
	if err != nil {
		return nil, err
	}
	row := rows[failed]
	if run.LastPushedSHA != nil || run.PushGeneration != nil {
		return planDeliveryCheckpoint(database, run, rows, failed)
	}
	if row.FailureCause == nil || *row.FailureCause != db.StepFailureCauseAgentInvocation {
		return nil, refuseCheckpoint(RetryProofCause, "step %s did not fail on an agent invocation error (provider, transport, or agent process), so it is outside retry's scope: retry never continues an agent timeout, a cancellation, or a failure about the change itself; only eligible timeouts at the default agent budget may be retried inside the live run by the global `agent_crash_retries` setting; timeouts from configured budgets, including a non-default `agent_timeout` or tightened `review.agent_timeout`, stay final", row.StepName)
	}
	for _, carried := range rows[:failed] {
		if carried.StepName.Order() >= types.StepTest.Order() {
			return nil, refuseCheckpoint(RetryProofEvidence, "step %s failed after %s, and a continuation cannot carry %s or any later step because their evidence is not kept after a run ends", row.StepName, carried.StepName, types.StepTest)
		}
	}
	return failedStepCheckpoint(database, rows, failed)
}

// PlanResumeCheckpoint is PlanRetryCheckpoint for a rerun under the opt-in
// rerun_resume: a run that never pushed continues from a failed Review, Test,
// Document or Lint step whatever the cause. A run that pushed is never
// resumed, and neither is one with a skipped step, because a per-run skip is
// not recorded apart from the step's outcome.
func PlanResumeCheckpoint(database *db.DB, run *db.Run, steps []Step) (*RetryCheckpoint, error) {
	rows, failed, err := checkpointRows(database, run, steps)
	if err != nil {
		return nil, err
	}
	row := rows[failed]
	if run.LastPushedSHA != nil || run.PushGeneration != nil {
		return nil, refuseCheckpoint(RetryProofCause, "the run already pushed, so a rerun validates it from the start")
	}
	if !crashRetryStep(row.StepName) {
		return nil, refuseCheckpoint(RetryProofCause, "step %s failed, and a rerun resumes only from a failed %s, %s, %s or %s step", row.StepName, types.StepReview, types.StepTest, types.StepDocument, types.StepLint)
	}
	for _, step := range rows {
		if step.Status == types.StepStatusSkipped {
			return nil, refuseCheckpoint(RetryProofCheckpoint, "step %s was skipped, and a rerun cannot tell whether it would skip it too", step.StepName)
		}
	}
	checkpoint, err := failedStepCheckpoint(database, rows, failed)
	if err != nil {
		return nil, err
	}
	checkpoint.Resume = true
	return checkpoint, nil
}

func ProveResumeStamps(ctx context.Context, checkpoint *RetryCheckpoint, candidate *db.ValidationStamp, evidenceDir string) error {
	if candidate == nil || candidate.HeadSHA == "" || candidate.Destination == "" || candidate.BaseRef == "" || candidate.BaseSHA == "" || candidate.TrustedConfigSHA == "" || candidate.ConfigDigest == "" {
		return refuseCheckpoint(RetryProofCheckpoint, "replacement validation identity is unavailable")
	}
	for _, carried := range checkpoint.Steps[:checkpoint.Index] {
		var stamp db.ValidationStamp
		if carried.ValidationStamp == nil || json.Unmarshal([]byte(*carried.ValidationStamp), &stamp) != nil {
			return refuseCheckpoint(RetryProofCheckpoint, "step %s recorded no validation stamp", carried.StepName)
		}
		expected := *candidate
		var err error
		if carried.StepName == types.StepTest {
			expected.EvidenceDigest, err = EvidenceDigest(ctx, evidenceDir)
			if err != nil {
				return refuseCheckpoint(RetryProofEvidence, "the run's evidence cannot be read: %v", err)
			}
		}
		if stamp != expected {
			return refuseCheckpoint(RetryProofCheckpoint, "step %s validated a different head, destination, base, configuration or evidence", carried.StepName)
		}
	}
	return nil
}

// checkpointRows reads run's step record and proves its shape against steps:
// one row per step in order, completed or skipped rows, exactly one failed
// row, then rows that never ran. It returns the rows and the failed index.
func checkpointRows(database *db.DB, run *db.Run, steps []Step) ([]*db.StepResult, int, error) {
	rows, err := database.GetStepsByRun(run.ID)
	if err != nil {
		return nil, 0, fmt.Errorf("read the run's step records: %w", err)
	}
	if len(rows) != len(steps) {
		return nil, 0, refuseCheckpoint(RetryProofCheckpoint, "the run recorded %d steps but its pipeline has %d", len(rows), len(steps))
	}
	failed := -1
	for index, row := range rows {
		if row.StepName != steps[index].Name() {
			return nil, 0, refuseCheckpoint(RetryProofCheckpoint, "the run's step %d is %q, but the pipeline's is %q", index, row.StepName, steps[index].Name())
		}
		switch {
		case row.Status == types.StepStatusFailed:
			if failed >= 0 {
				return nil, 0, refuseCheckpoint(RetryProofCheckpoint, "steps %s and %s both failed", rows[failed].StepName, row.StepName)
			}
			failed = index
		case failed < 0 && row.Status != types.StepStatusCompleted && row.Status != types.StepStatusSkipped:
			return nil, 0, refuseCheckpoint(RetryProofCheckpoint, "step %s is %s before the failed step", row.StepName, row.Status)
		case failed >= 0 && row.Status != types.StepStatusPending && row.Status != types.StepStatusSkipped:
			return nil, 0, refuseCheckpoint(RetryProofCheckpoint, "step %s is %s after the failed step", row.StepName, row.Status)
		}
	}
	if failed < 0 {
		return nil, 0, refuseCheckpoint(RetryProofCheckpoint, "no step failed")
	}
	return rows, failed, nil
}

func failedStepCheckpoint(database *db.DB, rows []*db.StepResult, failed int) (*RetryCheckpoint, error) {
	row := rows[failed]
	rounds, err := database.GetRoundsByStep(row.ID)
	if err != nil {
		return nil, fmt.Errorf("read step %s rounds: %w", row.StepName, err)
	}
	return &RetryCheckpoint{Index: failed, Steps: rows, Round: len(rounds) + 1}, nil
}

// planDeliveryCheckpoint proves that a run which already pushed failed only
// in its delivery: the failed step is PR or CI, Push completed before it, and
// the run's head is still the head it pushed, so the continuation carries
// every validation step and never pushes. Whether the remote branch still has
// that head is the caller's proof, because only a fresh read can answer it.
// A CI step that already ran a fix round is refused, because the
// continuation would restart the auto_fix.ci budget that round spent.
func planDeliveryCheckpoint(database *db.DB, run *db.Run, rows []*db.StepResult, failed int) (*RetryCheckpoint, error) {
	row := rows[failed]
	if row.StepName != types.StepPR && row.StepName != types.StepCI {
		return nil, refuseCheckpoint(RetryProofCause, "the run already pushed, so only a failed %s or %s step can continue, but step %s failed", types.StepPR, types.StepCI, row.StepName)
	}
	pushed := false
	for _, carried := range rows[:failed] {
		if carried.StepName == types.StepPush {
			pushed = carried.Status == types.StepStatusCompleted
		}
	}
	if !pushed {
		return nil, refuseCheckpoint(RetryProofCheckpoint, "step %s did not complete before step %s failed", types.StepPush, row.StepName)
	}
	if run.LastPushedSHA == nil || run.PushActive || run.HeadSHA != *run.LastPushedSHA {
		return nil, refuseCheckpoint(RetryProofPublishedHead, "the run's head %s is not the head it last pushed", run.HeadSHA)
	}
	rounds, err := database.GetRoundsByStep(row.ID)
	if err != nil {
		return nil, fmt.Errorf("read step %s rounds: %w", row.StepName, err)
	}
	for _, round := range rounds {
		spentSelection := round.SelectionSource != nil && *round.SelectionSource == db.RoundSelectionSourceAutoFix
		if round.IsFixRound() || spentSelection {
			return nil, refuseCheckpoint(RetryProofEvidence, "step %s already ran fix round %d, and a continuation would restart its fix budget", row.StepName, round.Round)
		}
	}
	return &RetryCheckpoint{Index: failed, Steps: rows, Round: len(rounds) + 1, Delivery: true}, nil
}
