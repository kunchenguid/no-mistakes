package steps

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/scm"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// refuseEvidencePublication resolves the step's test config the way a run does
// when the operator's global config says publish: false and the repository
// opted in to every kind of evidence publication.
func refuseEvidencePublication(t *testing.T, sctx *pipeline.StepContext, extraRepo string) {
	t.Helper()
	global, err := config.LoadGlobalFromBytes([]byte("test:\n  evidence:\n    publish: false\n    link_base_url: " + mr1016LinkBase + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	repo, err := config.LoadRepoFromBytes([]byte("test:\n  evidence:\n    store_in_repo: true\n    attach_media: true\n" + extraRepo))
	if err != nil {
		t.Fatal(err)
	}
	sctx.Config.Test = config.Merge(global, repo).Test
}

// TestPRStep_EvidencePublishOptOut_MR1016Fixture renders a real merge request's
// Test step with the opt-out of issue #1177 set. The repository asked for the
// evidence branch and image uploads, and the operator also has a link base, so
// each of them would put evidence on the merge request without the opt-out.
func TestPRStep_EvidencePublishOptOut_MR1016Fixture(t *testing.T) {
	t.Parallel()
	sctx := newMR1016Context(t)
	refuseEvidencePublication(t, sctx, "")
	var logs []string
	sctx.Log = func(line string) { logs = append(logs, line) }
	uploader := &countingGitlabUploader{markdown: "![shot](/uploads/abc/shot.png)", url: "/uploads/abc/shot.png"}
	step := &PRStep{gitlabUploader: uploader}

	_, _, testingMD, evidenceMD := step.buildPipelineSection(sctx, scm.ProviderGitLab)
	if want := mr1016Expected(t, "testing.withheld.md", sctx.EvidenceDir); testingMD != want {
		t.Fatalf("Testing section differs from the fixture\n--- want ---\n%s\n--- got ---\n%s", want, testingMD)
	}
	if evidenceMD != "" || uploader.calls != 0 {
		t.Fatalf("Evidence section = %q after %d uploads, want none", evidenceMD, uploader.calls)
	}
	joined := strings.Join(logs, "\n")
	for _, want := range []string{
		"test evidence not published to no-mistakes/evidence: global test.evidence.publish is false",
		"skipping GitLab evidence uploads: global test.evidence.publish is false",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("step log missing %q:\n%s", want, joined)
		}
	}
}

// TestPRStep_EvidencePublishOptOut_GitHubBody covers the ways an artifact and
// agent prose reach a GitHub body, in both presentations (issue #1177). The
// scenario and its transcript are from the pull request that added Bitbucket
// follow-up runs (#1928); its evidence paths were published in the body.
func TestPRStep_EvidencePublishOptOut_GitHubBody(t *testing.T) {
	t.Parallel()
	const scenario = "Local no-mistakes binary + daemon follow-up axi run --base-branch epic/feature updates existing synthetic Bitbucket PR #42 with matching destination.branch.name"
	const transcript = `Scenario 1: Follow-up axi run --base-branch epic/feature recognizes existing Bitbucket PR #42 (destination.branch.name="  epic/feature  ") without persisted PR identity and updates it in place.`
	for _, tc := range []struct{ name, extraRepo string }{
		{name: "compact"},
		{name: "expanded", extraRepo: "    compact: false\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, baseSHA, _ := setupGitRepo(t)
			agentCommit(t, dir, "CHANGES.md", "in the pushed branch")
			headSHA := gitCmd(t, dir, "rev-parse", "HEAD")
			sctx := newPRTestContext(t, prDraftAgent(), dir, baseSHA, headSHA, config.Commands{})
			sctx.EvidenceDir = filepath.Join(t.TempDir(), "R&D", "01MAA4VMTC5SHX8ZPNPZ5A5501")
			refuseEvidencePublication(t, sctx, tc.extraRepo)
			transcriptPath := writeEvidenceFile(t, sctx.EvidenceDir, "01-matching-base-unowned.txt", []byte(transcript))
			screenshotPath := writeEvidenceFile(t, sctx.EvidenceDir, "axi-status.png", []byte("png-bytes"))
			writeEvidenceFile(t, dir, "untracked.log", []byte("local only"))

			// The path starts inside the cell's length cap and ends after it, so
			// a cell capped before redaction would publish the start of it.
			basis := strings.Repeat("ran the scenario; ", 9) + "transcript: " + transcriptPath
			findings, err := json.Marshal(types.Findings{
				TestingSummary: "Drove the scenario live and saved evidence in " + sctx.EvidenceDir + ".",
				Tested:         []string{"cat " + transcriptPath},
				Verdict:        "go",
				Scenarios:      []types.TestScenario{{Name: scenario, Result: "pass", Live: true, Evidence: basis}},
				Artifacts: []types.TestArtifact{
					{Kind: "log", Label: "Scenario 1 live transcript", Path: transcriptPath},
					{Kind: "log", Label: "Transcript by relative path", Path: "01-matching-base-unowned.txt"},
					{Kind: "log", Label: "Captured CLI output", Content: transcript},
					{Kind: "screenshot", Label: "Status screen", Path: screenshotPath},
					{Kind: "log", Label: "Changelog entry", Path: "CHANGES.md"},
					{Kind: "log", Label: "Untracked log", Path: "untracked.log"},
					{Kind: "log", Label: "Public CI log", URL: "https://github.com/test/repo/actions/runs/1"},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			step := insertCompletedStep(t, sctx, types.StepTest, string(findings), "")
			failedRound, err := json.Marshal(types.Findings{Items: []types.Finding{
				{ID: "test-1", Severity: "error", Description: "The follow-up run opened a second pull request, see " + transcriptPath, Action: types.ActionAutoFix},
			}})
			if err != nil {
				t.Fatal(err)
			}
			failed := string(failedRound)
			if _, err := sctx.DB.InsertStepRound(step.ID, 1, "initial", &failed, nil, 100); err != nil {
				t.Fatal(err)
			}
			if _, err := sctx.DB.InsertStepRound(step.ID, 2, "auto_fix", nil, nil, 100); err != nil {
				t.Fatal(err)
			}
			var logs []string
			sctx.Log = func(line string) { logs = append(logs, line) }
			uploader := &stubMediaUploader{t: t}

			content, err := (&PRStep{mediaUploader: uploader}).buildPRContent(sctx, "feature", "main", baseSHA, scm.ProviderGitHub, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, leaked := range []string{
				filepath.Dir(sctx.EvidenceDir), "local file:", mr1016LinkBase, "Scenario 1", "Transcript by relative path",
				"Captured CLI output", "Status screen", "Untracked log", "untracked.log",
			} {
				if strings.Contains(content.Body, leaked) {
					t.Errorf("body publishes %q", leaked)
				}
			}
			// Testing and the Test entry of Pipeline each render the scenario.
			if got := strings.Count(content.Body, "transcript: {run-evidence}"); got != 2 {
				t.Errorf("scenario cells naming the redacted directory = %d, want 2", got)
			}
			for _, kept := range []string{
				"| " + scenario + " | ✅ pass | live |",
				"saved evidence in {run-evidence}.",
				"opened a second pull request, see {run-evidence}",
				"[Changelog entry](https://github.com/test/repo/blob/" + headSHA + "/CHANGES.md)",
				"[Public CI log](https://github.com/test/repo/actions/runs/1)",
			} {
				if !strings.Contains(content.Body, kept) {
					t.Errorf("body lost %q", kept)
				}
			}
			if tc.name == "expanded" && !strings.Contains(content.Body, "cat {run-evidence}") {
				t.Errorf("body lost the redacted test command")
			}
			if t.Failed() {
				t.Logf("body:\n%s", content.Body)
			}
			if want := "skipping GitHub media attachments: global test.evidence.publish is false"; !strings.Contains(strings.Join(logs, "\n"), want) {
				t.Errorf("step log missing %q:\n%s", want, strings.Join(logs, "\n"))
			}
		})
	}
}

func TestRedactStepEvidencePreservesUnknownFieldsAndHandlesPlainText(t *testing.T) {
	t.Parallel()
	steps, rounds := testStepWithArtifacts(`{"id":9007199254740993,"notes":["/srv/R\u0026D/RUN."]}`)
	step := steps[0]
	round := rounds[step.ID][0]
	plain := "Saved evidence in /srv/R&D/RUN."
	round.FindingsJSON = &plain
	redactStepEvidence(steps, rounds, "/srv/R&D/RUN")

	var decoded struct {
		Artifacts []struct {
			ID    int64
			Notes []string
		}
	}
	if err := json.Unmarshal([]byte(*step.FindingsJSON), &decoded); err != nil || len(decoded.Artifacts) != 1 {
		t.Fatalf("invalid redacted findings %s: %v", *step.FindingsJSON, err)
	}
	extra := decoded.Artifacts[0]
	if extra.ID != 9007199254740993 || len(extra.Notes) != 1 || extra.Notes[0] != "{run-evidence}." {
		t.Errorf("redacted metadata = %+v", extra)
	}
	if got := *round.FindingsJSON; got != "Saved evidence in {run-evidence}." {
		t.Errorf("redacted plain text = %q", got)
	}
}

// TestTestStep_EvidencePublishOptOutPromisesNoPublication: the agent must not be
// told its files will be linked from the pull request when they will not be.
func TestTestStep_EvidencePublishOptOutPromisesNoPublication(t *testing.T) {
	t.Parallel()
	dir, baseSHA, headSHA := setupGitRepo(t)
	ag := &mockAgent{
		name: "test",
		runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
			return &agent.Result{Output: json.RawMessage(`{"findings":[],"summary":"","tested":["manual evidence check"],"testing_summary":"checked evidence","artifacts":[],"scenarios":[{"name":"user sees the change","result":"pass","live":true,"evidence":"manual evidence check","reason":""}],"verdict":"go"}`)}, nil
		},
	}
	sctx := newTestContextWithDBRecords(t, ag, dir, baseSHA, headSHA, config.Commands{})
	refuseEvidencePublication(t, sctx, "")
	if _, err := (&TestStep{}).Execute(sctx); err != nil {
		t.Fatal(err)
	}
	prompt := ag.calls[0].Prompt
	if want := "Write new evidence files into this evidence directory, never into the worktree: " + sctx.EvidenceDir; !strings.Contains(prompt, want) {
		t.Fatalf("prompt missing %q:\n%s", want, prompt)
	}
	if _, err := os.Stat(sctx.EvidenceDir); err != nil {
		t.Fatal(fmt.Errorf("evidence is no longer collected locally: %w", err))
	}
}
