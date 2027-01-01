package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/safeurl"
	"github.com/kunchenguid/no-mistakes/internal/shellenv"
	"github.com/kunchenguid/no-mistakes/internal/winproc"
)

// EmptyTreeSHA is the well-known SHA of an empty tree in git.
// Used as a base when there is no prior commit to diff against.
const EmptyTreeSHA = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// IsZeroSHA returns true if the SHA is the null/zero ref that git uses for
// new or deleted branches (40 zeros).
func IsZeroSHA(sha string) bool {
	return sha == "0000000000000000000000000000000000000000"
}

// Run executes a git command in the given directory and returns trimmed stdout.
// Returns an error that includes the command and stderr on failure.
//
// When dir is itself a bare repository (a gate repo), the repo is named
// explicitly via --git-dir instead of relying on cwd-based discovery, which
// safe.bareRepository=explicit forbids. Agent harnesses (e.g. Claude Code)
// and hardened CI inject that setting, so gate operations must never depend
// on discovering a bare repo from the working directory (issue #362).
func Run(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := RunRaw(ctx, dir, args...)
	return strings.TrimSpace(string(out)), err
}

// RunRaw executes a git command and returns stdout without modifying its bytes.
func RunRaw(ctx context.Context, dir string, args ...string) ([]byte, error) {
	if isBareGitDir(dir) {
		return runInDirWithEnvRaw(ctx, dir, nil, append([]string{"--git-dir=" + dir}, args...)...)
	}
	return runInDirWithEnvRaw(ctx, dir, nil, args...)
}

// RunWithInput executes a git command with exact standard input and returns
// trimmed stdout. It carries the same bare-repository handling as Run.
func RunWithInput(ctx context.Context, dir, input string, args ...string) (string, error) {
	return RunWithEnvAndInput(ctx, dir, nil, input, args...)
}

// RunBare executes Git against exactly bareDir. Unlike Run, it never falls
// back to cwd-based repository discovery when bareDir is malformed. Gate
// recovery uses this after structural validation so an invalid directory under
// NM_HOME cannot discover or mutate an ancestor worktree.
func RunBare(ctx context.Context, bareDir string, args ...string) (string, error) {
	if bareDir == "" {
		return "", fmt.Errorf("bare git directory is empty")
	}
	return runInDir(ctx, bareDir, append([]string{"--git-dir=" + bareDir}, args...)...)
}

// RunWithEnv is Run with extra KEY=VALUE entries appended to the git
// environment. Later entries win, so a caller can override anything
// NonInteractiveEnv sets. It exists for plumbing that is configured only
// through the environment - GIT_INDEX_FILE for a scratch index, the
// GIT_AUTHOR_*/GIT_COMMITTER_* identity for commit-tree - and carries the same
// bare-repository handling as Run.
func RunWithEnv(ctx context.Context, dir string, extraEnv []string, args ...string) (string, error) {
	return RunWithEnvAndInput(ctx, dir, extraEnv, "", args...)
}

// RunWithEnvAndInput combines RunWithInput's exact stdin with RunWithEnv's
// environment overrides and the same explicit bare-repository handling.
func RunWithEnvAndInput(ctx context.Context, dir string, extraEnv []string, input string, args ...string) (string, error) {
	if isBareGitDir(dir) {
		return runInDirWithEnvAndInput(ctx, dir, extraEnv, input, append([]string{"--git-dir=" + dir}, args...)...)
	}
	return runInDirWithEnvAndInput(ctx, dir, extraEnv, input, args...)
}

func runInDir(ctx context.Context, dir string, args ...string) (string, error) {
	return runInDirWithEnv(ctx, dir, nil, args...)
}

func runInDirWithEnv(ctx context.Context, dir string, extraEnv []string, args ...string) (string, error) {
	return runInDirWithEnvAndInput(ctx, dir, extraEnv, "", args...)
}

func runInDirWithEnvAndInput(ctx context.Context, dir string, extraEnv []string, input string, args ...string) (string, error) {
	out, err := runInDirWithEnvAndInputRaw(ctx, dir, extraEnv, input, args...)
	return strings.TrimSpace(string(out)), err
}

func runInDirWithEnvRaw(ctx context.Context, dir string, extraEnv []string, args ...string) ([]byte, error) {
	return runInDirWithEnvAndInputRaw(ctx, dir, extraEnv, "", args...)
}

func runInDirWithEnvAndInputRaw(ctx context.Context, dir string, extraEnv []string, input string, args ...string) ([]byte, error) {
	var out bytes.Buffer
	if err := runInDirWithEnvAndIO(ctx, dir, extraEnv, input, &out, args...); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// runInDirWithEnvAndIO is the single subprocess path for Git commands that
// capture stdout (buffered or streaming) and optionally supply stdin. Keeping
// one implementation ensures redaction, context-cancellation wrapping, shell
// setup, and stderr capture cannot drift between callers.
func runInDirWithEnvAndIO(ctx context.Context, dir string, extraEnv []string, input string, stdout io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(nonInteractiveEnvForContext(ctx, dir), extraEnv...)
	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}
	winproc.Harden(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Stdout = stdout
	shellenv.ConfigureShellCommand(cmd)
	if err := shellenv.RunShellCommand(cmd); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			err = fmt.Errorf("%w (%v)", ctxErr, err)
		}
		return fmt.Errorf("git %s: %w: %s", safeurl.RedactText(strings.Join(args, " ")), err, safeurl.RedactText(strings.TrimSpace(stderr.String())))
	}
	return nil
}

// StablePatchID returns Git's stable patch identity for one file between two
// commits. The file path is part of the diff, so the same-shaped edit to a
// different file cannot prove content preservation.
//
// The pathspec is explicitly literal: a wildcard or leading colon in a real
// file name would otherwise be read as a glob or as pathspec magic and fold a
// sibling file's diff into this file's identity.
func StablePatchID(ctx context.Context, dir, from, to, path string) (string, error) {
	diff, err := RunRaw(ctx, dir, "diff", "--no-ext-diff", "--binary", from, to, "--", ":(literal)"+path)
	if err != nil {
		return "", err
	}
	if len(diff) == 0 {
		return "", nil
	}
	args := []string{"patch-id", "--stable"}
	if isBareGitDir(dir) {
		args = append([]string{"--git-dir=" + dir}, args...)
	}
	out, err := runInDirWithEnvAndInputRaw(ctx, dir, nil, string(diff), args...)
	if err != nil {
		return "", err
	}
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return "", fmt.Errorf("git patch-id --stable returned no identity")
	}
	return fields[0], nil
}

// ValidateBareRepository verifies both the filesystem shape and Git's own bare
// repository classification. The Git query is explicitly scoped with
// --git-dir, so validation itself cannot discover an ancestor repository.
func ValidateBareRepository(ctx context.Context, bareDir string) error {
	if !isBareGitDir(bareDir) {
		return fmt.Errorf("not a structurally valid bare repository: %s", bareDir)
	}
	out, err := RunBare(ctx, bareDir, "rev-parse", "--is-bare-repository")
	if err != nil {
		return fmt.Errorf("validate bare repository: %w", err)
	}
	if strings.TrimSpace(out) != "true" {
		return fmt.Errorf("repository is not bare: %s", bareDir)
	}
	return nil
}

// LooksLikeBareRepository performs the non-mutating structural half of bare
// repository validation. Call ValidateBareRepository before mutating an
// unstamped directory discovered from the filesystem.
func LooksLikeBareRepository(dir string) bool {
	return isBareGitDir(dir)
}

// isBareGitDir reports whether dir is itself a git directory (a bare repo),
// as opposed to a working tree or linked worktree, which carry a .git entry
// and keep using normal discovery. The check mirrors git's own git-dir
// heuristic: a HEAD file plus an objects directory.
func isBareGitDir(dir string) bool {
	if dir == "" {
		return false
	}
	root, err := os.Lstat(dir)
	if err != nil || !root.IsDir() || root.Mode()&os.ModeSymlink != 0 {
		return false
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		return false
	}
	if fi, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil || fi.IsDir() {
		return false
	}
	fi, err := os.Stat(filepath.Join(dir, "objects"))
	return err == nil && fi.IsDir()
}

// bareRepositoryIdentity proves that path names the bare repository itself,
// rather than a worktree or a stale directory that discovers an ancestor. The
// returned absolute path also keeps explicit --git-dir calls correct when the
// caller supplied a relative path. Compare canonical paths to allow symlinks.
func bareRepositoryIdentity(ctx context.Context, path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("intended bare repository is empty")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("invalid intended bare repository %q: %w", path, err)
	}
	canonical, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("bare repository identity: intended %q, resolved %q: %w", path, "unavailable", err)
	}
	resolved, err := Run(ctx, canonical, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", fmt.Errorf("bare repository identity: intended %q, resolved %q: %w", path, "unavailable", err)
	}
	resolvedCanonical, err := filepath.EvalSymlinks(resolved)
	if err != nil || resolvedCanonical != canonical {
		return "", fmt.Errorf("bare repository identity mismatch: intended %q, resolved %q", path, resolved)
	}
	if err := ValidateBareRepository(ctx, canonical); err != nil {
		return "", fmt.Errorf("bare repository identity: intended %q, resolved %q: %w", path, resolved, err)
	}
	return abs, nil
}

// InitBare creates a bare repository, or reinitializes a verified bare target.
func InitBare(ctx context.Context, path string) error {
	if path == "" {
		return fmt.Errorf("intended bare repository is empty")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("invalid intended bare repository %q: %w", path, err)
	}
	entries, err := os.ReadDir(abs)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("inspect intended bare repository %q: %w", path, err)
	}
	if len(entries) > 0 {
		if _, err := bareRepositoryIdentity(ctx, path); err != nil {
			return err
		}
	}
	// Pin even a new target explicitly. Never let cwd or GIT_DIR choose which
	// repository receives init's config writes.
	cmd := exec.CommandContext(ctx, "git", "--git-dir="+abs, "init", "--bare", abs)
	cmd.Env = nonInteractiveEnvForContext(ctx, "")
	winproc.Harden(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git init --bare: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// AddRemote adds a named remote to the repo at dir.
func AddRemote(ctx context.Context, dir, name, url string) error {
	_, err := Run(ctx, dir, "remote", "add", name, url)
	return err
}

// EnsureRemote sets the named remote to url, adding it when absent and
// updating its URL when it already exists. Idempotent, so it is safe to call
// when repairing or re-running an init.
func EnsureRemote(ctx context.Context, dir, name, url string) error {
	if _, err := GetRemoteURL(ctx, dir, name); err == nil {
		_, err := Run(ctx, dir, "remote", "set-url", name, url)
		return err
	}
	return AddRemote(ctx, dir, name, url)
}

// RemoveRemote removes a named remote from the repo at dir.
func RemoveRemote(ctx context.Context, dir, name string) error {
	_, err := Run(ctx, dir, "remote", "remove", name)
	return err
}

// GetRemoteURL returns the URL of a named remote.
func GetRemoteURL(ctx context.Context, dir, name string) (string, error) {
	return Run(ctx, dir, "remote", "get-url", name)
}

// GetConfiguredRemoteURL returns the literal remote URL from git config,
// without applying url.*.insteadOf rewrites.
func GetConfiguredRemoteURL(ctx context.Context, dir, name string) (string, error) {
	return Run(ctx, dir, "config", "--get", "remote."+name+".url")
}

// GetConfiguredRemoteURLs returns every literal URL configured for a remote.
// Callers that require an authoritative source can reject zero or multiple
// values rather than letting git silently select one.
func GetConfiguredRemoteURLs(ctx context.Context, dir, name string) ([]string, error) {
	out, err := Run(ctx, dir, "config", "--null", "--get-all", "remote."+name+".url")
	if err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(out, "\x00"), "\x00"), nil
}

// HasRemote reports whether a remote named name is configured in the repo at
// dir, returning an error if the remote list cannot be read.
func HasRemote(ctx context.Context, dir, name string) (bool, error) {
	out, err := Run(ctx, dir, "remote")
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == name {
			return true, nil
		}
	}
	return false, nil
}

// FindGitRoot walks up from path to find the git repository root.
// Resolves symlinks for consistency on macOS (e.g. /tmp -> /private/tmp).
func FindGitRoot(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	cmd := exec.Command("git", "rev-parse", "--show-toplevel")
	cmd.Dir = abs
	winproc.Harden(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("not a git repository: %s", abs)
	}
	root := strings.TrimSpace(string(out))
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return root, nil
	}
	return resolved, nil
}

// FindMainRepoRoot returns the root of the main working tree for a git
// repository. Three layouts are supported:
//
//  1. A regular repository or a linked worktree: the git common dir is
//     <root>/.git, so the main working tree is filepath.Dir(commonDir).
//  2. An absorbed submodule (including nested .../modules/a/modules/b):
//     the git common dir lives under the superproject's .git/modules/...
//     and is detached from its working tree. Git writes core.worktree
//     when it absorbs a submodule, pointing at the working tree whose
//     remote.origin.url is the submodule's own origin (which is what
//     callers like init and eject need).
//  3. Exotic GIT_DIR layouts without a core.worktree: fall back to
//     `git rev-parse --show-toplevel` from the original path, the same
//     answer FindGitRoot returns.
//
// In every branch the returned path is run through filepath.EvalSymlinks
// when possible so callers can compare it against other symlink-resolved
// paths (notably on macOS, where /tmp and /private/tmp refer to the same
// directory). Symlink resolution failures fall back to the unresolved
// path, matching the historical behavior.
func FindMainRepoRoot(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}

	// Resolve the git common dir.
	commonDirCmd := exec.Command("git", "rev-parse", "--git-common-dir")
	commonDirCmd.Dir = abs
	winproc.Harden(commonDirCmd)
	commonDirOut, err := commonDirCmd.Output()
	if err != nil {
		return "", fmt.Errorf("not a git repository: %s", abs)
	}
	commonDir := strings.TrimSpace(string(commonDirOut))
	if !filepath.IsAbs(commonDir) {
		commonDir = filepath.Join(abs, commonDir)
	}

	// Branch 1: regular repo or linked worktree. Linked worktrees share
	// the main repo's <root>/.git, so the common dir's basename is still
	// ".git" and its parent is the main working tree.
	if filepath.Base(commonDir) == ".git" {
		return resolveMainRoot(filepath.Dir(commonDir))
	}

	// Branch 2: detached git dir (absorbed submodule). Ask the git dir
	// itself for its core.worktree, which git writes when it absorbs a
	// submodule's git dir. The value is typically relative (e.g.
	// "../../../sub"); resolve it against the common dir.
	worktreeCmd := exec.Command("git", "--git-dir", commonDir, "config", "--get", "core.worktree")
	winproc.Harden(worktreeCmd)
	if worktreeOut, err := worktreeCmd.Output(); err == nil {
		worktree := strings.TrimSpace(string(worktreeOut))
		if worktree != "" {
			if !filepath.IsAbs(worktree) {
				worktree = filepath.Join(commonDir, worktree)
			}
			return resolveMainRoot(worktree)
		}
	}

	// Branch 3: exotic GIT_DIR without a usable core.worktree. Defer to
	// `git rev-parse --show-toplevel` from the original path.
	topCmd := exec.Command("git", "rev-parse", "--show-toplevel")
	topCmd.Dir = abs
	winproc.Harden(topCmd)
	topOut, err := topCmd.Output()
	if err != nil {
		return "", fmt.Errorf("not a git repository: %s", abs)
	}
	return resolveMainRoot(strings.TrimSpace(string(topOut)))
}

// resolveMainRoot applies filepath.EvalSymlinks to path, falling back to
// the unresolved path when symlink resolution fails.
func resolveMainRoot(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return path, nil
	}
	return resolved, nil
}

// Diff returns the unified diff between two commits.
func Diff(ctx context.Context, dir, base, head string) (string, error) {
	return Run(ctx, dir, "diff", base+".."+head)
}

// DiffNameOnly returns the list of files changed between base and head.
// Output is split on newlines with empty entries removed.
func DiffNameOnly(ctx context.Context, dir, base, head string) ([]string, error) {
	out, err := Run(ctx, dir, "diff", "--name-only", base+".."+head)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, line := range strings.Split(out, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			files = append(files, trimmed)
		}
	}
	return files, nil
}

// DiffStat returns the bounded size of the diff between base and head: the
// number of changed files and the net changed lines (insertions + deletions)
// from `git diff --numstat`. Binary files (numstat "-") contribute a changed
// file but no line count. It carries no paths or content - just two counts.
func DiffStat(ctx context.Context, dir, base, head string) (files, lines int, err error) {
	out, err := Run(ctx, dir, "diff", "--numstat", base+".."+head)
	if err != nil {
		return 0, 0, err
	}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		files++
		added, aerr := strconv.Atoi(fields[0])
		deleted, derr := strconv.Atoi(fields[1])
		if aerr == nil {
			lines += added
		}
		if derr == nil {
			lines += deleted
		}
	}
	return files, lines, nil
}

// CommitTime returns the committer timestamp for a SHA in UTC.
func CommitTime(ctx context.Context, dir, sha string) (time.Time, error) {
	out, err := Run(ctx, dir, "show", "-s", "--format=%ct", sha)
	if err != nil {
		return time.Time{}, err
	}
	secs, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse commit time %q: %w", out, err)
	}
	return time.Unix(secs, 0).UTC(), nil
}

// CommitAuthorEmail returns the author email for a SHA.
func CommitAuthorEmail(ctx context.Context, dir, sha string) (string, error) {
	return Run(ctx, dir, "show", "-s", "--format=%ae", sha)
}

// DiffHead returns the unified diff between HEAD and the working tree
// (both staged and unstaged changes).
func DiffHead(ctx context.Context, dir string) (string, error) {
	return Run(ctx, dir, "diff", "HEAD")
}

// Log returns oneline log entries between two commits.
func Log(ctx context.Context, dir, base, head string) (string, error) {
	return Run(ctx, dir, "log", "--oneline", base+".."+head)
}

// HeadSHA returns the full SHA of HEAD.
func HeadSHA(ctx context.Context, dir string) (string, error) {
	return Run(ctx, dir, "rev-parse", "HEAD")
}

// CurrentBranch returns the current branch name.
func CurrentBranch(ctx context.Context, dir string) (string, error) {
	return Run(ctx, dir, "rev-parse", "--abbrev-ref", "HEAD")
}

// IsDetachedHEAD reports whether the working tree is in a detached-HEAD state
// (HEAD points at a commit rather than a branch ref). Uses `git symbolic-ref`
// which fails cleanly when HEAD is not a symbolic ref.
func IsDetachedHEAD(ctx context.Context, dir string) (bool, error) {
	cmd := exec.CommandContext(ctx, "git", "symbolic-ref", "-q", "HEAD")
	cmd.Dir = dir
	winproc.Harden(cmd)
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			// Exit 1 means HEAD is not a symbolic ref — detached.
			if ee.ExitCode() == 1 {
				return true, nil
			}
		}
		return false, fmt.Errorf("git symbolic-ref: %w", err)
	}
	return false, nil
}

// DefaultBranch queries a remote to determine its default branch name.
// Uses git ls-remote --symref to read the remote's HEAD symref.
// Falls back to "main" if detection fails (e.g. empty remote, unreachable).
func DefaultBranch(ctx context.Context, dir, remote string) string {
	out, err := Run(ctx, dir, "ls-remote", "--symref", remote, "HEAD")
	if err != nil {
		return "main"
	}
	// Output format: "ref: refs/heads/main\tHEAD\n<sha>\tHEAD\n"
	// Fields splits: ["ref:", "refs/heads/main", "HEAD"]
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "ref: refs/heads/") {
			parts := strings.Fields(line)
			if len(parts) >= 2 {
				return strings.TrimPrefix(parts[1], "refs/heads/")
			}
		}
	}
	return "main"
}

// FetchRemoteBranch fetches a single branch into a remote-tracking ref.
// Uses a force-update refspec (+) so non-fast-forward updates (e.g. after
// a force push on the remote) are accepted instead of silently rejected.
func FetchRemoteBranch(ctx context.Context, dir, remote, branch string) error {
	refspec := fmt.Sprintf("+refs/heads/%s:refs/remotes/%s/%s", branch, remote, branch)
	_, err := Run(ctx, dir, "fetch", "--no-tags", remote, refspec)
	return err
}

func FetchRemoteBranchToRef(ctx context.Context, dir, remote, branch, localRef string) error {
	refspec := fmt.Sprintf("+refs/heads/%s:%s", branch, localRef)
	_, err := Run(ctx, dir, "fetch", "--no-tags", remote, refspec)
	return err
}

// FetchRemoteBranchToPrivateRef fetches one branch into a caller-owned private
// ref without touching FETCH_HEAD or ordinary remote-tracking refs.
func FetchRemoteBranchToPrivateRef(ctx context.Context, dir, remote, branch, localRef string) error {
	refspec := fmt.Sprintf("+refs/heads/%s:%s", branch, localRef)
	_, err := Run(ctx, dir, "fetch", "--no-tags", "--no-write-fetch-head", "--refmap=", remote, refspec)
	return err
}

// FetchRemoteRef imports the object named by one exact remote ref without
// touching FETCH_HEAD or any caller-owned ref. The temporary ref is private to
// this operation, allowing the caller to publish the verified object with its
// own create-only or compare-and-swap policy.
func FetchRemoteRef(ctx context.Context, dir, remote, remoteRef, expectedCommit string) error {
	temporaryRef := fmt.Sprintf("refs/no-mistakes/fetch/%d-%d", os.Getpid(), time.Now().UnixNano())
	defer func() {
		_, _ = Run(context.WithoutCancel(ctx), dir, "update-ref", "--no-deref", "-d", temporaryRef)
	}()
	refspec := fmt.Sprintf("+%s:%s", remoteRef, temporaryRef)
	if _, err := Run(ctx, dir, "fetch", "--no-tags", "--no-write-fetch-head", remote, refspec); err != nil {
		return err
	}
	fetched, err := Run(ctx, dir, "rev-parse", "--verify", temporaryRef+"^{commit}")
	if err != nil {
		return fmt.Errorf("fetched ref %s is not a commit: %w", remoteRef, err)
	}
	if fetched != strings.TrimSpace(expectedCommit) {
		return fmt.Errorf("fetched ref %s moved to %s, expected %s", remoteRef, fetched, expectedCommit)
	}
	return nil
}

// Push pushes HEAD to a remote ref. If forceWithLease is true, it uses an
// explicit expected remote SHA for safe force-push.
func Push(ctx context.Context, dir, remote, ref, expectedSHA string, forceWithLease bool) error {
	return PushWithOptions(ctx, dir, remote, ref, expectedSHA, forceWithLease, nil)
}

// PushCommit pushes one immutable commit object to a remote ref. Unlike Push,
// a concurrent worktree HEAD move cannot change the source selected by git.
func PushCommit(ctx context.Context, dir, remote, commitSHA, ref, expectedSHA string, forceWithLease bool) error {
	return pushSourceWithOptions(ctx, dir, remote, commitSHA, ref, expectedSHA, forceWithLease, nil, false)
}

// PushCommitWithOptions pushes an immutable commit with hook-visible options.
// It keeps proof launch identity attached to the commit sampled before pushing.
func PushCommitWithOptions(ctx context.Context, dir, remote, commitSHA, ref, expectedSHA string, forceWithLease bool, pushOptions []string) error {
	return pushSourceWithOptions(ctx, dir, remote, commitSHA, ref, expectedSHA, forceWithLease, pushOptions, false)
}

// PushCommitWithOptionsSkippingHooks is PushCommitWithOptions for an internal
// control-plane push that must not invoke the repository's pre-push hook. Use
// it only for a local no-mistakes gate trigger; delivery pushes keep the
// repository hook.
func PushCommitWithOptionsSkippingHooks(ctx context.Context, dir, remote, commitSHA, ref, expectedSHA string, forceWithLease bool, pushOptions []string) error {
	return pushSourceWithOptions(ctx, dir, remote, commitSHA, ref, expectedSHA, forceWithLease, pushOptions, true)
}

// PushWithOptions pushes HEAD to a remote with per-push options.
func PushWithOptions(ctx context.Context, dir, remote, ref, expectedSHA string, forceWithLease bool, pushOptions []string) error {
	return pushSourceWithOptions(ctx, dir, remote, "HEAD", ref, expectedSHA, forceWithLease, pushOptions, false)
}

// PushWithOptionsSkippingHooks is PushWithOptions for an internal control-plane
// push that must not invoke the repository's pre-push hook. Use it only for a
// local no-mistakes gate trigger; delivery pushes keep the repository hook.
func PushWithOptionsSkippingHooks(ctx context.Context, dir, remote, ref, expectedSHA string, forceWithLease bool, pushOptions []string) error {
	return pushSourceWithOptions(ctx, dir, remote, "HEAD", ref, expectedSHA, forceWithLease, pushOptions, true)
}

func pushSourceWithOptions(ctx context.Context, dir, remote, source, ref, expectedSHA string, forceWithLease bool, pushOptions []string, skipHooks bool) error {
	// On an up-to-date push, send-pack sends no ref update but still writes the
	// push options and a closing flush; receive-pack exits on the empty update
	// list without reading them, so that write can kill git with SIGPIPE. Git
	// reports up-to-date before any lease check and runs no hook, so skipping
	// the push gives the same result without the race.
	if len(pushOptions) > 0 && remoteRefAt(ctx, dir, remote, ref, source) {
		return nil
	}
	args := []string{"push"}
	if skipHooks {
		args = append(args, "--no-verify")
	}
	for _, option := range pushOptions {
		args = append(args, "-o", option)
	}
	args = append(args, remote)
	if forceWithLease {
		if expectedSHA != "" {
			args = append(args, fmt.Sprintf("--force-with-lease=%s:%s", ref, expectedSHA))
		} else {
			args = append(args, "--force-with-lease")
		}
	}
	args = append(args, source+":"+ref)
	_, err := Run(ctx, dir, args...)
	return err
}

// remoteRefAt reports whether remote's exact ref already points at source's
// commit. Any lookup failure reports false so the caller pushes as usual.
func remoteRefAt(ctx context.Context, dir, remote, ref, source string) bool {
	commit, err := Run(ctx, dir, "rev-parse", "--verify", source+"^{commit}")
	if err != nil {
		return false
	}
	out, err := Run(ctx, dir, "ls-remote", remote, ref)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(out, "\n") {
		if sha, name, ok := strings.Cut(line, "\t"); ok && name == ref {
			return sha == commit
		}
	}
	return false
}

// LsRemote returns the SHA of a ref on a remote. Returns empty string if the ref doesn't exist.
func LsRemote(ctx context.Context, dir, remote, ref string) (string, error) {
	out, err := Run(ctx, dir, "ls-remote", remote, ref)
	if err != nil {
		return "", err
	}
	if out == "" {
		return "", nil
	}
	// Output format: "<sha>\t<ref>"
	parts := strings.Fields(out)
	if len(parts) < 1 {
		return "", nil
	}
	return parts[0], nil
}

// PartialCloneRecoveryCommand is the operator-verified way to fetch the
// missing objects of a partial clone without rewriting history.
const PartialCloneRecoveryCommand = `git rev-list --objects --missing=print HEAD | sed -n 's/^?//p' | git cat-file --batch-check`

// MissingObjectsError reports that a partial clone is missing objects needed
// by a submission and that the promisor remote could not provide them.
type MissingObjectsError struct {
	Revision  string
	ObjectIDs []string
	Err       error
}

func (e *MissingObjectsError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "partial clone is missing %d object(s) reachable from %s and the promisor remote could not provide them", len(e.ObjectIDs), e.Revision)
	if e.Err != nil {
		fmt.Fprintf(&b, ": %v", e.Err)
	}
	b.WriteString(".")
	if len(e.ObjectIDs) > 0 {
		const maxNamed = 5
		limit := min(len(e.ObjectIDs), maxNamed)
		b.WriteString(" Missing object(s): ")
		b.WriteString(strings.Join(e.ObjectIDs[:limit], ", "))
		if len(e.ObjectIDs) > limit {
			fmt.Fprintf(&b, " (and %d more)", len(e.ObjectIDs)-limit)
		}
		b.WriteString(".")
	}
	fmt.Fprintf(&b, "\nFetch the missing objects without rewriting history, then retry:\n  %s", PartialCloneRecoveryCommand)
	return b.String()
}

func (e *MissingObjectsError) Unwrap() error {
	return e.Err
}

// PrefetchMissingObjects fetches every object reachable from revision that a
// partial clone does not have locally. It sends the complete missing-object
// list through one git cat-file --batch-check invocation with
// GIT_NO_LAZY_FETCH=0, so an ambient disable cannot suppress the lazy fetch,
// and discards its stdout while asking the promisor remote for the batch. It
// then verifies that no object remains missing.
//
// A returned MissingObjectsError means the submission cannot reach the gate:
// the caller must refuse before changing gate state and show its recovery
// command. Canceled commands, invalid promisor config, and failed verification
// scans are ordinary errors instead, so callers do not misreport them as
// missing promisor objects.
func PrefetchMissingObjects(ctx context.Context, dir, revision string) error {
	partial, err := hasPartialCloneConfig(ctx, dir)
	if err != nil {
		return fmt.Errorf("detect partial clone for %s: %w", revision, err)
	}
	if !partial {
		return nil
	}
	return prefetchMissingObjects(ctx, dir, revision, missingObjects, fetchMissingObjects)
}

type missingObjectLister func(context.Context, string, string) ([]string, error)
type missingObjectFetcher func(context.Context, string, string, []string) error

func fetchMissingObjects(ctx context.Context, dir, revision string, missing []string) error {
	args := []string{"cat-file", "--batch-check"}
	if isBareGitDir(dir) {
		args = append([]string{"--git-dir=" + dir}, args...)
	}
	return runInDirWithEnvAndIO(ctx, dir, []string{"GIT_NO_LAZY_FETCH=0"}, strings.Join(missing, "\n")+"\n", io.Discard, args...)
}

// prefetchMissingObjects is PrefetchMissingObjects after partial-clone
// detection. The list/fetch seams keep failure classification testable against
// the real partial-clone fixtures.
func prefetchMissingObjects(ctx context.Context, dir, revision string, list missingObjectLister, fetch missingObjectFetcher) error {
	missing, err := list(ctx, dir, revision)
	if err != nil {
		return err
	}
	if len(missing) == 0 {
		return nil
	}
	if fetchErr := fetch(ctx, dir, revision, missing); fetchErr != nil {
		// A canceled operation or a broken cat-file invocation is not proof
		// that objects are missing from the promisor remote. Only report a
		// MissingObjectsError after a fresh scan confirms what is still absent.
		if ctx.Err() != nil {
			return fmt.Errorf("fetch missing objects for %s: %w", revision, fetchErr)
		}
		remaining, verifyErr := list(ctx, dir, revision)
		if verifyErr != nil {
			return fmt.Errorf("verify missing objects for %s after failed fetch: %w (fetch error: %v)", revision, verifyErr, fetchErr)
		}
		if len(remaining) == 0 {
			return fmt.Errorf("fetch missing objects for %s: %w", revision, fetchErr)
		}
		return &MissingObjectsError{Revision: revision, ObjectIDs: remaining, Err: fetchErr}
	}
	remaining, err := list(ctx, dir, revision)
	if err != nil {
		return fmt.Errorf("verify missing objects for %s: %w", revision, err)
	}
	if len(remaining) > 0 {
		return &MissingObjectsError{
			Revision:  revision,
			ObjectIDs: remaining,
			Err:       fmt.Errorf("objects are still missing after a batch prefetch"),
		}
	}
	return nil
}

// hasPartialCloneConfig reports whether dir is a partial clone or configures a
// promisor remote according to Git's effective config, including included and
// active worktree config files. Every collected promisor boolean is validated
// before returning, so an invalid value fails closed even when
// extensions.partialClone is set. Full clones have neither, so they can skip
// the reachable object walk entirely.
func hasPartialCloneConfig(ctx context.Context, dir string) (bool, error) {
	out, err := RunRaw(ctx, dir, "config", "--null", "--list")
	if err != nil {
		return false, err
	}
	var extensionPartial bool
	var promisorKeys []string
	seenPromisor := make(map[string]struct{})
	for _, entry := range bytes.Split(out, []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		rawKey, value, hasValue := bytes.Cut(entry, []byte{'\n'})
		key := bytes.ToLower(rawKey)
		if string(key) == "extensions.partialclone" {
			// Later entries override earlier ones; an absent/empty value names
			// no promisor remote and is not a partial-clone declaration.
			extensionPartial = hasValue && len(bytes.TrimSpace(value)) > 0
			continue
		}
		if bytes.HasPrefix(key, []byte("remote.")) && bytes.HasSuffix(key, []byte(".promisor")) {
			name := string(rawKey)
			if _, ok := seenPromisor[name]; !ok {
				seenPromisor[name] = struct{}{}
				promisorKeys = append(promisorKeys, name)
			}
		}
	}
	var promisorEnabled bool
	for _, key := range promisorKeys {
		// Ask Git to parse the effective boolean value. This matches Git's
		// true/false/empty/invalid semantics instead of maintaining a second
		// parser here, and fails closed on an invalid value.
		enabled, err := Run(ctx, dir, "config", "--type=bool", "--get", key)
		if err != nil {
			return false, fmt.Errorf("read %s as boolean: %w", key, err)
		}
		if enabled == "true" {
			promisorEnabled = true
		}
	}
	return extensionPartial || promisorEnabled, nil
}

func missingObjects(ctx context.Context, dir, revision string) ([]string, error) {
	collector := &missingObjectCollector{seen: make(map[string]struct{})}
	args := []string{"rev-list", "--objects", "--missing=print", "--no-object-names", revision}
	if isBareGitDir(dir) {
		args = append([]string{"--git-dir=" + dir}, args...)
	}
	if err := runInDirWithEnvAndIO(ctx, dir, nil, "", collector, args...); err != nil {
		return nil, fmt.Errorf("list missing objects for %s: %w", revision, err)
	}
	collector.flush()
	return collector.missing, nil
}

type missingObjectCollector struct {
	pending []byte
	seen    map[string]struct{}
	missing []string
}

func (c *missingObjectCollector) Write(p []byte) (int, error) {
	c.pending = append(c.pending, p...)
	for {
		i := bytes.IndexByte(c.pending, '\n')
		if i < 0 {
			break
		}
		c.addLine(c.pending[:i])
		c.pending = c.pending[i+1:]
	}
	if len(c.pending) == 0 {
		// Do not retain the whole stdout chunk's backing array once every line
		// in it has been consumed.
		c.pending = nil
	}
	return len(p), nil
}

func (c *missingObjectCollector) flush() {
	if len(c.pending) > 0 {
		c.addLine(c.pending)
		c.pending = nil
	}
}

func (c *missingObjectCollector) addLine(line []byte) {
	line = bytes.TrimSuffix(line, []byte("\r"))
	if len(line) == 0 || line[0] != '?' {
		return
	}
	oid := string(line[1:])
	if i := strings.IndexAny(oid, " \t\r"); i >= 0 {
		oid = oid[:i]
	}
	if oid == "" {
		return
	}
	if _, ok := c.seen[oid]; ok {
		return
	}
	c.seen[oid] = struct{}{}
	c.missing = append(c.missing, oid)
}

// HasUncommittedChanges reports whether the working tree or index differs from HEAD.
// Returns true if any tracked file is modified, staged, or deleted, or if there are
// untracked files. Equivalent to a non-empty `git status --porcelain`.
func HasUncommittedChanges(ctx context.Context, dir string) (bool, error) {
	out, err := Run(ctx, dir, "status", "--porcelain")
	if err != nil {
		return false, err
	}
	return out != "", nil
}

// UntrackedFiles returns each untracked path in git's order. Ignored files
// are not included.
func UntrackedFiles(ctx context.Context, dir string) ([]string, error) {
	out, err := RunRaw(ctx, dir, "status", "--porcelain", "-z", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, entry := range strings.Split(string(out), "\x00") {
		if len(entry) < 3 {
			continue
		}
		// Porcelain format: XY <path>\0 where XY is a 2-char status code + space.
		if entry[:2] == "??" {
			files = append(files, entry[3:])
		}
	}
	return files, nil
}

// CreateBranch creates a new branch with the given name and switches to it.
// Fails if the branch already exists.
func CreateBranch(ctx context.Context, dir, name string) error {
	_, err := Run(ctx, dir, "checkout", "-b", name)
	return err
}

// CommitAll stages every change in the working tree and creates a single commit
// with the given message. Fails if there are no changes to commit.
func CommitAll(ctx context.Context, dir, message string) error {
	if _, err := Run(ctx, dir, "add", "-A"); err != nil {
		return err
	}
	dirty, err := HasUncommittedChanges(ctx, dir)
	if err != nil {
		return err
	}
	if !dirty {
		return fmt.Errorf("no changes to commit")
	}
	_, err = Run(ctx, dir, "commit", "-m", message)
	return err
}

// The write into dstDir uses per-worktree scope when
// the repository has worktree config enabled. dstDir is typically a linked
// worktree of the shared gate bare repo, where an unscoped `git config --local`
// write lands in the bare's shared config and takes <bare>/config.lock. Two
// runs starting concurrently on different branches of the same repo then race
// on that single lock and one fails with "could not lock config file ...
// config: File exists". Writing per-worktree puts each run's identity in its own
// <bare>/worktrees/<id>/config.worktree, so concurrent startups never contend.
// Resolve the config file directly: `git config --worktree` enumerates sibling
// worktrees and can fail while another run removes its Git metadata.
func CopyLocalUserIdentity(ctx context.Context, dstDir string, identity CommitIdentity) error {
	if err := identity.Validate(); err != nil {
		return err
	}
	values := map[string]string{
		"user.name": identity.CommitterName, "user.email": identity.CommitterEmail,
		"author.name": identity.AuthorName, "author.email": identity.AuthorEmail,
		"committer.name": identity.CommitterName, "committer.email": identity.CommitterEmail,
	}
	isolated, err := Run(ctx, dstDir, "config", "--local", "--type=bool", "--get", "--default", "false", "extensions.worktreeConfig")
	if err != nil {
		return err
	}
	scope := []string{"--local"}
	if isolated == "true" {
		path, err := Run(ctx, dstDir, "rev-parse", "--git-path", "config.worktree")
		if err != nil {
			return err
		}
		scope = []string{"--file", path}
	}
	for key, value := range values {
		args := append([]string{"config"}, scope...)
		if _, err := Run(ctx, dstDir, append(args, key, value)...); err != nil {
			return err
		}
	}
	return nil
}

// WorktreeAdd creates a detached worktree at wtPath checked out to the given SHA.
func WorktreeAdd(ctx context.Context, repoDir, wtPath, sha string) error {
	_, err := Run(ctx, repoDir, "worktree", "add", "--detach", wtPath, sha)
	return err
}

// WorktreeRemove removes a worktree at the given path.
func WorktreeRemove(ctx context.Context, repoDir, wtPath string) error {
	_, err := Run(ctx, repoDir, "worktree", "remove", "--force", wtPath)
	return err
}

// ResolveRef returns the commit SHA that ref resolves to via
// `git rev-parse --verify <ref>^{commit}`. Use it to pin an exact commit
// (e.g. the default-branch tip just fetched) before reading a file from it,
// so a shared-ref worktree cannot serve a stale remote-tracking ref. Returns
// an error if the ref does not resolve to a commit.
func ResolveRef(ctx context.Context, dir, ref string) (string, error) {
	out, err := Run(ctx, dir, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("resolve ref %s: %w", ref, err)
	}
	return out, nil
}

func DirectRefTarget(ctx context.Context, dir, ref string) (string, bool, error) {
	target, err := Run(ctx, dir, "symbolic-ref", "--quiet", "--no-recurse", ref)
	if err == nil {
		return "", false, fmt.Errorf("ref %s is symbolic (target %s)", ref, target)
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		return "", false, err
	}
	out, err := Run(ctx, dir, "for-each-ref", "--format=%(refname) %(objectname) %(symref)", ref)
	if err != nil {
		return "", false, err
	}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != ref {
			continue
		}
		if len(fields) > 2 {
			return "", false, fmt.Errorf("ref %s is symbolic (target %s)", ref, fields[2])
		}
		if len(fields) != 2 {
			return "", false, fmt.Errorf("ref %s has no direct object target", ref)
		}
		return fields[1], true, nil
	}
	return "", false, nil
}

func ExactRefTarget(ctx context.Context, dir, ref string) (string, bool, error) {
	out, err := Run(ctx, dir, "for-each-ref", "--format=%(refname) %(objectname)", ref)
	if err != nil {
		return "", false, err
	}
	for _, line := range strings.Split(out, "\n") {
		name, target, ok := strings.Cut(strings.TrimSpace(line), " ")
		if ok && name == ref {
			return strings.TrimSpace(target), true, nil
		}
	}
	return "", false, nil
}

// RefExists reports whether the given ref resolves to a commit. It uses
// `git rev-parse --verify --quiet` so a missing ref is a clean (nil, false)
// result rather than a loud error.
func RefExists(ctx context.Context, dir, ref string) (bool, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	cmd.Env = nonInteractiveEnvForContext(ctx, dir)
	winproc.Harden(cmd)
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 1 {
			return false, nil
		}
		return false, fmt.Errorf("git rev-parse %s: %w", ref, err)
	}
	return true, nil
}

// ShowFile returns the content of path as stored at the given ref (e.g.
// "HEAD", "origin/main", or a SHA) via `git show <ref>:<path>`. A failure
// (e.g. the path is absent at the ref) is returned as the underlying git
// error from Run; callers that need to distinguish "absent" from a real
// failure should check RefExists first or inspect the error text.
func ShowFile(ctx context.Context, dir, ref, path string) (string, error) {
	out, err := Run(ctx, dir, "show", fmt.Sprintf("%s:%s", ref, path))
	if err != nil {
		return "", err
	}
	return out, nil
}
