package gate

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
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

// ownerStoreFile names a file in a gate that holds the path of the bare store
// its owner belongs to. It only says where to look for the owner file: once the
// owner moved away, its old path may hold a checkout from anywhere.
const ownerStoreFile = "no-mistakes-owner-store"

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
	store := worktrees.Canonical(filepath.Dir(filepath.Dir(gitDir)))
	// A gate missing on disk gets this file when init recreates it.
	if err := os.WriteFile(filepath.Join(gate, ownerStoreFile), []byte(store+"\n"), 0o644); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("record store of gate owner: %w", err)
	}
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

// urlNamesGate reports whether a Git URL is bareDir, as a path or as a file URL
// without a host, whose path Git percent-decodes.
func urlNamesGate(gitURL, bareDir string) bool {
	if path, ok := strings.CutPrefix(gitURL, "file:///"); ok {
		path, err := url.PathUnescape(path)
		if err != nil {
			return false
		}
		if path = filepath.FromSlash(path); filepath.VolumeName(path) == "" {
			path = string(filepath.Separator) + path
		}
		return samePath(path, bareDir)
	}
	return samePath(gitURL, bareDir)
}

// readGitLink returns the path held by a worktree's .git file or by the gitdir
// file in its Git directory, or "" when file is neither. The path is relative
// to file's folder when worktree.useRelativePaths is set.
func readGitLink(file string) string {
	data, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	link := filepath.FromSlash(strings.TrimSpace(strings.TrimPrefix(string(data), "gitdir:")))
	if link != "" && !filepath.IsAbs(link) {
		link = filepath.Join(filepath.Dir(file), link)
	}
	return link
}

// liveGateOwner returns the folder and Git directory of the worktree that owns
// bareDir and still exists, or "". It looks in the store the gate recorded and
// in storeDir, which covers a store that was renamed; storeDir may be "".
func liveGateOwner(storeDir, bareDir string) (folder, gitDir string) {
	recorded, _ := os.ReadFile(filepath.Join(bareDir, ownerStoreFile))
	for _, store := range []string{strings.TrimSuffix(string(recorded), "\n"), storeDir} {
		if store == "" {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(store, "worktrees"))
		if err != nil {
			continue
		}
		for _, entry := range entries {
			gitDir := filepath.Join(store, "worktrees", entry.Name())
			if !ownsGate(gitDir, bareDir) {
				continue
			}
			// The folder may hold another checkout by now, so its .git file
			// must link back.
			dotGit := readGitLink(filepath.Join(gitDir, "gitdir"))
			if dotGit != "" && samePath(readGitLink(dotGit), gitDir) {
				return filepath.Dir(dotGit), gitDir
			}
		}
	}
	return "", ""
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
	if urls, err := worktree.OwnRemoteURLs(ctx, RemoteName); err == nil && len(urls) == 1 && urlNamesGate(urls[0], bareDir) {
		_ = worktree.RemoveOwnRemote(ctx, RemoteName)
	}
	if urls, err := worktree.SharedRemoteURLs(ctx, RemoteName); err == nil && len(urls) == 1 && urlNamesGate(urls[0], bareDir) {
		_ = worktree.RemoveSharedRemote(ctx, RemoteName)
	}
	for file, gate := range ownedGates(worktree.GitDir) {
		if samePath(gate, bareDir) {
			_ = os.Remove(file)
		}
	}
}

// refuseMovedWorktreesGate refuses to act on the gate recorded for repo's path
// when it belongs to a worktree that moved away and this checkout took its
// place. worktree is nil when this checkout is not a worktree of a bare store.
func refuseMovedWorktreesGate(d *db.DB, worktree *git.BareStoreWorktree, repo *db.Repo, bareDir string) error {
	storeDir := ""
	if worktree != nil {
		if ownsGate(worktree.GitDir, bareDir) {
			return nil
		}
		storeDir = worktree.StoreDir
	}
	owner, _ := liveGateOwner(storeDir, bareDir)
	if owner == "" {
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
	recordedStore := ""
	if recorded, err := git.FindBareStoreWorktree(ctx, owned.WorkingPath); err == nil && recorded != nil {
		if recorded.GitDir == worktree.GitDir {
			return nil, fmt.Errorf("%s is a copy of the worktree %s and shares its Git directory %s, so they cannot have separate gates\n\n"+
				"Create the second worktree with `git worktree add` instead", absRoot, owned.WorkingPath, worktree.GitDir)
		}
		recordedStore = recorded.StoreDir
	}
	if _, owner := liveGateOwner(recordedStore, p.RepoDir(owned.ID)); owner != "" && !samePath(owner, worktree.GitDir) {
		// A copied store: the other worktree keeps the gate.
		return nil, nil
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
	if folder, _ := liveGateOwner(worktree.StoreDir, gateDir); repo != nil && folder == "" {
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
		if !urlNamesGate(url, bareDir) {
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
	if err != nil {
		// A checkout the daemon may not read is no evidence of a move.
		return nil
	}
	if worktree == nil {
		if owner, _ := liveGateOwner("", bareDir); owner != "" {
			return refuse("the checkout there does not own it")
		}
		return nil
	}
	if ownsGate(worktree.GitDir, bareDir) {
		return nil
	}
	owner, _ := liveGateOwner(worktree.StoreDir, bareDir)
	if owner != "" || homeGate(worktree.GitDir, filepath.Dir(bareDir)) != "" {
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
		if urlNamesGate(url, bareDir) {
			return refuse("the worktree there only inherited its remote")
		}
	}
	return nil
}
