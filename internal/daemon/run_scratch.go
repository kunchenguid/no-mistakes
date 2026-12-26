package daemon

import (
	"log/slog"
	"os"

	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/procreap"
	"github.com/kunchenguid/no-mistakes/internal/types"
	"github.com/kunchenguid/no-mistakes/internal/worktrees"
)

// cleanupOrphanRunScratch removes the scratch directories a crashed daemon left
// behind. A run removes its own when it ends (see RunManager.removeRunWorktree),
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
		removable = append(removable, procreap.Worktree{Dir: p.RunScratchDir(runID), RepoID: repoID, RunID: runID})
	}
	sweepRunWorktrees(p.WorktreesDir(), removable, "scratch_cleanup")
	for _, scratch := range removable {
		removeRunScratch(scratch.Dir, scratch.RunID)
	}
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
