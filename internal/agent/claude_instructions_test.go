package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testInstructions = "Review the code changes.\n\nRules:\n- Report every defect."

// claudeInstructionsObservation is what the helper process received: its
// arguments, its stdin, and the content of the system prompt file.
type claudeInstructionsObservation struct {
	Args         []string
	Stdin        string
	Path         string
	Instructions string
}

func runClaudeInstructionsHelper(t *testing.T, optIn bool, extraArgs []string, opts RunOpts) claudeInstructionsObservation {
	t.Helper()
	out := filepath.Join(t.TempDir(), "observation.json")
	t.Setenv("NM_CLAUDE_STDIN_HELPER", "instructions")
	t.Setenv("NM_CLAUDE_STDIN_OBSERVATION", out)
	a := newClaudeStdinHelperAgent(t)
	a.systemPromptInstructions = optIn
	a.extraArgs = append(a.extraArgs, extraArgs...)
	opts.CWD = t.TempDir()
	if _, err := a.runOnce(context.Background(), opts); err != nil {
		t.Fatalf("runOnce: %v", err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var got claudeInstructionsObservation
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestClaudeAgent_SystemPromptInstructions(t *testing.T) {
	prompt := "Workspace boundary.\n\n" + testInstructions + "\n\nContext:\n- branch: feature"
	got := runClaudeInstructionsHelper(t, true, nil, RunOpts{Prompt: prompt, Instructions: testInstructions})

	if !strings.Contains(got.Instructions, testInstructions) {
		t.Errorf("system prompt file = %q, want the instructions", got.Instructions)
	}
	if strings.Contains(got.Stdin, testInstructions) {
		t.Errorf("user message repeats the instructions: %q", got.Stdin)
	}
	for _, want := range []string{"Workspace boundary.", claudeInstructionsPointer, "- branch: feature"} {
		if !strings.Contains(got.Stdin, want) {
			t.Errorf("user message %q is missing %q", got.Stdin, want)
		}
	}
	// Without this flag the working directory stays ahead of the instructions
	// and every run writes them to the cache again.
	if !slicesContain(got.Args, "--exclude-dynamic-system-prompt-sections") {
		t.Errorf("args %v keep the working directory in the system prompt", got.Args)
	}
	if strings.Contains(strings.Join(got.Args, " "), "Report every defect") {
		t.Errorf("instructions leaked into argv: %v", got.Args)
	}
	if _, err := os.Stat(got.Path); !os.IsNotExist(err) {
		t.Errorf("system prompt file %s was not removed: %v", got.Path, err)
	}
}

func TestClaudeAgent_CompletePromptWhenInstructionsCannotMove(t *testing.T) {
	prompt := testInstructions + "\n\nContext:\n- branch: feature"
	tests := []struct {
		name      string
		optIn     bool
		extraArgs []string
		opts      RunOpts
	}{
		{name: "not opted in", opts: RunOpts{Prompt: prompt, Instructions: testInstructions}},
		{name: "no instructions", optIn: true, opts: RunOpts{Prompt: prompt}},
		{name: "instructions are not part of the prompt", optIn: true, opts: RunOpts{Prompt: prompt, Instructions: "other"}},
		{name: "resumed session", optIn: true, opts: RunOpts{Prompt: prompt, Instructions: testInstructions, Session: &SessionRef{ID: "s1"}}},
		{name: "operator appends text", optIn: true, extraArgs: []string{"--append-system-prompt", "operator"}, opts: RunOpts{Prompt: prompt, Instructions: testInstructions}},
		{name: "operator appends text with equals", optIn: true, extraArgs: []string{"--append-system-prompt=operator"}, opts: RunOpts{Prompt: prompt, Instructions: testInstructions}},
		{name: "operator appends a file", optIn: true, extraArgs: []string{"--append-system-prompt-file=operator.txt"}, opts: RunOpts{Prompt: prompt, Instructions: testInstructions}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := runClaudeInstructionsHelper(t, tt.optIn, tt.extraArgs, tt.opts)
			if got.Stdin != prompt {
				t.Errorf("user message = %q, want the complete prompt", got.Stdin)
			}
			if slicesContain(got.Args, "--append-system-prompt-file") || slicesContain(got.Args, "--exclude-dynamic-system-prompt-sections") {
				t.Errorf("args %v change the system prompt", got.Args)
			}
			for _, arg := range tt.extraArgs {
				if !slicesContain(got.Args, arg) {
					t.Errorf("args %v lost the operator's %q", got.Args, arg)
				}
			}
		})
	}
}
