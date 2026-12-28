package steps

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

func TestFormatFilesBeforeVerificationAndLint(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture")
	}
	t.Parallel()
	for _, step := range []pipeline.Step{&ReviewStep{}, &TestStep{}} {
		t.Run(string(step.Name()), func(t *testing.T) {
			dir, base, head := setupGitRepo(t)
			gitCmd(t, dir, "checkout", "--detach", head)
			writeFile(t, dir, ".git/formatter", `set -eu
printf '%s\n' "$@" >> .git/order
for file do
  printf 'formatted\n' > "$file"
done
`)
			repo, err := config.LoadRepoFromBytes([]byte(`
commands:
  prepare: echo prepare >> .git/order
  format_files: sh .git/formatter
  test: echo test >> .git/order && grep -qx formatted feature.txt
  lint: echo lint >> .git/order && grep -qx formatted feature.txt
`))
			if err != nil {
				t.Fatal(err)
			}
			selfCommit := step.Name() == types.StepTest
			if !selfCommit {
				writeFile(t, dir, "earlier.txt", "pending before fix")
			}
			const renamed = "-new 'name' $(echo bad).txt"
			ag := &mockAgent{name: "test"}
			ag.runFn = func(context.Context, agent.RunOpts) (*agent.Result, error) {
				if len(ag.calls) == 1 {
					gitCmd(t, dir, "mv", "--", "base.txt", renamed)
					writeFile(t, dir, "feature.txt", "malformed")
					writeFile(t, dir, "new file.txt", "malformed")
					if err := os.Symlink("feature.txt", filepath.Join(dir, "link")); err != nil {
						return nil, err
					}
					if selfCommit {
						gitCmd(t, dir, "add", "-A")
						gitCmd(t, dir, "commit", "-m", "fixer edits")
					}
					return &agent.Result{Output: json.RawMessage(`{"summary":"repair feature"}`)}, nil
				}
				if got := gitCmd(t, dir, "show", "HEAD:feature.txt"); got != "formatted" {
					t.Errorf("verification saw %q in fixer commit, want formatted", got)
				}
				if step.Name() == types.StepTest {
					return &agent.Result{Output: json.RawMessage(`{"summary":"verified","findings":[],"tested":["feature"],"testing_summary":"verified repair","artifacts":[],"scenarios":[{"name":"feature","result":"pass","live":true,"evidence":"verified repair","reason":""}],"verdict":"go"}`)}, nil
				}
				out, err := json.Marshal(Findings{Items: []Finding{}, Summary: "clear", RiskLevel: "low", RiskRationale: "clear", RiskScope: types.FindingsRiskScopeSourceOrExternal, ReviewedPaths: fullReviewCoverage(t, dir, base)})
				return &agent.Result{Output: out}, err
			}
			sctx := newTestContextWithDBRecords(t, ag, dir, base, head, repo.Commands)
			sctx.GateDir = t.TempDir()
			gitCmd(t, sctx.GateDir, "init", "--bare")
			sctx.Fixing = true
			sctx.PreviousFindings = `{"findings":[{"id":"f1","severity":"warning","file":"feature.txt","description":"incorrect result"}],"summary":"repair feature"}`
			outcome, err := step.Execute(sctx)
			if err != nil || outcome.NeedsApproval || len(ag.calls) != 2 {
				t.Fatalf("fix and verification: outcome=%+v err=%v calls=%d", outcome, err, len(ag.calls))
			}
			sctx.Fixing = false
			lint, err := (&LintStep{}).Execute(sctx)
			if err != nil || lint.NeedsApproval {
				t.Fatalf("lint: outcome=%+v err=%v", lint, err)
			}
			want := "prepare\n./" + renamed + "\n./feature.txt\n./new file.txt\n"
			if selfCommit {
				want += "test\n"
			}
			if got := readFile(t, filepath.Join(dir, ".git/order")); got != want+"lint\n" {
				t.Errorf("formatter arguments and check order = %q, want %q", got, want+"lint\n")
			}
			if gitCmd(t, dir, "rev-parse", "HEAD^") != head || gitCmd(t, dir, "rev-parse", "HEAD") != sctx.Run.HeadSHA || gitCmd(t, dir, "status", "--porcelain") != "" {
				t.Error("expected one recorded fixer commit and a clean worktree")
			}
		})
	}
}

func TestFormatFilesRunsWindowsBatchFormatter(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows batch fixture")
	}
	t.Parallel()
	bin := t.TempDir()
	script := strings.Join([]string{"@echo off", `>"%~f1" echo formatted`, ""}, "\r\n")
	formatter := filepath.Join(bin, "formatter.cmd")
	if err := os.WriteFile(formatter, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, command string }{
		{"absolute path", formatter},
		{"bare name on PATH", "formatter"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, base, head := setupGitRepo(t)
			gitCmd(t, dir, "checkout", "--detach", head)
			sctx := newTestContextWithDBRecords(t, &mockAgent{name: "test"}, dir, base, head, config.Commands{FormatFiles: tc.command})
			sctx.Env = []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH")}
			sctx.Fixing = true
			var logs []string
			sctx.Log = func(line string) { logs = append(logs, line) }
			if _, err := executeFixMode(sctx, types.StepReview, fixExecutionOptions{RunAgent: func(agent.RunOpts) (*agent.Result, error) {
				writeFile(t, dir, "feature.txt", "malformed")
				return &agent.Result{Output: json.RawMessage(`{"summary":"repair feature"}`)}, nil
			}}); err != nil {
				t.Fatal(err)
			}
			if got := gitCmd(t, dir, "show", "HEAD:feature.txt"); got != "formatted" {
				t.Errorf("fixer commit contains %q, want formatted; logs = %q", got, logs)
			}
			if gitCmd(t, dir, "rev-parse", "HEAD^") != head || gitCmd(t, dir, "status", "--porcelain") != "" {
				t.Error("expected one fixer commit and a clean worktree")
			}
		})
	}
}

func TestFormatFilesOptionalAndBestEffort(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, command, warning string }{
		{"unset", "", ""},
		{"deletion only", "missing-no-mistakes-formatter", ""},
		{"missing", "missing-no-mistakes-formatter", "missing-no-mistakes-formatter"},
		{"failure", "git no-such-formatter", "exit status"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, base, head := setupGitRepo(t)
			gitCmd(t, dir, "checkout", "--detach", head)
			repo, err := config.LoadRepoFromBytes([]byte("commands:\n  format: git rm feature.txt\n  format_files: " + tc.command))
			if err != nil {
				t.Fatal(err)
			}
			sctx := newTestContextWithDBRecords(t, &mockAgent{name: "test"}, dir, base, head, repo.Commands)
			sctx.Fixing = true
			var logs []string
			sctx.Log = func(line string) { logs = append(logs, line) }
			_, err = executeFixMode(sctx, types.StepReview, fixExecutionOptions{RunAgent: func(agent.RunOpts) (*agent.Result, error) {
				if tc.name == "deletion only" {
					gitCmd(t, dir, "rm", "base.txt")
				} else {
					writeFile(t, dir, "feature.txt", "fixed")
				}
				return &agent.Result{Output: json.RawMessage(`{"summary":"repair feature"}`)}, nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			if got := gitCmd(t, dir, "show", "HEAD:feature.txt"); tc.name != "deletion only" && got != "fixed" {
				t.Errorf("fixer commit contains %q", got)
			}
			if tc.warning != "" && (!logsContain(logs, "warning: format_files") || !logsContain(logs, tc.warning)) {
				t.Errorf("missing formatter diagnosis: %q", logs)
			}
			if tc.warning == "" && logsContain(logs, "format") {
				t.Errorf("unexpected formatter activity: %q", logs)
			}
		})
	}
}

func TestFormatFilesRestoresOtherTrackedFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture")
	}
	t.Parallel()
	for _, name := range []string{"pending", "self-committed"} {
		t.Run(name, func(t *testing.T) {
			dir, base, head := setupGitRepo(t)
			gitCmd(t, dir, "checkout", "--detach", head)
			writeFile(t, dir, "feature.txt", "fix")
			script := "echo formatted > \"$1\"\necho unrelated > base.txt\n"
			if name == "self-committed" {
				gitCmd(t, dir, "commit", "-am", "fixer edits")
				script += "exit 1\n"
			}
			writeFile(t, dir, ".git/formatter", script)
			sctx := newTestContextWithDBRecords(t, &mockAgent{name: "test"}, dir, base, head, config.Commands{FormatFiles: "sh .git/formatter"})
			sctx.Config.ProtectedPaths = []string{"base.txt"}
			var logs []string
			sctx.Log = func(line string) { logs = append(logs, line) }
			if _, err := commitFixRound(sctx, types.StepReview, "fix feature", "", nil, head); err != nil {
				t.Fatal(err)
			}
			if got := gitCmd(t, dir, "status", "--porcelain"); got != "" {
				t.Errorf("dirty after Review: %s", got)
			}
			if got := gitCmd(t, dir, "diff", "--name-only", head, "HEAD"); got != "feature.txt" {
				t.Errorf("Review committed %q, want feature.txt only", got)
			}
			if got := gitCmd(t, dir, "show", "HEAD:feature.txt"); got != "formatted" || !logsContain(logs, "base.txt") {
				t.Errorf("fixer content = %q, logs = %q", got, logs)
			}
			writeFile(t, dir, "docs.txt", "docs")
			if err := commitAgentFixes(sctx, types.StepDocument, "update docs", ""); err != nil {
				t.Fatal(err)
			}
			if got := gitCmd(t, dir, "diff", "--name-only", "HEAD^", "HEAD"); got != "docs.txt" {
				t.Errorf("Document committed %q, want docs.txt only", got)
			}
		})
	}
}

func TestFormatFilesPreservesExistingChangesAndWarnsOnNewFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture")
	}
	t.Parallel()
	dir, base, head := setupGitRepo(t)
	writeFile(t, dir, "feature.txt", "fix")
	gitCmd(t, dir, "add", "feature.txt")
	writeFile(t, dir, "base.txt", "pre-existing")
	writeFile(t, dir, "old.txt", "old")
	writeFile(t, dir, ".git/formatter", "echo new > new.txt\nexit 1\n")
	sctx := newTestContext(t, nil, dir, base, head, config.Commands{FormatFiles: "sh .git/formatter"})
	var logs []string
	sctx.Log = func(line string) { logs = append(logs, line) }
	if err := formatStagedFixFiles(sctx, types.StepReview, head); err != nil {
		t.Fatal(err)
	}
	if readFile(t, filepath.Join(dir, "base.txt")) != "pre-existing" || readFile(t, filepath.Join(dir, "new.txt")) != "new\n" {
		t.Error("cleanup discarded work")
	}
	if !logsContain(logs, "warning: format_files left new untracked files") || !logsContain(logs, "new.txt") || logsContain(logs, "old.txt") {
		t.Errorf("unexpected untracked file warning: %q", logs)
	}
}

func TestUnsafeBatchPath(t *testing.T) {
	t.Parallel()
	const safe, unsafe = "./src/a.js", "./a&calc.js"
	for _, tc := range []struct {
		name, goos, command string
		files               []string
		want                string
	}{
		{"relative without extension", "windows", "node_modules/.bin/prettier", []string{safe, unsafe}, unsafe},
		{"batch file", "windows", "prettier.cmd", []string{unsafe}, unsafe},
		{"native executable", "windows", "PRETTIER.EXE", []string{unsafe}, ""},
		{"safe path", "windows", "node_modules/.bin/prettier", []string{safe}, ""},
		{"other system", "linux", "node_modules/.bin/prettier", []string{unsafe}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := unsafeBatchPath(tc.goos, tc.command, tc.files); got != tc.want {
				t.Errorf("unsafeBatchPath() = %q, want %q", got, tc.want)
			}
		})
	}
}
