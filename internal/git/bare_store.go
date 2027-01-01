package git

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

// BareStoreWorktree is a linked worktree of a bare repository, the store. The
// store has no main working tree, so every worktree is a checkout of its own,
// yet all of them read the store's one config file, which is also where
// `git remote add` and `git remote set-url` write.
type BareStoreWorktree struct {
	GitDir   string // the worktree's own Git directory, <StoreDir>/worktrees/<id>
	StoreDir string
}

// FindBareStoreWorktree returns the bare-store worktree rooted at dir, or nil
// when dir is any other kind of checkout.
func FindBareStoreWorktree(ctx context.Context, dir string) (*BareStoreWorktree, error) {
	out, err := Run(ctx, dir, "rev-parse", "--absolute-git-dir", "--git-common-dir")
	if err != nil {
		return nil, err
	}
	gitDir, storeDir, ok := strings.Cut(out, "\n")
	if !ok {
		return nil, fmt.Errorf("unexpected git directories for %s: %q", dir, out)
	}
	if !filepath.IsAbs(storeDir) {
		storeDir = filepath.Join(dir, storeDir)
	}
	w := &BareStoreWorktree{GitDir: filepath.Clean(gitDir), StoreDir: filepath.Clean(storeDir)}
	if w.GitDir == w.StoreDir || filepath.Base(filepath.Dir(w.GitDir)) != "worktrees" {
		return nil, nil
	}
	// core.bare is in the shared file until enableWorktreeConfig moves it, so
	// reading both also recognizes a store whose move was interrupted.
	for _, file := range []string{w.sharedConfig(), w.storeConfig()} {
		bare, err := w.configValues(ctx, file, "--type=bool", "--get-all", "core.bare")
		if err != nil {
			return nil, err
		}
		if len(bare) > 0 && bare[len(bare)-1] == "true" {
			return w, nil
		}
	}
	return nil, nil
}

// sharedConfig is the config file every worktree of the store reads.
func (w *BareStoreWorktree) sharedConfig() string { return filepath.Join(w.StoreDir, "config") }

// storeConfig is the store's own per-worktree config file.
func (w *BareStoreWorktree) storeConfig() string {
	return filepath.Join(w.StoreDir, "config.worktree")
}

// ownConfig is this worktree's own per-worktree config file.
func (w *BareStoreWorktree) ownConfig() string { return filepath.Join(w.GitDir, "config.worktree") }

// config runs `git config` on exactly one file, so no value from another scope
// is read or written by mistake.
func (w *BareStoreWorktree) config(ctx context.Context, file string, args ...string) (string, error) {
	return Run(ctx, w.StoreDir, append([]string{"config", "--file", file}, args...)...)
}

// configValues returns the values a `git config` lookup finds in file, or none
// when the key or the file is absent (exit 1).
func (w *BareStoreWorktree) configValues(ctx context.Context, file string, args ...string) ([]string, error) {
	out, err := w.config(ctx, file, append([]string{"--null"}, args...)...)
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return nil, nil
		}
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(out, "\x00"), "\x00"), nil
}

// SharedRemoteURLs returns the literal URLs the store's shared config gives a
// remote. They apply to every worktree, on top of the worktree's own.
func (w *BareStoreWorktree) SharedRemoteURLs(ctx context.Context, name string) ([]string, error) {
	return w.configValues(ctx, w.sharedConfig(), "--get-all", "remote."+name+".url")
}

// OwnRemoteURLs returns the literal URLs this worktree's own config gives a
// remote. `git worktree add` copies that config from the worktree it runs in,
// so a URL here does not prove that it was written for this worktree.
func (w *BareStoreWorktree) OwnRemoteURLs(ctx context.Context, name string) ([]string, error) {
	return w.configValues(ctx, w.ownConfig(), "--get-all", "remote."+name+".url")
}

// SetOwnRemote points a remote at url for this worktree only. It drops push
// URLs from both files this worktree reads, because they would win over url.
func (w *BareStoreWorktree) SetOwnRemote(ctx context.Context, name, url string) error {
	if err := w.enableWorktreeConfig(ctx); err != nil {
		return err
	}
	if _, err := w.config(ctx, w.ownConfig(), "--replace-all", "remote."+name+".url", url); err != nil {
		return err
	}
	for _, file := range []string{w.ownConfig(), w.sharedConfig()} {
		if _, err := w.config(ctx, file, "--unset-all", "remote."+name+".pushurl"); err != nil && !isConfigKeyMissing(err) {
			return err
		}
	}
	_, err := w.config(ctx, w.ownConfig(), "--replace-all", "remote."+name+".fetch", "+refs/heads/*:refs/remotes/"+name+"/*")
	return err
}

// RemoveOwnRemote removes a remote from this worktree's own config.
func (w *BareStoreWorktree) RemoveOwnRemote(ctx context.Context, name string) error {
	_, err := w.config(ctx, w.ownConfig(), "--remove-section", "remote."+name)
	return err
}

// RemoveSharedRemote removes a remote from the store's shared config.
func (w *BareStoreWorktree) RemoveSharedRemote(ctx context.Context, name string) error {
	_, err := w.config(ctx, w.sharedConfig(), "--remove-section", "remote."+name)
	return err
}

// enableWorktreeConfig makes Git read each worktree's own config file.
//
// The order matters. With the extension on, a core.bare=true in the shared file
// applies to every linked worktree and breaks it ("must be run in a work
// tree"), so core.bare moves to the store's own file first and an interruption
// at any point leaves all worktrees usable. EnsureHooksPathIsolation is for
// gates: it enables the extension first and also pins core.hookspath.
func (w *BareStoreWorktree) enableWorktreeConfig(ctx context.Context) error {
	enabled, err := w.configValues(ctx, w.sharedConfig(), "--type=bool", "--get", "extensions.worktreeConfig")
	if err != nil {
		return err
	}
	bare, err := w.configValues(ctx, w.sharedConfig(), "--get-all", "core.bare")
	if err != nil {
		return err
	}
	if len(enabled) == 1 && enabled[0] == "true" && len(bare) == 0 {
		return nil
	}
	if _, err := Run(ctx, w.StoreDir, "config", "--worktree", "--get", "core.bare"); err != nil && isWorktreeConfigUnsupported(err) {
		return fmt.Errorf("worktrees of a bare repository need a Git with per-worktree config (2.20 or newer): %w", err)
	}
	if _, err := w.config(ctx, w.storeConfig(), "core.bare", "true"); err != nil {
		return fmt.Errorf("pin core.bare for the bare repository: %w", err)
	}
	if _, err := w.config(ctx, w.sharedConfig(), "--unset-all", "core.bare"); err != nil && !isConfigKeyMissing(err) {
		return fmt.Errorf("unset shared core.bare: %w", err)
	}
	if _, err := w.config(ctx, w.sharedConfig(), "extensions.worktreeConfig", "true"); err != nil {
		return fmt.Errorf("enable worktree config: %w", err)
	}
	return nil
}
