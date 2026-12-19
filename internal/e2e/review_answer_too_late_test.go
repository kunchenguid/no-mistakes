//go:build e2e

package e2e

import (
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/types"
)

// TestAxiAnswerLateAfterReviewCloseKeepsTheRecordingProves the answer-handler
// half of the too-late contract: a late answer lands after the Review gate
// closed (here an operator approved the parked review while a question was
// still open, and the run moved on to the Test gate). The handler records the
// answer first, then its release attempt is refused too late - and the note
// the operator sees must keep both facts: recorded AND already closed, never
// the contradictory "nothing was recorded" clause that denied the recording.
func TestAxiAnswerLateAfterReviewCloseKeepsTheRecording(t *testing.T) {
	scenario := writeScenario(t, "late-answer-after-close.yaml", `actions:
  - match: "Review the code changes and return structured findings"
    text: "asked one question"
    ask_questions:
`+question("q1", "Should the flag default to off?")+`
    structured:
      findings: []
      summary: "one question open"
      risk_level: medium
      risk_rationale: "a question is open"
      risk_scope: source-or-external
  - match: "You are validating a code change by driving the product itself."
    text: "test gate finding"
    structured:
      findings:
        - id: "test-only"
          severity: warning
          file: "feature.txt"
          line: 2
          description: "test gate finding"
          action: ask-user
      summary: "targeted test flagged issues"
      tested:
        - "fakeagent: simulated test run"
      testing_summary: "simulated tests ran"
      scenarios:
        - name: "fakeagent: simulated end-to-end scenario"
          result: pass
          live: true
          evidence: "fakeagent: simulated test run"
          reason: ""
      verdict: go
      artifacts: []
`)
	h, branch := answerFollowHarness(t, scenario)

	runOut, err := h.Run("axi", "run", "--intent", "answer after the review gate closed", "--skip", "document,lint,pr,ci")
	if err != nil {
		t.Fatalf("axi run: %v\n%s", err, runOut)
	}
	if !strings.Contains(runOut, "question-q1") {
		t.Fatalf("axi run did not park on the reviewer's question:\n%s", runOut)
	}

	// An explicit approve is allowed even with the question open: it closes
	// the whole Review step, and respond follows the run to the parked Test
	// gate - exactly the stable late-answer state.
	if out, err := h.Run("axi", "respond", "--action", "approve"); err != nil {
		t.Fatalf("approve the parked review gate: %v\n%s", err, out)
	}
	run := waitForStepStatus(t, h, branch, types.StepTest, types.StepStatusAwaitingApproval, 60*time.Second)
	if run == nil {
		t.Fatal("the run never parked at the test gate after the review was approved")
	}

	// The late answer is recorded, and its note must not deny the recording.
	answered, err := h.Run("axi", "answer", "--question", "q1", "--answer", "default off", "--by", "captain")
	if err != nil {
		t.Fatalf("late answer: %v\n%s", err, answered)
	}
	if !strings.Contains(answered, "recorded") {
		t.Fatalf("late answer did not report the recording:\n%s", answered)
	}
	if !strings.Contains(answered, "had already closed") {
		t.Fatalf("late answer note did not name the closed review gate:\n%s", answered)
	}
	if strings.Contains(answered, "nothing was recorded") {
		t.Fatalf("late answer note denied the recording it just made:\n%s", answered)
	}
	t.Logf("axi answer (late, after the review gate closed):\n%s", answered)

	// The gate stays parked and the run still finishes under its own verdict.
	if out, err := h.Run("axi", "respond", "--step", "test", "--action", "approve"); err != nil {
		t.Fatalf("approve the test gate after the late answer: %v\n%s", err, out)
	}
	final := waitForRunIDStatus(t, h, run.ID, types.RunCompleted, 60*time.Second)
	if final.HeadSHA == "" {
		t.Fatalf("completed run has no head: %+v", final)
	}
}
