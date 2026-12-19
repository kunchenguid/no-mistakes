package steps

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/config"
)

// pathspecRepo adds a three-line file to main, rebases the template's feature
// branch onto it, and then commits on feature a feature change, a generated
// file under an ignored directory, and the deletion of that three-line file.
func pathspecRepo(t *testing.T) (dir, baseSHA, headSHA string) {
	t.Helper()
	dir, _, templateHead := setupGitRepo(t)
	gitCmd(t, dir, "checkout", "-q", "main")
	if err := os.WriteFile(filepath.Join(dir, "old.txt"), []byte("one\ntwo\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, dir, "add", "-A")
	gitCmd(t, dir, "commit", "-m", "add old file")
	baseSHA = strings.TrimSpace(gitCmd(t, dir, "rev-parse", "HEAD"))
	gitCmd(t, dir, "checkout", "-q", "feature")
	gitCmd(t, dir, "rebase", "-q", "main")
	if err := os.MkdirAll(filepath.Join(dir, "evidence"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "evidence", "capture.json"), []byte("{\"generated\":true}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "feature.txt"), []byte("feature code, revised\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, dir, "rm", "-q", "old.txt")
	gitCmd(t, dir, "add", "-A")
	gitCmd(t, dir, "commit", "-m", "revise feature, drop old file, add evidence")
	headSHA = strings.TrimSpace(gitCmd(t, dir, "rev-parse", "HEAD"))
	if headSHA == templateHead {
		t.Fatal("pathspec repo head did not move")
	}
	return dir, baseSHA, headSHA
}

// readPathspecFile reads the NUL-separated pathspec file the review prompt's
// diff command names.
func readPathspecFile(t *testing.T, dir string) []string {
	t.Helper()
	path, err := preparationGitPath(context.Background(), dir, reviewPathspecFile)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read pathspec file: %v", err)
	}
	return changedPathList(string(raw))
}

// TestReviewStep_DiffCommandMatchesTheCoverageList pins that the reviewer is
// handed a diff command built from the exact reviewable slice: the pathspec
// file holds the coverage list, the ignored generated file is not in it, and
// running the printed command shows the listed files' diff and not the
// ignored one's.
func TestReviewStep_DiffCommandMatchesTheCoverageList(t *testing.T) {
	t.Parallel()
	dir, baseSHA, headSHA := pathspecRepo(t)
	ag := newStaticReviewAgent(coverageFindingJSON([]string{"feature.txt", "old.txt"}))
	sctx := newTestContextWithDBRecords(t, ag, dir, baseSHA, headSHA, config.Commands{})
	sctx.Config.IgnorePatterns = []string{"evidence/**"}

	outcome, err := (&ReviewStep{}).Execute(sctx)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if outcome.NeedsApproval {
		t.Fatal("full coverage of the reviewable list must certify the head")
	}
	assertIDs(t, "reviewable paths", outcome.ReviewablePaths, []string{"feature.txt", "old.txt"})
	assertIDs(t, "pathspec file", readPathspecFile(t, dir), outcome.ReviewablePaths)

	prompt := lastReviewPrompt(t, ag)
	if strings.Contains(prompt, "capture.json") {
		t.Fatalf("the ignored path must not reach the prompt:\n%s", prompt)
	}
	pathspecFile, err := preparationGitPath(context.Background(), dir, reviewPathspecFile)
	if err != nil {
		t.Fatal(err)
	}
	command := "xargs -0 git --literal-pathspecs diff " + baseSHA + ".." + headSHA + " -- < '" + pathspecFile + "'"
	if !strings.Contains(prompt, command) {
		t.Fatalf("prompt must carry the coverage-list diff command %q:\n%s", command, prompt)
	}

	if _, err := exec.LookPath("xargs"); err != nil {
		t.Skip("xargs is not available to run the printed command")
	}
	shell := exec.Command("sh", "-c", command)
	shell.Dir = dir
	out, err := shell.CombinedOutput()
	if err != nil {
		t.Fatalf("printed diff command failed: %v\n%s", err, out)
	}
	diff := string(out)
	for _, want := range []string{"a/feature.txt", "a/old.txt"} {
		if !strings.Contains(diff, want) {
			t.Fatalf("printed command must diff %s:\n%s", want, diff)
		}
	}
	if strings.Contains(diff, "capture.json") {
		t.Fatalf("printed command must not diff the ignored path:\n%s", diff)
	}
}

// TestReviewStep_DeletedFileIsAnnotatedAndStillRequired pins the deleted-file
// guidance as guidance only: the wholly deleted file carries its removed line
// count and the stat-plus-reference advice, it stays in the coverage list,
// and a clean review that leaves it out of reviewed_paths still parks.
func TestReviewStep_DeletedFileIsAnnotatedAndStillRequired(t *testing.T) {
	t.Parallel()
	dir, baseSHA, headSHA := pathspecRepo(t)
	ag := newStaticReviewAgent(coverageFindingJSON([]string{"feature.txt"}))
	sctx := newTestContextWithDBRecords(t, ag, dir, baseSHA, headSHA, config.Commands{})
	sctx.Config.IgnorePatterns = []string{"evidence/**"}

	outcome, err := (&ReviewStep{}).Execute(sctx)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	prompt := ag.calls[0].Prompt
	if !strings.Contains(prompt, "- old.txt (deleted, 3 lines)\n") {
		t.Fatalf("the deleted file must be annotated with its removed line count:\n%s", prompt)
	}
	if strings.Contains(prompt, "- feature.txt (") {
		t.Fatalf("a modified file must not be annotated as deleted:\n%s", prompt)
	}
	if !strings.Contains(prompt, "a check that nothing in the tree still references its path is usually enough") {
		t.Fatalf("the prompt must carry the deleted-file guidance:\n%s", prompt)
	}
	assertIDs(t, "reviewable paths", outcome.ReviewablePaths, []string{"feature.txt", "old.txt"})
	if !outcome.NeedsApproval {
		t.Fatal("a deleted file missing from reviewed_paths must still park the round")
	}
}

// TestReviewStep_DiffCommandKeepsTheFixRoundCompareTarget pins that a post-fix
// rereview's command diffs the base against the worktree, the same target its
// coverage list was computed from, rather than base..head.
func TestReviewStep_DiffCommandKeepsTheFixRoundCompareTarget(t *testing.T) {
	t.Parallel()
	dir, baseSHA, headSHA := pathspecRepo(t)
	ag := newStaticReviewAgent(coverageFindingJSON([]string{"feature.txt", "old.txt"}))
	sctx := newTestContextWithDBRecords(t, ag, dir, baseSHA, headSHA, config.Commands{})
	sctx.Config.IgnorePatterns = []string{"evidence/**"}
	sctx.Fixing = true
	sctx.SkipFixExecution = true

	if _, err := (&ReviewStep{}).Execute(sctx); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	prompt := lastReviewPrompt(t, ag)
	if !strings.Contains(prompt, "xargs -0 git --literal-pathspecs diff "+baseSHA+" -- < ") {
		t.Fatalf("a fix round's command must diff the base against the worktree:\n%s", prompt)
	}
	if strings.Contains(prompt, "diff "+baseSHA+"..") {
		t.Fatalf("a fix round's command must not diff base..head:\n%s", prompt)
	}
}

func TestChangedPathStatusList(t *testing.T) {
	t.Parallel()
	paths, deleted := changedPathStatusList("M\x00a.go\x00D\x00gone\nname.txt\x00A\x00new.go\x00")
	assertIDs(t, "paths", paths, []string{"a.go", "gone\nname.txt", "new.go"})
	if len(deleted) != 1 || !deleted["gone\nname.txt"] {
		t.Fatalf("deleted = %v, want only the D entry", deleted)
	}
	if paths, deleted := changedPathStatusList(""); len(paths) != 0 || len(deleted) != 0 {
		t.Fatalf("empty payload = %q, %v; want none", paths, deleted)
	}
}
