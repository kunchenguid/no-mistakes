//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

func writeEvidenceOptOutScenario(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "evidence-opt-out-scenario.yaml")
	transcript := "{{evidence_dir}}" + string(filepath.Separator) + "cli-transcript.txt"
	content := `actions:
  - match: "You are validating a code change by driving the product itself."
    text: "captured one evidence file"
    write_evidence:
      - path: "cli-transcript.txt"
        content: "$ product --flag\nflag is on\n"
    structured:
      findings: []
      summary: "the flag works"
      tested:
        - "product --flag"
      testing_summary: "Drove the flag through the built CLI."
      scenarios:
        - name: "A user turns the flag on from the CLI"
          result: pass
          live: true
          evidence: '` + transcript + `'
          reason: ""
      verdict: go
      artifacts:
        - kind: log
          label: "CLI transcript"
          path: '` + transcript + `'
  - text: "no issues found"
    structured:
      findings: []
      summary: "no issues found"
      risk_level: low
      risk_rationale: "no risks detected in the diff"
      risk_scope: source-or-external
      title: "feat: add the flag"
      body: "## What Changed\n\n- Add the flag.\n"
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestEvidencePublishOptOutJourney drives issue #1177 through the real binary,
// daemon and git remote. The repository opts in to the evidence branch. A run
// under the default global config publishes to it; after the operator sets
// test.evidence.publish: false, a run leaves the remote branch alone and the PR
// body cites no evidence, while the file stays on disk and the log says why.
func TestEvidencePublishOptOutJourney(t *testing.T) {
	h := NewHarness(t, SetupOpts{Agent: "claude", Scenario: writeEvidenceOptOutScenario(t)})

	const originURL = "https://github.com/owner/no-mistakes.git"
	configureGitURLRewrite(t, h, originURL, h.UpstreamDir)
	if out, err := h.runGit(t.Context(), h.WorkDir, "remote", "set-url", "origin", originURL); err != nil {
		t.Fatalf("set github-shaped origin: %v\n%s", err, out)
	}
	ghLog := filepath.Join(filepath.Dir(h.AgentLog), "gh-evidence-opt-out.log")
	t.Setenv("FAKEAGENT_GH_MODE", "fork-pr")
	t.Setenv("FAKEAGENT_GH_LOG", ghLog)
	t.Setenv("FAKEAGENT_GH_PARENT", "owner/no-mistakes")
	pushMainRepoConfig(t, h, "test:\n  evidence:\n    store_in_repo: true\n")

	h.CommitChange("init-evidence-opt-out", "seed.txt", "seed\n", "seed for the opt-out journey")
	if out, err := h.RunInDir(h.AddWorktree("init-evidence-opt-out"), "init"); err != nil {
		t.Fatalf("nm init: %v\n%s", err, out)
	}

	// validate runs the whole pipeline on a new branch and returns what each
	// place holds afterwards: the PR body, the evidence branch, the PR step log.
	validate := func(branch string) (run *ipc.RunInfo, body, tree, log string) {
		t.Helper()
		h.CommitChange(branch, "feature.txt", branch+"\n", "add the flag")
		wt := h.AddWorktree(branch)
		if out, err := h.RunInDir(wt, "axi", "run", "--intent", "add a flag to the CLI"); err != nil {
			t.Fatalf("axi run on %s: %v\n%s", branch, err, out)
		}
		run = h.WaitForRun(branch, 90*time.Second)
		if run.Status != types.RunCompleted {
			t.Fatalf("run on %s: status = %s (error=%v)", branch, run.Status, deref(run.Error))
		}
		for _, inv := range readGHStubInvocations(t, ghLog) {
			if len(inv.Args) >= 2 && inv.Args[0] == "pr" && inv.Args[1] == "create" && strings.HasSuffix(inv.Head, branch) {
				body = inv.Body
			}
		}
		if !strings.Contains(body, "Drove the flag through the built CLI.") {
			t.Fatalf("no PR body with a Testing section for %s:\n%s", branch, body)
		}
		out, err := h.runGit(t.Context(), h.UpstreamDir, "ls-tree", "-r", "--name-only", "no-mistakes/evidence")
		if err != nil {
			t.Fatalf("read the evidence branch: %v\n%s", err, out)
		}
		log, err = h.RunInDir(wt, "axi", "logs", "--step", "pr", "--run", run.ID, "--full")
		if err != nil {
			t.Fatalf("axi logs: %v\n%s", err, log)
		}
		t.Logf("PR body for %s:\n%s\n\nevidence branch:\n%s\nPR step log:\n%s", branch, body, out, log)
		return run, body, string(out), log
	}

	const published = ".no-mistakes/evidence/feature/evidence-default/cli-transcript.txt"
	_, body, before, _ := validate("feature/evidence-default")
	if !strings.Contains(before, published) || !strings.Contains(body, "/"+published+")") {
		t.Fatalf("the default run did not publish and link its evidence, so the opt-out would prove nothing")
	}

	configPath := filepath.Join(h.NMHome, "config.yaml")
	global, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, append(global, []byte("test:\n  evidence:\n    publish: false\n")...), 0o644); err != nil {
		t.Fatal(err)
	}

	run, body, after, log := validate("feature/evidence-withheld")
	if after != before {
		t.Errorf("the opted-out run changed the evidence branch:\n%s", after)
	}
	runDir := filepath.Join(h.NMHome, "evidence", run.ID)
	for _, leaked := range []string{"/.no-mistakes/evidence/", "local file:", "CLI transcript", "flag is on"} {
		if strings.Contains(body, leaked) {
			t.Errorf("the opted-out PR body publishes %q", leaked)
		}
	}
	if !strings.Contains(body, "| A user turns the flag on from the CLI | ✅ pass | live | ") {
		t.Errorf("the opted-out PR body lost its scenario table")
	}
	if kept, err := os.ReadFile(filepath.Join(runDir, "cli-transcript.txt")); err != nil || string(kept) != "$ product --flag\nflag is on\n" {
		t.Errorf("local evidence = %q (err = %v), want the agent's file unchanged", kept, err)
	}
	if want := "test evidence not published to no-mistakes/evidence: global test.evidence.publish is false"; !strings.Contains(log, want) {
		t.Errorf("PR step log missing %q", want)
	}
}
