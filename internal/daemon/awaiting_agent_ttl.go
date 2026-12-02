package daemon

import (
	"context"
	"log/slog"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/types"
	"github.com/kunchenguid/no-mistakes/internal/worktrees"
)

// awaitingAgentTTLPoll is how often the daemon looks for runs parked past
// worktree.awaiting_agent_ttl. The limit is meant in hours or days, so a
// minute of slack is immaterial. A var so tests can shorten it.
var awaitingAgentTTLPoll = time.Minute

// expireAwaitingAgentRuns enforces the opt-in worktree.awaiting_agent_ttl
// (issue #1867) until the daemon stops. A run parked at a gate stays running,
// and worktree retention never reaps a running run, so a run whose driving
// agent is gone would otherwise hold its worktree forever. The global config
// is re-read every tick, so setting or clearing the limit needs no restart.
func (m *RunManager) expireAwaitingAgentRuns(ctx context.Context) {
	ticker := time.NewTicker(awaitingAgentTTLPoll)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if m.shuttingDown.Load() {
				return
			}
			global, err := config.LoadGlobal(m.paths.ConfigFile())
			if err != nil {
				slog.Debug("awaiting-agent ttl skipped: cannot load global config", "error", err)
				continue
			}
			m.cancelExpiredAwaitingAgentRuns(global.Worktree.AwaitingAgentTTL, now)
		}
	}
}

// cancelExpiredAwaitingAgentRuns cancels every run that has been parked
// awaiting the agent for longer than ttl, as an explicit cancel would, unless
// cancelling could lose work. A zero ttl is the default and does nothing.
func (m *RunManager) cancelExpiredAwaitingAgentRuns(ttl time.Duration, now time.Time) {
	if ttl <= 0 {
		m.awaitingAgentKept = nil
		return
	}
	active, err := m.db.ActiveRunWorktrees()
	if err != nil {
		slog.Warn("awaiting-agent ttl skipped: cannot list active runs", "error", err)
		return
	}
	kept := make(map[string]int64)
	for _, wt := range active {
		run, workDir, reason := m.expireAwaitingAgentRun(wt, ttl, now)
		if reason == "" {
			continue
		}
		since := *run.AwaitingAgentSince
		kept[run.ID] = since
		if m.awaitingAgentKept[run.ID] != since {
			slog.Warn("run parked past worktree.awaiting_agent_ttl kept running: cancelling it could lose work",
				"run_id", run.ID, "branch", run.Branch, "worktree", workDir, "reason", reason,
				"awaiting_since", time.Unix(since, 0).UTC().Format(time.RFC3339))
		}
	}
	m.awaitingAgentKept = kept
}

// expireAwaitingAgentRun cancels one run if it is still parked past ttl. It
// returns a non-empty reason, with the run and its worktree, when the run is
// past the limit but is kept because cancelling would remove a worktree
// holding work nothing else keeps.
func (m *RunManager) expireAwaitingAgentRun(wt db.RunWorktree, ttl time.Duration, now time.Time) (*db.Run, string, string) {
	// Hold off gate responses for the decision: a response already dispatched
	// has cleared the executor's waiting state (checked below), and one that
	// arrives later finds the run cancelled instead of racing the cancel.
	m.restart.gate.Lock()
	defer m.restart.gate.Unlock()

	run, err := m.db.GetRun(wt.RunID)
	if err != nil || run == nil || run.Status != types.RunRunning || run.AwaitingAgentSince == nil {
		return nil, "", ""
	}
	since := time.Unix(*run.AwaitingAgentSince, 0)
	if now.Sub(since) <= ttl {
		return nil, "", ""
	}
	m.mu.Lock()
	exec, live := m.executors[run.ID]
	m.mu.Unlock()
	if live && !exec.AwaitingApproval() {
		return nil, "", ""
	}

	workDir := worktrees.RecordedDir(m.paths, wt.Dir, wt.RepoID, wt.RunID)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// Cancelling removes the worktree with `git worktree remove --force`, so
	// both uncommitted changes and a head no ref reaches would be lost.
	// --untracked-files=all overrides a status.showUntrackedFiles=no setting
	// that would otherwise hide new files.
	status, err := git.Run(ctx, workDir, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return run, workDir, "cannot read the worktree status: " + err.Error()
	}
	if status != "" {
		return run, workDir, "the worktree has uncommitted changes"
	}
	if _, ok := anchorRunHead(ctx, workDir, run); !ok {
		return run, workDir, "the worktree head could not be kept reachable from a ref"
	}

	slog.Info("cancelling run parked past worktree.awaiting_agent_ttl",
		"run_id", run.ID, "branch", run.Branch, "awaiting_since", since.UTC().Format(time.RFC3339), "ttl", ttl.String())
	if err := m.cancelRun(run.ID, types.RunCancelReasonAwaitingAgentTimeout); err != nil {
		slog.Warn("failed to cancel run parked past worktree.awaiting_agent_ttl", "run_id", run.ID, "error", err)
		return run, workDir, "cancellation failed: " + err.Error()
	}
	return nil, "", ""
}
