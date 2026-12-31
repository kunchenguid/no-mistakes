//go:build e2e

package e2e

import (
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/types"
)

// TestAxiRunRepeatedSkipFlagsAreCombined covers issue #1985: only the last
// --skip used to survive, so this run pushed and opened a PR.
func TestAxiRunRepeatedSkipFlagsAreCombined(t *testing.T) {
	h := NewHarness(t, SetupOpts{Agent: "claude"})
	statePath := setupStatefulGitHub(t, h)
	if out, err := h.Run("init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	const branch = "feature/repeated-skip"
	h.CommitChange(branch, "s.txt", "s\n", "add repeated skip fixture")
	wt := h.AddWorktree(branch)
	out, err := h.RunInDir(wt, "axi", "run", "--intent", "validate without publishing", "--skip", "push", "--skip", "pr", "--skip", "ci")
	if err != nil {
		t.Fatalf("axi run: %v\n%s", err, out)
	}
	run := h.WaitForRun(branch, 3*time.Minute)
	for _, name := range []types.StepName{types.StepPush, types.StepPR, types.StepCI} {
		if step, ok := findStep(run.Steps, name); !ok || step.Status != types.StepStatusSkipped {
			t.Errorf("%s step status = %q, want skipped", name, step.Status)
		}
	}
	if review, ok := findStep(run.Steps, types.StepReview); !ok || review.Status != types.StepStatusCompleted {
		t.Errorf("review step status = %q, want completed", review.Status)
	}
	if body := readStatefulGHRaw(statePath); body != "" {
		t.Errorf("a run skipping pr opened a PR:\n%s", body)
	}
}
