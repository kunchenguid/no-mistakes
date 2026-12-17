//go:build e2e && unix

package e2e

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

const (
	titleCheckRedraftedTitle = "feat: redrafted title"
	titleCheckDraftedTitle   = "feat: fakeagent change"
)

// titleCheckScenario answers the title-only redraft turn with a fixed title
// and every other turn with the fake agent's ordinary clean defaults.
func titleCheckScenario(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "title-check-scenario.yaml")
	scenario := `actions:
  - match: "The repository's PR title check rejected the pull request title"
    text: "redrafted"
    structured:
      title: "` + titleCheckRedraftedTitle + `"
  - text: "no issues found"
    structured:
      findings: []
      summary: "no issues found"
      risk_level: "low"
      risk_rationale: "no risks detected in the diff"
      risk_scope: "source-or-external"
      tested: ["fakeagent: simulated test run"]
      testing_summary: "simulated tests passed"
      artifacts: []
      scenarios:
        - name: "fakeagent: simulated end-to-end scenario"
          result: "pass"
          live: true
          evidence: "fakeagent: simulated test run"
          reason: ""
      verdict: "go"
      title: "` + titleCheckDraftedTitle + `"
      body: "## Summary\nfakeagent canned PR body"
`
	if err := os.WriteFile(path, []byte(scenario), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// titleChecker is a title linter whose verdict the journey switches between
// scenarios through a mode file. It records every title it reads on stdin.
type titleChecker struct {
	t      *testing.T
	script string
	mode   string
	seen   string
}

func newTitleChecker(t *testing.T) *titleChecker {
	t.Helper()
	dir := t.TempDir()
	c := &titleChecker{t: t, script: filepath.Join(dir, "title-check.sh"), mode: filepath.Join(dir, "mode"), seen: filepath.Join(dir, "seen.log")}
	script := `#!/bin/sh
title=$(cat)
printf '%s\n' "$title" >> '` + c.seen + `'
case "$(cat '` + c.mode + `')" in
accept-feat)
  case "$title" in "feat: "*) exit 0 ;; esac
  echo "subject type must be feat" >&2; exit 1 ;;
only-redrafted)
  [ "$title" = "` + titleCheckRedraftedTitle + `" ] && exit 0
  echo "subject must be 'redrafted title'" >&2; exit 1 ;;
reject-long)
  echo "LINT-OUTPUT-START"
  i=0; while [ $i -lt 1500 ]; do echo "filler line $i ................................................................"; i=$((i+1)); done
  echo "LINT-OUTPUT-MIDDLE-MARKER"
  i=0; while [ $i -lt 1500 ]; do echo "filler line $i ................................................................"; i=$((i+1)); done
  echo "LINT-OUTPUT-END"
  exit 1 ;;
esac
exit 1
`
	if err := os.WriteFile(c.script, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	c.setMode("accept-feat")
	return c
}

func (c *titleChecker) setMode(mode string) {
	c.t.Helper()
	if err := os.WriteFile(c.mode, []byte(mode), 0o644); err != nil {
		c.t.Fatal(err)
	}
	_ = os.Remove(c.seen)
}

func (c *titleChecker) seenTitles() []string {
	data, err := os.ReadFile(c.seen)
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimRight(string(data), "\n"), "\n")
}

func saveTitleCheckEvidence(t *testing.T, name, content string) {
	t.Helper()
	dir := os.Getenv("NM_TITLE_CHECK_EVIDENCE_DIR")
	if dir == "" {
		return
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Logf("write evidence %s: %v", name, err)
	}
}

// pushForTitleCheck pushes branch through the gate with CI skipped and,
// when title is non-empty, a supplied PR title.
func pushForTitleCheck(t *testing.T, h *Harness, branch, title string) {
	t.Helper()
	args := []string{"push", "-o", "no-mistakes.skip=ci"}
	if title != "" {
		args = append(args, "-o", "no-mistakes.pr-title="+base64.StdEncoding.EncodeToString([]byte(title)))
	}
	args = append(args, "no-mistakes", branch)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if out, err := h.runGit(ctx, h.WorkDir, args...); err != nil {
		t.Fatalf("push %s: %v\n%s", branch, err, out)
	}
}

// waitPRStepFailed waits for the newest run on branch other than prevID to
// fail its PR step and returns the run and the step's error.
func waitPRStepFailed(t *testing.T, h *Harness, branch, prevID string, within time.Duration) (*ipc.RunInfo, string) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		for _, r := range h.Runs() {
			if r.Branch != branch || r.ID == prevID {
				continue
			}
			pr, _ := findStep(r.Steps, types.StepPR)
			if pr.Status == types.StepStatusFailed {
				return &r, deref(pr.Error)
			}
			if pr.Status == types.StepStatusCompleted {
				t.Fatalf("%s: PR step completed; want it to fail on pr.title_check", branch)
			}
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	h.dumpDebugState()
	t.Fatalf("%s: PR step did not fail within %v", branch, within)
	return nil, ""
}

func assertNoPR(t *testing.T, statePath, branch string) {
	t.Helper()
	if _, err := os.Stat(statePath); err != nil {
		return // no PR was ever created on this forge
	}
	if pr := readStatefulGH(t, statePath).PRs[branch]; pr != nil {
		t.Errorf("%s: PR was published despite a failing title check: %+v", branch, pr)
	}
}

func redraftInvocations(h *Harness) int {
	n := 0
	for _, inv := range h.AgentInvocations() {
		if strings.Contains(inv.Prompt, "The repository's PR title check rejected the pull request title") {
			n++
		}
	}
	return n
}

// TestPRTitleCheckJourney drives issue #1880 end to end through the real
// binary, daemon, fake agent, and a stateful fake gh: pr.title_check from the
// trusted default branch gates every PR title the PR step publishes.
func TestPRTitleCheckJourney(t *testing.T) {
	h := NewHarness(t, SetupOpts{Agent: "claude", Scenario: titleCheckScenario(t)})
	statePath := setupStatefulGitHub(t, h)
	if out, err := h.Run("init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	checker := newTitleChecker(t)

	// 1. Unconfigured repository: publishes as today and runs no checker.
	const plain = "feature/tc-unconfigured"
	h.CommitChange(plain, "plain.txt", "plain\n", "add plain fixture")
	pushForTitleCheck(t, h, plain, "")
	waitPublished(t, h, plain, "", "unconfigured")
	if pr := livePR(t, statePath, plain); pr.Title != titleCheckDraftedTitle {
		t.Errorf("unconfigured PR title = %q", pr.Title)
	}
	if seen := checker.seenTitles(); seen != nil {
		t.Errorf("unconfigured repo ran a title check: %q", seen)
	}

	commitTrustedRepoConfig(t, h, "pr:\n  title_check: sh '"+checker.script+"'\n  title_check_attempts: 1\n")

	// 2. A passing drafted title publishes unchanged, checked once on stdin.
	const pass = "feature/tc-pass"
	checker.setMode("accept-feat")
	h.CommitChange(pass, "pass.txt", "pass\n", "add pass fixture")
	pushForTitleCheck(t, h, pass, "")
	passRun := waitPublished(t, h, pass, "", "passing title")
	pr := livePR(t, statePath, pass)
	saveTitleCheckEvidence(t, "02-passing-title.txt", "PR title: "+pr.Title+"\nchecker stdin: "+strings.Join(checker.seenTitles(), " | ")+"\n")
	if pr.Title != titleCheckDraftedTitle || strings.Join(checker.seenTitles(), "|") != titleCheckDraftedTitle {
		t.Errorf("passing title: PR %q, checker saw %q", pr.Title, checker.seenTitles())
	}
	if n := redraftInvocations(h); n != 0 {
		t.Errorf("passing title was redrafted %d time(s)", n)
	}

	// 3. Existing PR: a supplied title that fails the check is not written.
	checker.setMode("accept-feat")
	h.CommitChange(pass, "pass.txt", "pass v2\n", "update pass fixture")
	pushForTitleCheck(t, h, pass, "chore: rename the existing PR")
	_, errText := waitPRStepFailed(t, h, pass, passRun.ID, 4*time.Minute)
	pr = livePR(t, statePath, pass)
	saveTitleCheckEvidence(t, "03-existing-pr-supplied-title.txt", "PR step error:\n"+errText+"\n\nlive PR title after the run: "+pr.Title+"\n")
	if pr.Title != titleCheckDraftedTitle {
		t.Errorf("existing PR title changed to %q despite a failing check", pr.Title)
	}
	if !strings.Contains(errText, "never rewritten") || !strings.Contains(errText, "subject type must be feat") {
		t.Errorf("existing-PR refusal does not explain itself:\n%s", errText)
	}

	// 4. Fail, redraft with feedback, pass.
	const redraft = "feature/tc-redraft"
	checker.setMode("only-redrafted")
	h.CommitChange(redraft, "redraft.txt", "redraft\n", "add redraft fixture")
	pushForTitleCheck(t, h, redraft, "")
	waitPublished(t, h, redraft, "", "redraft")
	pr = livePR(t, statePath, redraft)
	saveTitleCheckEvidence(t, "04-redraft-then-pass.txt", "PR title: "+pr.Title+"\nchecker stdin: "+strings.Join(checker.seenTitles(), " | ")+"\n")
	if pr.Title != titleCheckRedraftedTitle {
		t.Errorf("redraft: PR title = %q, want %q", pr.Title, titleCheckRedraftedTitle)
	}
	if got := strings.Join(checker.seenTitles(), "|"); got != titleCheckDraftedTitle+"|"+titleCheckRedraftedTitle {
		t.Errorf("redraft: checker saw %q", got)
	}
	var redraftPrompt string
	for _, inv := range h.AgentInvocations() {
		if strings.Contains(inv.Prompt, "The repository's PR title check rejected the pull request title") {
			redraftPrompt = inv.Prompt
		}
	}
	if !strings.Contains(redraftPrompt, "subject must be 'redrafted title'") || !strings.Contains(redraftPrompt, titleCheckDraftedTitle) {
		t.Errorf("redraft prompt lacks the rejected title or the check output:\n%s", truncate(redraftPrompt, 1500))
	}

	// 5. Exhausted budget: no PR, the output is shown bounded, and the full
	// output survives in the step log.
	const exhaust = "feature/tc-exhaust"
	checker.setMode("reject-long")
	before := redraftInvocations(h)
	h.CommitChange(exhaust, "exhaust.txt", "exhaust\n", "add exhaust fixture")
	pushForTitleCheck(t, h, exhaust, "")
	exhaustRun, errText := waitPRStepFailed(t, h, exhaust, "", 4*time.Minute)
	assertNoPR(t, statePath, exhaust)
	if got := len(checker.seenTitles()); got != 2 {
		t.Errorf("exhausted budget ran the check %d times, want draft + 1 redraft", got)
	}
	if got := redraftInvocations(h) - before; got != 1 {
		t.Errorf("exhausted budget spent %d redraft turn(s), want 1", got)
	}
	if !strings.Contains(errText, "still fails pr.title_check after 1 redraft") || !strings.Contains(errText, "LINT-OUTPUT-END") {
		t.Errorf("exhausted-budget error lacks the verdict or output:\n%s", truncate(errText, 2000))
	}
	fullLog, err := h.Run("axi", "logs", "--run", exhaustRun.ID, "--step", "pr", "--full")
	if err != nil {
		t.Errorf("axi logs --full: %v", err)
	}
	saveTitleCheckEvidence(t, "05-exhausted-budget-error.txt", "PR step error ("+itoa(len(errText))+" bytes):\n"+truncate(errText, 1500)+"\n...\n"+errText[max(0, len(errText)-600):]+"\n\nPR for branch exists: "+itoa(boolInt(readStatefulGHRaw(statePath), exhaust))+"\n")
	saveTitleCheckEvidence(t, "05-exhausted-budget-pr-step-log-full.txt", fullLog)
	if strings.Contains(errText, "LINT-OUTPUT-MIDDLE-MARKER") {
		t.Errorf("step error carried the whole 200 KiB output instead of a bounded summary")
	}
	if !strings.Contains(fullLog, "LINT-OUTPUT-MIDDLE-MARKER") {
		t.Errorf("full step log lost the middle of the check output")
	}

	// 6. A failing supplied title on create stops without a rewrite.
	const supplied = "feature/tc-supplied"
	checker.setMode("only-redrafted")
	before = redraftInvocations(h)
	h.CommitChange(supplied, "supplied.txt", "supplied\n", "add supplied fixture")
	pushForTitleCheck(t, h, supplied, "chore: supplied title")
	_, errText = waitPRStepFailed(t, h, supplied, "", 4*time.Minute)
	assertNoPR(t, statePath, supplied)
	saveTitleCheckEvidence(t, "06-supplied-title-refused.txt", "PR step error:\n"+errText+"\nchecker stdin: "+strings.Join(checker.seenTitles(), " | ")+"\n")
	if got := redraftInvocations(h) - before; got != 0 {
		t.Errorf("supplied title was redrafted %d time(s)", got)
	}
	if !strings.Contains(errText, `"chore: supplied title"`) || !strings.Contains(errText, "never rewritten") {
		t.Errorf("supplied refusal does not name the title:\n%s", errText)
	}

	// 7. A pushed-branch title_check can neither disable nor replace the
	// trusted one, even with allow_repo_commands on.
	const disable = "feature/tc-pushed-disable"
	checker.setMode("only-redrafted")
	h.CommitChange(disable, ".no-mistakes.yaml", harnessRepoConfigWithExtra("pr:\n  title_check: \"true\"\n  title_check_attempts: 0\n"), "try to disable the title check")
	pushForTitleCheck(t, h, disable, "chore: should still be checked")
	_, errText = waitPRStepFailed(t, h, disable, "", 4*time.Minute)
	assertNoPR(t, statePath, disable)
	saveTitleCheckEvidence(t, "07-pushed-branch-cannot-disable.txt", "pushed .no-mistakes.yaml: pr.title_check: \"true\"\nPR step error:\n"+errText+"\n")
	if len(checker.seenTitles()) == 0 {
		t.Errorf("pushed-branch title_check replaced the trusted checker")
	}

	const replace = "feature/tc-pushed-replace"
	checker.setMode("accept-feat")
	h.CommitChange(replace, ".no-mistakes.yaml", harnessRepoConfigWithExtra("pr:\n  title_check: \"exit 1\"\n"), "try to replace the title check")
	pushForTitleCheck(t, h, replace, "")
	waitPublished(t, h, replace, "", "pushed replace")
	pr = livePR(t, statePath, replace)
	saveTitleCheckEvidence(t, "07-pushed-branch-cannot-replace.txt", "pushed .no-mistakes.yaml: pr.title_check: \"exit 1\"\nPR title: "+pr.Title+"\ntrusted checker stdin: "+strings.Join(checker.seenTitles(), " | ")+"\n")
	if pr.Title != titleCheckDraftedTitle {
		t.Errorf("pushed replace: PR title = %q", pr.Title)
	}

	// 8. A missing command and a hanging command are failures.
	commitTrustedRepoConfig(t, h, "pr:\n  title_check: no-such-title-linter-e2e\n  title_check_attempts: 0\n")
	const missing = "feature/tc-missing"
	h.CommitChange(missing, "missing.txt", "missing\n", "add missing fixture")
	pushForTitleCheck(t, h, missing, "")
	_, errText = waitPRStepFailed(t, h, missing, "", 4*time.Minute)
	assertNoPR(t, statePath, missing)
	saveTitleCheckEvidence(t, "08-missing-command.txt", "PR step error:\n"+errText+"\n")

	commitTrustedRepoConfig(t, h, "pr:\n  title_check: sleep 600\n  title_check_attempts: 0\n")
	const hang = "feature/tc-hang"
	h.CommitChange(hang, "hang.txt", "hang\n", "add hang fixture")
	start := time.Now()
	pushForTitleCheck(t, h, hang, "")
	_, errText = waitPRStepFailed(t, h, hang, "", 6*time.Minute)
	assertNoPR(t, statePath, hang)
	saveTitleCheckEvidence(t, "08-hanging-command.txt", "elapsed since push: "+time.Since(start).Round(time.Second).String()+"\nPR step error:\n"+errText+"\n")
	if !strings.Contains(errText, "did not finish within") {
		t.Errorf("hanging check error does not name the timeout:\n%s", errText)
	}
}

func boolInt(raw, branch string) int {
	if strings.Contains(raw, `"`+branch+`"`) {
		return 1
	}
	return 0
}
