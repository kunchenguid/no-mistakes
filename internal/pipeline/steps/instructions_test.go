package steps

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// TestFixedInstructionsLeadThePromptAndCarryNoRunValues runs each step twice,
// in two repositories on two branches. The instructions a turn hands over must
// lead its prompt and be the same text both times, because a value of the run
// in them would end the cached prefix there.
func TestFixedInstructionsLeadThePromptAndCarryNoRunValues(t *testing.T) {
	t.Parallel()
	const finding = `{"findings":[{"id":"f1","severity":"error","file":"feature.txt","line":1,"description":"broken","action":"auto-fix"}],"summary":"one"}`
	tests := []struct {
		name    string
		step    pipeline.Step
		purpose string
		fixing  bool
		cmds    config.Commands
	}{
		{name: "review", step: &ReviewStep{}, purpose: "review"},
		{name: "review fix", step: &ReviewStep{}, purpose: "review-fix", fixing: true},
		{name: "rereview", step: &ReviewStep{}, purpose: "review", fixing: true},
		{name: "test fix", step: &TestStep{}, purpose: "test-fix", fixing: true, cmds: config.Commands{Test: "exit 0"}},
		{name: "document", step: &DocumentStep{}, purpose: "document", cmds: config.Commands{Lint: "exit 0"}},
		{name: "housekeeping", step: &DocumentStep{}, purpose: "housekeeping"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			turn := func(branch string) agent.RunOpts {
				dir, baseSHA, headSHA := setupGitRepo(t)
				ag := &mockAgent{runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
					return &agent.Result{Output: json.RawMessage(cleanReviewJSON)}, nil
				}}
				sctx := newTestContextWithDBRecords(t, ag, dir, baseSHA, headSHA, tt.cmds)
				sctx.Run.Branch = branch
				sctx.Fixing = tt.fixing
				if tt.fixing {
					sctx.PreviousFindings = finding
				}
				// The static output need not satisfy every step; the prompt the
				// turn was sent is what this test reads.
				_, err := tt.step.Execute(sctx)
				for _, call := range ag.calls {
					if call.Purpose != tt.purpose {
						continue
					}
					if call.Instructions == "" || !strings.HasPrefix(call.Prompt, call.Instructions) {
						t.Fatalf("prompt does not start with the handed-over instructions %q:\n%s", call.Instructions, call.Prompt)
					}
					if !strings.Contains(call.Prompt, "- branch: "+branch) || !strings.Contains(call.Prompt, baseSHA) {
						t.Fatalf("prompt lost the run's values:\n%s", call.Prompt)
					}
					return call
				}
				t.Fatalf("no %s turn ran (err: %v)", tt.purpose, err)
				return agent.RunOpts{}
			}
			if first, second := turn("feature-one"), turn("feature-two"); first.Instructions != second.Instructions {
				t.Fatalf("instructions differ between runs:\n%s\n\n%s", first.Instructions, second.Instructions)
			}
		})
	}
}

// TestReviewStep_RetryAndCoverageTurnsCarryTheInstructions covers the review
// turns that build on the first one's prompt.
func TestReviewStep_RetryAndCoverageTurnsCarryTheInstructions(t *testing.T) {
	t.Parallel()
	dir, baseSHA, headSHA := twoFileRepo(t)
	ag := newCoverageScriptedAgent(t, []coverageScript{
		{output: `{"findings":[]}`},
		{output: coverageFindingJSON([]string{"feature.txt"})},
		{onCompletion: true, output: coverageFindingJSON([]string{"feature2.txt"})},
	})
	sctx := newTestContextWithDBRecords(t, ag, dir, baseSHA, headSHA, config.Commands{})
	outcome, err := (&ReviewStep{}).Execute(sctx)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.NeedsApproval || len(ag.calls) != 3 {
		t.Fatalf("needs approval = %t after %d turns, want a clean review after 3", outcome.NeedsApproval, len(ag.calls))
	}
	for i, call := range ag.calls {
		if call.Instructions != reviewInstructions || !strings.HasPrefix(call.Prompt, reviewInstructions) {
			t.Errorf("turn %d (%s) of the %s step lost the review instructions", i+1, call.Purpose, types.StepReview)
		}
	}
}
