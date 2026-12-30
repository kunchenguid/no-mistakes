package steps

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/shellenv"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// fixerStartTree includes earlier pending edits and untracked files so they
// cannot become formatter inputs just because the fixer inherited them.
func fixerStartTree(sctx *pipeline.StepContext) (string, error) {
	status, err := stepGitRun(sctx, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return "", err
	}
	if status == "" {
		return stepGitHeadSHA(sctx)
	}
	dir, err := os.MkdirTemp("", "no-mistakes-fix-index-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	index, err := preparationGitPath(sctx.Ctx, sctx.WorkDir, "index")
	if err != nil {
		return "", err
	}
	scratch := filepath.Join(dir, "index")
	if err := copyFile(index, scratch, 0o600); err != nil {
		return "", err
	}
	env := []string{"GIT_INDEX_FILE=" + scratch}
	if _, err := git.RunWithEnv(sctx.Ctx, sctx.WorkDir, env, "add", "-A"); err != nil {
		return "", err
	}
	return git.RunWithEnv(sctx.Ctx, sctx.WorkDir, env, "write-tree")
}

// formatStagedFixFiles compares the final index to this turn's starting
// tree. With rename detection off, only the destination is a regular file.
// Never hand a formatter a symlink (possibly pointing outside the checkout),
// a gitlink, or an empty argument list that might mean the entire repository.
func formatStagedFixFiles(sctx *pipeline.StepContext, step types.StepName, base string) error {
	raw, err := stepGitRunRaw(sctx, "diff", "--cached", "--raw", "-z", "--no-renames", base, "--")
	if err != nil {
		return fmt.Errorf("list %s fixer files: %w", step, err)
	}
	fields := strings.Split(strings.TrimSuffix(raw, "\x00"), "\x00")
	var files []string
	for i := 0; i+1 < len(fields); i += 2 {
		modes := strings.Fields(fields[i])
		if len(modes) >= 2 && (modes[1] == "100644" || modes[1] == "100755") {
			files = append(files, "./"+fields[i+1])
		}
	}
	if len(files) == 0 {
		return nil
	}
	if err := ensurePrepared(sctx, step); err != nil {
		return fmt.Errorf("prepare formatter dependencies: %w", err)
	}
	// Launch directly with one argument per path. Windows still interprets
	// batch files through cmd.exe, which can expand metacharacters. Anything
	// not named .exe or .com may resolve to a batch file at launch.
	args := strings.Fields(sctx.Config.Commands.FormatFiles)
	cmd := stepCmd(sctx, args[0], append(args[1:], files...)...)
	if file := unsafeBatchPath(runtime.GOOS, cmd.Path, files); file != "" {
		sctx.Log(fmt.Sprintf("warning: skipping format_files for unsafe Windows batch path %q", file))
		return nil
	}
	before, err := formatterWorktreeChanges(sctx)
	if err != nil {
		return err
	}
	sctx.Log(fmt.Sprintf("running format_files on %d fixer file(s): %s", len(files), sctx.Config.Commands.FormatFiles))
	cmd.Env = configuredCommandEnvironment(sctx)
	shellenv.ConfigureCooperativeShellCommand(cmd)
	if output, err := shellenv.CombinedOutputShellCommand(cmd); err != nil {
		sctx.Log(fmt.Sprintf("warning: format_files command failed: %v: %s", err, output))
	}
	// Leave the supplied paths for the staging check, even if the formatter
	// also touched a protected file outside that list.
	for _, file := range files {
		before[strings.TrimPrefix(file, "./")] = 0
	}
	if err := restoreFormatterExtras(sctx, before); err != nil {
		return err
	}
	if err := checkPipelineStaging(sctx); err != nil {
		return err
	}
	paths := strings.Join(files, "\x00") + "\x00"
	if _, err := git.RunWithEnvAndInput(sctx.Ctx, sctx.WorkDir, nil, paths, "--literal-pathspecs", "add", "-u", "--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
		return fmt.Errorf("stage formatted %s fixes: %w", step, err)
	}
	return nil
}

func unsafeBatchPath(goos, command string, files []string) string {
	ext := strings.ToLower(filepath.Ext(command))
	if goos != "windows" || ext == ".exe" || ext == ".com" {
		return ""
	}
	for _, file := range files {
		if strings.ContainsAny(file, "&|<>()^%!\"\r\n") {
			return file
		}
	}
	return ""
}

// A formatter may follow imports, even on failure. Restore only new
// unstaged edits so a later step's git add -A cannot pick them up.
func restoreFormatterExtras(sctx *pipeline.StepContext, before map[string]byte) error {
	after, err := formatterWorktreeChanges(sctx)
	if err != nil {
		return err
	}
	var restore, untracked []string
	for path, change := range after {
		if _, existed := before[path]; existed {
			continue
		}
		if change == '?' {
			untracked = append(untracked, path)
		} else {
			restore = append(restore, path)
		}
	}
	if len(untracked) > 0 {
		sctx.Log(fmt.Sprintf("warning: format_files left new untracked files: %q", untracked))
	}
	if len(restore) > 0 {
		paths := strings.Join(restore, "\x00") + "\x00"
		if _, err := git.RunWithEnvAndInput(sctx.Ctx, sctx.WorkDir, nil, paths, "--literal-pathspecs", "restore", "--worktree", "--no-recurse-submodules", "--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
			return fmt.Errorf("restore unrelated format_files edits: %w", err)
		}
		sctx.Log(fmt.Sprintf("restored unrelated format_files edits: %q", restore))
	}
	return nil
}

// The second status column compares the worktree with the index. Preparation
// restores its snapshot, but staging can deliberately leave submodules dirty.
func formatterWorktreeChanges(sctx *pipeline.StepContext) (map[string]byte, error) {
	raw, err := stepGitRunRaw(sctx, "status", "--porcelain=v1", "-z", "--no-renames", "--untracked-files=all", "--ignore-submodules=all")
	if err != nil {
		return nil, fmt.Errorf("check format_files worktree: %w", err)
	}
	changes := make(map[string]byte)
	for entry := range strings.SplitSeq(raw, "\x00") {
		if len(entry) >= 4 && entry[1] != ' ' {
			changes[entry[3:]] = entry[1]
		}
	}
	return changes, nil
}
