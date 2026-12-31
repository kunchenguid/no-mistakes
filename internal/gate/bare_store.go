package gate

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/safeurl"
	"github.com/kunchenguid/no-mistakes/internal/worktrees"
)

// Each linked worktree of a bare repository has its own gate (issue #1982), so
// its no-mistakes remote lives in its own config, not in the shared one.

// gateOwnerPrefix starts the name of a file, in a worktree's own Git directory,
// that holds the path of a gate belonging to that worktree. The remote URL
// cannot prove that: Git copies it into a worktree added from inside this one,
// and a Git directory's name is reused after its worktree is removed. Git never
// copies these files, moves them along on `git worktree move`, and deletes them
// on `git worktree remove`. There is one file per gate, because two no-mistakes
// homes, often two OS accounts, can gate the same worktree.
const gateOwnerPrefix = "no-mistakes-owner-"

// ownedGates returns the gates owned by the worktree with this Git directory,
// keyed by the file that records each.
func ownedGates(gitDir string) map[string]string {
	entries, err := os.ReadDir(gitDir)
	if err != nil {
		return nil
	}
	gates := map[string]string{}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), gateOwnerPrefix) {
			continue
		}
		file := filepath.Join(gitDir, entry.Name())
		if data, err := os.ReadFile(file); err == nil {
			gates[file] = strings.TrimSuffix(string(data), "\n")
		}
	}
	return gates
}

// ownsGate reports whether the worktree with this Git directory owns bareDir.
func ownsGate(gitDir, bareDir string) bool {
	for _, gate := range ownedGates(gitDir) {
		if samePath(gate, bareDir) {
			return true
		}
	}
	return false
}

// homeGate returns the gate that the worktree with this Git directory owns in
// the home with this repos dir, or "".
func homeGate(gitDir, reposDir string) string {
	for _, gate := range ownedGates(gitDir) {
		if samePath(filepath.Dir(gate), reposDir) {
			return gate
		}
	}
	return ""
}

// recordGateOwner makes bareDir the worktree's one gate in its home and leaves
// what other homes recorded alone.
func recordGateOwner(gitDir, bareDir string) error {
	gate := worktrees.Canonical(bareDir)
	file := filepath.Join(gitDir, gateOwnerPrefix+repoID(gate))
	if err := os.WriteFile(file, []byte(gate+"\n"), 0o644); err != nil {
		return fmt.Errorf("record gate owner: %w", err)
	}
	for other, held := range ownedGates(gitDir) {
		if other != file && samePath(filepath.Dir(held), filepath.Dir(bareDir)) {
			if err := os.Remove(other); err != nil {
				return fmt.Errorf("drop replaced gate owner: %w", err)
			}
		}
	}
	return nil
}

// samePath compares paths across spellings of the no-mistakes home.
func samePath(a, b string) bool {
	return a == b || worktrees.Canonical(a) == worktrees.Canonical(b)
}

// liveGateOwner returns the folder of the store's worktree that owns bareDir
// and still exists, or "". It skips the worktree with Git directory except.
func liveGateOwner(storeDir, bareDir, except string) string {
	entries, err := os.ReadDir(filepath.Join(storeDir, "worktrees"))
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		gitDir := filepath.Join(storeDir, "worktrees", entry.Name())
		if entry.Name() == filepath.Base(except) || !ownsGate(gitDir, bareDir) {
			continue
		}
		// gitdir names the worktree's .git file, relative to gitDir when
		// worktree.useRelativePaths is set.
		data, err := os.ReadFile(filepath.Join(gitDir, "gitdir"))
		if err != nil {
			continue
		}
		dotGit := filepath.FromSlash(strings.TrimSpace(string(data)))
		if !filepath.IsAbs(dotGit) {
			dotGit = filepath.Join(gitDir, dotGit)
		}
		if _, err := os.Stat(dotGit); err == nil {
			return filepath.Dir(dotGit)
		}
	}
	return ""
}

// wireBareStoreWorktree makes bareDir the worktree's own gate. The owner file
// comes last, so an interrupted init never claims a gate it did not wire.
func wireBareStoreWorktree(ctx context.Context, worktree *git.BareStoreWorktree, bareDir string) error {
	if err := worktree.SetOwnRemote(ctx, RemoteName, bareDir); err != nil {
		return err
	}
	return recordGateOwner(worktree.GitDir, bareDir)
}

// unwireBareStoreWorktree undoes the wiring to bareDir, including the shared
// remote an older version wrote, and leaves wiring to any other gate alone.
func unwireBareStoreWorktree(ctx context.Context, worktree *git.BareStoreWorktree, bareDir string) {
	if urls, err := worktree.OwnRemoteURLs(ctx, RemoteName); err == nil && len(urls) == 1 && samePath(urls[0], bareDir) {
		_ = worktree.RemoveOwnRemote(ctx, RemoteName)
	}
	if urls, err := worktree.SharedRemoteURLs(ctx, RemoteName); err == nil && len(urls) == 1 && samePath(urls[0], bareDir) {
		_ = worktree.RemoveSharedRemote(ctx, RemoteName)
	}
	for file, gate := range ownedGates(worktree.GitDir) {
		if samePath(gate, bareDir) {
			_ = os.Remove(file)
		}
	}
}

// refuseMovedWorktreesGate refuses to act on the gate recorded for repo's path
// when it belongs to a worktree that moved away and this one took its place.
func refuseMovedWorktreesGate(d *db.DB, worktree *git.BareStoreWorktree, repo *db.Repo, bareDir string) error {
	owner := liveGateOwner(worktree.StoreDir, bareDir, worktree.GitDir)
	if owner == "" || ownsGate(worktree.GitDir, bareDir) {
		return nil
	}
	atOwner, err := d.GetRepoByPath(owner)
	if err != nil {
		return fmt.Errorf("look up gate of %s: %w", owner, err)
	}
	if atOwner != nil && atOwner.ID != repo.ID {
		return fmt.Errorf("gate %s is recorded for %s but belongs to the worktree now at %s, a path still registered for another gate (%s)\n\n"+
			"Move this worktree to an unused path with `git worktree move` and run `no-mistakes init` there, then run it in %s",
			bareDir, repo.WorkingPath, owner, filepath.Join(filepath.Dir(bareDir), atOwner.ID+".git"), owner)
	}
	return fmt.Errorf("gate %s is recorded for %s but belongs to the worktree now at %s\n\n"+
		"Run `no-mistakes init` in %s first, so its gate and run history follow it, then retry here",
		bareDir, repo.WorkingPath, owner, owner)
}

// bareStoreWorktreeRepo returns the existing record for a worktree of a bare
// store, or nil for a fresh init. registered is the record found by path. Only
// the worktree's own owner file proves that it moved here from another path.
func bareStoreWorktreeRepo(ctx context.Context, d *db.DB, p *paths.Paths, worktree *git.BareStoreWorktree, absRoot string, registered *db.Repo) (*db.Repo, error) {
	var owned *db.Repo
	if gateDir := homeGate(worktree.GitDir, p.ReposDir()); gateDir != "" {
		var err error
		if owned, err = d.GetRepo(strings.TrimSuffix(filepath.Base(gateDir), ".git")); err != nil {
			return nil, fmt.Errorf("look up relocated repo: %w", err)
		}
	}
	if registered != nil {
		if err := refuseMovedWorktreesGate(d, worktree, registered, p.RepoDir(registered.ID)); err != nil {
			return nil, err
		}
		if owned != nil && owned.ID != registered.ID {
			return nil, fmt.Errorf("this worktree moved here from %s, but %s is still registered for another gate (%s)\n\n"+
				"To drop that old gate and its run history, run `no-mistakes eject` here, then re-run init",
				owned.WorkingPath, absRoot, p.RepoDir(registered.ID))
		}
		return registered, nil
	}
	if owned == nil {
		return nil, nil
	}
	if recorded, err := git.FindBareStoreWorktree(ctx, owned.WorkingPath); err == nil && recorded != nil {
		if recorded.GitDir == worktree.GitDir {
			return nil, fmt.Errorf("%s is a copy of the worktree %s and shares its Git directory %s, so they cannot have separate gates\n\n"+
				"Create the second worktree with `git worktree add` instead", absRoot, owned.WorkingPath, worktree.GitDir)
		}
		if !samePath(recorded.StoreDir, worktree.StoreDir) && liveGateOwner(recorded.StoreDir, p.RepoDir(owned.ID), "") != "" {
			// A copied store: the other worktree keeps the gate.
			return nil, nil
		}
	}
	migrated, err := d.UpdateRepoWorkingPath(owned.ID, absRoot)
	if err != nil {
		return nil, fmt.Errorf("migrate repo working path: %w", err)
	}
	slog.Info("gate reattached after worktree move", "repo_id", owned.ID, "old_path", owned.WorkingPath, "new_path", absRoot)
	return migrated, nil
}

// releaseSharedGateRemote removes the gate remote an older version wrote to the
// store's shared config, where it would be a second push URL of every worktree.
// The worktree it was written for keeps it, in its own config. A shared URL
// that is not one of this home's gates is left for ensureWorkingRemote to judge.
func releaseSharedGateRemote(ctx context.Context, d *db.DB, p *paths.Paths, worktree *git.BareStoreWorktree) error {
	urls, err := worktree.SharedRemoteURLs(ctx, RemoteName)
	if err != nil {
		return fmt.Errorf("read shared gate remote: %w", err)
	}
	if len(urls) != 1 || filepath.Dir(urls[0]) != p.ReposDir() {
		return nil
	}
	gateDir := urls[0]
	repo, err := d.GetRepo(strings.TrimSuffix(filepath.Base(gateDir), ".git"))
	if err != nil {
		return fmt.Errorf("look up shared gate remote: %w", err)
	}
	if repo != nil && liveGateOwner(worktree.StoreDir, gateDir, "") == "" {
		owner, err := git.FindBareStoreWorktree(ctx, repo.WorkingPath)
		if err == nil && owner != nil && owner.StoreDir == worktree.StoreDir && homeGate(owner.GitDir, p.ReposDir()) == "" {
			if err := wireBareStoreWorktree(ctx, owner, gateDir); err != nil {
				return fmt.Errorf("move shared gate remote to %s: %w", repo.WorkingPath, err)
			}
		}
	}
	if err := worktree.RemoveSharedRemote(ctx, RemoteName); err != nil {
		return fmt.Errorf("remove shared gate remote: %w", err)
	}
	return nil
}

// CheckPushTarget refuses a push from workDir when its no-mistakes remote
// reaches any gate but bareDir, the one registered for this checkout. It judges
// the URLs Git resolves, because two homes sharing one .git reach their own
// gates through url.insteadOf. The remote can also be missing: init in one
// worktree of a bare store removes the shared remote an older version wrote,
// which its siblings may still have relied on.
func CheckPushTarget(ctx context.Context, workDir, bareDir string) error {
	out, err := git.Run(ctx, workDir, "remote", "get-url", "--push", "--all", RemoteName)
	if err != nil {
		return fmt.Errorf("this checkout has no usable %q remote: %w\n\n"+
			"Run `no-mistakes init` here to set it up, then retry", RemoteName, err)
	}
	for _, url := range strings.Split(out, "\n") {
		if !samePath(url, bareDir) {
			return fmt.Errorf("remote %q pushes to %s, but the gate of this checkout is %s\n\n"+
				"Run `no-mistakes init` here to repair the remote, then retry",
				RemoteName, safeurl.RedactText(url), bareDir)
		}
	}
	return nil
}

// CheckRecordedCheckout refuses a push to bareDir when the checkout recorded
// for it has moved away: the run would work for the wrong folder. The gate does
// not learn which folder a push came from, so a push from a worktree that
// merely inherited its remote is not caught while the recorded one is in place.
func CheckRecordedCheckout(ctx context.Context, repo *db.Repo, bareDir string) error {
	refuse := func(reason string) error {
		return fmt.Errorf("gate %s is recorded for %s, but %s\n\n"+
			"Run `no-mistakes init` in the folder you are pushing from, then push again",
			bareDir, repo.WorkingPath, reason)
	}
	if _, err := os.Stat(repo.WorkingPath); os.IsNotExist(err) {
		return refuse("that folder no longer exists")
	}
	worktree, err := git.FindBareStoreWorktree(ctx, repo.WorkingPath)
	if err != nil || worktree == nil {
		// A checkout the daemon may not read is no evidence of a move.
		return nil
	}
	if ownsGate(worktree.GitDir, bareDir) {
		return nil
	}
	if homeGate(worktree.GitDir, filepath.Dir(bareDir)) != "" || liveGateOwner(worktree.StoreDir, bareDir, "") != "" {
		return refuse("the worktree there does not own it")
	}
	// Nothing records an owner. An older version wired this gate through the
	// shared remote or another home's, but a URL in the worktree's own config
	// without an owner file was copied from another worktree.
	urls, err := worktree.OwnRemoteURLs(ctx, RemoteName)
	if err != nil {
		return fmt.Errorf("read gate remote of %s: %w", repo.WorkingPath, err)
	}
	for _, url := range urls {
		if samePath(url, bareDir) {
			return refuse("the worktree there only inherited its remote")
		}
	}
	return nil
}
