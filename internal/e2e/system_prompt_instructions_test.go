//go:build e2e

package e2e

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/types"
)

// TestSystemPromptInstructionsJourney drives a full run through the real
// daemon with system_prompt_instructions on. The fake claude reads the system
// prompt file, so a run that completes shows the file existed for each turn.
func TestSystemPromptInstructionsJourney(t *testing.T) {
	h := NewHarness(t, SetupOpts{Agent: "claude", GlobalConfigExtra: "system_prompt_instructions: true"})
	if out, err := h.Run("init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	h.CommitChange("cached-instructions", "feature.txt", "hello\n", "add feature")
	h.PushToGate("cached-instructions")
	run := h.WaitForRun("cached-instructions", 90*time.Second)
	if run.Status != types.RunCompleted {
		t.Fatalf("run status = %s, want completed", run.Status)
	}
	review := findInvocationContaining(h.AgentInvocations(), "Review the code changes and return structured findings")
	if review == "" {
		t.Fatal("no review turn received the review instructions")
	}
	for _, inv := range h.AgentInvocations() {
		if inv.Prompt != review {
			continue
		}
		if !slices.Contains(inv.Args, "--append-system-prompt-file") {
			t.Errorf("review turn args %v do not carry the instructions as a system prompt", inv.Args)
		}
		if n := strings.Count(inv.Prompt, "Review the code changes and return structured findings"); n != 1 {
			t.Errorf("review instructions reached the agent %d times, want once", n)
		}
	}
}
