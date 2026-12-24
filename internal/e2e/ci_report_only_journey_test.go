//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Intent (issue #1794): a failing optional check named in the trusted
// ci.report_only_checks parks for a person with no fix round and no failed-log
// lookup; a required check, an unset list and a list added by the pushed branch
// all keep the automatic fix round; --yes never sends the listed check to the
// fixer, and waits for a person when nothing else is left.
func TestCIReportOnlyChecksJourney(t *testing.T) {
	const listed = "ci:\n  report_only_checks:\n    - preview-deploy\n"
	for _, tc := range []struct {
		name     string
		trusted  string // ci config on the default branch
		pushed   string // ci config the pushed branch adds
		required bool
		yes      bool
		repair   bool
		mixed    bool // a second, required check fails too
		// then answers the parked gate after the check stopped being required.
		then string
	}{
		{name: "listed optional check parks", trusted: listed},
		{name: "unattended run waits for a person", trusted: listed, yes: true},
		{name: "unattended run repairs only the required failure", trusted: listed, yes: true, mixed: true, repair: true},
		{name: "unset list repairs", repair: true},
		{name: "listed required check repairs", trusted: listed, required: true, repair: true},
		{name: "list from the pushed branch is ignored", pushed: listed, repair: true},
		{name: "unattended answer follows a dropped requirement", trusted: listed, required: true, then: "yes"},
		{name: "a person's fix survives a dropped requirement", trusted: listed, required: true, then: "fix", repair: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := NewHarness(t, SetupOpts{Agent: "claude"})
			setupStatefulGitHub(t, h)
			dir := filepath.Dir(h.AgentLog)
			checksPath := filepath.Join(dir, "gh-checks.json")
			t.Setenv("FAKEAGENT_GH_CHECKS", checksPath)
			required := "false"
			if tc.required {
				required = "true"
			}
			const build = `,{"__typename":"StatusContext","context":"build","state":"FAILURE","isRequired":true}`
			checks := `[{"__typename":"CheckRun","databaseId":9,"name":"preview-deploy","status":"COMPLETED","conclusion":"FAILURE","detailsUrl":"https://github.com/example/closes/actions/runs/7/job/9","checkSuite":{"app":{"slug":"github-actions","databaseId":15368}},"isRequired":` + required + `}`
			if tc.mixed {
				checks += build
			}
			checks += "]"
			if err := os.WriteFile(checksPath, []byte(checks), 0o644); err != nil {
				t.Fatal(err)
			}

			// The mixed gate has no automatic budget, so the only fix round is
			// the one --yes asks for at the gate.
			budget := "1"
			if tc.mixed || tc.then != "" {
				budget = "0"
			}
			base := "allow_repo_commands: true\nauto_fix:\n  ci: " + budget + "\n"
			writeConfig := func(ci string) {
				if err := os.WriteFile(filepath.Join(h.WorkDir, ".no-mistakes.yaml"), []byte(base+ci), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			git := func(args ...string) {
				if out, err := h.runGit(t.Context(), h.WorkDir, args...); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
			writeConfig(tc.trusted)
			git("commit", "-am", "configure ci")
			git("push", "origin", "main")
			if out, err := h.Run("init"); err != nil {
				t.Fatalf("init: %v\n%s", err, out)
			}
			const branch = "feature/report-only"
			h.CommitChange(branch, "feature.txt", "feature\n", "add feature")
			if tc.pushed != "" {
				writeConfig(tc.pushed)
				git("commit", "-am", "exempt my own check")
			}
			wt := h.AddWorktree(branch)

			args := []string{"axi", "run", "--intent", "add a feature"}
			if tc.yes {
				args = append(args, "--yes")
			}
			out, err := h.RunInDir(wt, args...)
			if err != nil {
				t.Fatalf("axi run: %v\n%s", err, out)
			}

			if tc.then != "" {
				if !strings.Contains(out, "status: awaiting_approval") {
					t.Fatalf("the required check must park first:\n%s", out)
				}
				optional := strings.Replace(checks, `"isRequired":true`, `"isRequired":false`, 1)
				if err := os.WriteFile(checksPath, []byte(optional), 0o644); err != nil {
					t.Fatal(err)
				}
				if tc.then == "yes" {
					args = append(args, "--yes")
				} else {
					args = []string{"axi", "respond", "--action", "fix", "--findings", "ci-1"}
				}
				if out, err = h.RunInDir(wt, args...); err != nil {
					t.Fatalf("answer the gate: %v\n%s", err, out)
				}
			}

			repairs := 0
			for _, call := range h.AgentInvocations() {
				if strings.Contains(call.Prompt, "CI checks have failed on this PR") {
					repairs++
				}
			}
			ghLog, err := os.ReadFile(filepath.Join(dir, "gh-stateful.log"))
			if err != nil {
				t.Fatal(err)
			}
			lookups := strings.Count(string(ghLog), `"run","list"`)
			summary := "$ no-mistakes " + strings.Join(args, " ") + "\n" + out
			saveReportOnlyEvidence(t, tc.name, summary, repairs, lookups)

			if tc.mixed {
				for _, call := range h.AgentInvocations() {
					if strings.Contains(call.Prompt, "CI checks have failed on this PR") && !strings.Contains(call.Prompt, "- failing checks: build\n") {
						t.Fatalf("the fixer was asked for more than the required check:\n%s", call.Prompt)
					}
				}
			}
			if tc.repair {
				if repairs != 1 || lookups == 0 {
					t.Fatalf("repairs = %d, log lookups = %d, want one fix round with its lookup\n%s", repairs, lookups, out)
				}
				return
			}
			if repairs != 0 || lookups != 0 {
				t.Fatalf("repairs = %d, log lookups = %d, want none\n%s", repairs, lookups, out)
			}
			if strings.Contains(out, "checks-passed") {
				t.Fatalf("a failing report-only check must not read as passed:\n%s", out)
			}
			if !strings.Contains(out, "status: awaiting_approval") || !strings.Contains(out, "report-only (ci.report_only_checks)") {
				t.Fatalf("the report-only check must wait for a person and say why:\n%s", out)
			}
			if unattended := tc.yes || tc.then == "yes"; unattended && !strings.Contains(out, "--yes leaves this gate awaiting a response") {
				t.Fatalf("the unattended run must say why it stops:\n%s", out)
			}
		})
	}
}

func saveReportOnlyEvidence(t *testing.T, name, transcript string, repairs, lookups int) {
	t.Helper()
	dir := os.Getenv("NM_REPORT_ONLY_EVIDENCE_DIR")
	if dir == "" {
		return
	}
	content := fmt.Sprintf("%s\n\nCI fix rounds asked of the agent: %d\nfailed-log lookups (gh run list): %d\n", transcript, repairs, lookups)
	if err := os.WriteFile(filepath.Join(dir, strings.ReplaceAll(name, " ", "-")+".txt"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
