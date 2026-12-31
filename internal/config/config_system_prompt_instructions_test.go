package config

import "testing"

func TestSystemPromptInstructionsIsAnOperatorOptIn(t *testing.T) {
	for _, tt := range []struct {
		name, global, repo string
		want               bool
	}{
		{name: "default", global: "agent: claude\n"},
		{name: "operator opts in", global: "system_prompt_instructions: true\n", want: true},
		{name: "repository cannot opt in", global: "agent: claude\n", repo: "system_prompt_instructions: true\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			global, err := LoadGlobalFromBytes([]byte(tt.global))
			if err != nil {
				t.Fatal(err)
			}
			repo, err := LoadRepoFromBytes([]byte(tt.repo))
			if err != nil {
				t.Fatal(err)
			}
			if got := Merge(global, repo).SystemPromptInstructions; got != tt.want {
				t.Errorf("SystemPromptInstructions = %t, want %t", got, tt.want)
			}
		})
	}
}
