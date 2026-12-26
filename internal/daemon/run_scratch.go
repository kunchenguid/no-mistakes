package daemon

import (
	"fmt"
	"log/slog"
	"os"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/procreap"
	"github.com/kunchenguid/no-mistakes/internal/types"
	"github.com/kunchenguid/no-mistakes/internal/worktrees"
)

// cleanupOrphanRunScratch removes the scratch directories a crashed daemon left
// behind. A run removes its own when it ends (see RunManager.cleanupRunScratch),
// so only a crash or a failed removal leaves one. There is no retention window:
// scratch is disposable by contract, and a single one has reached 23 GiB.
//
// It must run after stale-run recovery, when every run still pending or running
// is one the daemon is about to resume. Those keep their directory, and so does
// a run whose status cannot be read. Processes standing in the rest are swept
// first, in one snapshot, for the reason procreap.SweepRunWorktree records.
func cleanupOrphanRunScratch(d *db.DB, p *paths.Paths) {
	entries, err := os.ReadDir(p.ScratchDir())
	if err != nil {
		return // directory may not exist yet, which is the normal case
	}
	var removable []procreap.Worktree
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		runID := entry.Name()
		run, err := d.GetRun(runID)
		if err != nil {
			slog.Warn("preserving run scratch: cannot read run", "run_id", runID, "error", err)
			continue
		}
		// procreap drops an entry with no repository, and the record of an
		// ejected repository's run is gone, so its directory needs a stand-in.
		repoID := "unknown"
		if run != nil {
			if run.Status == types.RunPending || run.Status == types.RunRunning {
				continue
			}
			repoID = run.RepoID
		}
		dir := p.RunScratchDir(runID)
		if reason := scratchEvidenceReason(d, p, dir, runID); reason != "" {
			slog.Warn("preserving run scratch", "run_id", runID, "path", dir, "reason", reason)
			continue
		}
		removable = append(removable, procreap.Worktree{Dir: dir, RepoID: repoID, RunID: runID})
	}
	sweepRunWorktrees(p.WorktreesDir(), removable, "scratch_cleanup")
	for _, scratch := range removable {
		removeRunScratch(scratch.Dir, scratch.RunID)
	}
}

// cleanupRunScratch terminates what still stands in a finished run's scratch
// directory and deletes it. It is separate from removeRunWorktree because
// keeping a worktree protects its index and working files, never disposable
// setups.
func (m *RunManager) cleanupRunScratch(repoID, runID string) {
	dir := m.paths.RunScratchDir(runID)
	procreap.SweepRunWorktree(m.paths.WorktreesDir(), repoID, runID, dir, "run_cleanup")
	m.removeUnclaimedRunScratch(runID)
}

// removeUnclaimedRunScratch deletes a finished run's scratch directory unless
// it holds evidence. Callers sweep its processes first.
func (m *RunManager) removeUnclaimedRunScratch(runID string) {
	dir := m.paths.RunScratchDir(runID)
	if reason := scratchEvidenceReason(m.db, m.paths, dir, runID); reason != "" {
		slog.Warn("preserving run scratch", "run_id", runID, "path", dir, "reason", reason)
		return
	}
	removeRunScratch(dir, runID)
}

// scratchEvidenceReason says why deleting a scratch directory could delete run
// evidence, or "" when it cannot. New runs never place evidence there
// (pinRunEvidenceDir), but earlier versions accepted it. Anything unreadable
// keeps the directory. A recorded directory that no longer exists protects
// nothing, so evidence retention also ends the protection.
func scratchEvidenceReason(d *db.DB, p *paths.Paths, dir, runID string) string {
	recorded, err := d.GetRunEvidenceDirs()
	if err != nil {
		return fmt.Sprintf("cannot read recorded evidence directories: %v", err)
	}
	for _, evidence := range recorded {
		if _, err := os.Lstat(evidence); os.IsNotExist(err) {
			continue
		}
		if evidencePlacementConflict(evidence, []string{dir}) != "" {
			return fmt.Sprintf("it overlaps recorded evidence %q", evidence)
		}
	}
	run, err := d.GetRun(runID)
	if err != nil {
		return fmt.Sprintf("cannot read run: %v", err)
	}
	if run != nil && run.EvidencePath() != "" {
		return ""
	}
	// A run from before evidence directories were recorded resolves through
	// the configured root.
	global, err := config.LoadGlobal(p.ConfigFile())
	if err != nil {
		return fmt.Sprintf("cannot read the configured evidence root: %v", err)
	}
	root := p.EvidenceRoot(config.Merge(global, &config.RepoConfig{}).Test.Evidence.LocalRoot)
	if evidencePlacementConflict(root, []string{dir}) != "" {
		return fmt.Sprintf("it overlaps the configured evidence root %q", root)
	}
	return ""
}

// removeRunScratch deletes one run's scratch directory. It is best effort: a
// failure costs disk until the next daemon start, never the run's result.
//
// An isolated home is exactly where a disposable build puts Go's read-only
// module cache, which worktrees.RemoveAll handles and os.RemoveAll does not.
func removeRunScratch(dir, runID string) {
	if err := worktrees.RemoveAll(dir); err != nil {
		slog.Warn("failed to remove run scratch directory", "path", dir, "run_id", runID, "error", err)
	}
}
