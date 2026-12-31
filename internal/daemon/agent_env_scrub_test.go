package daemon

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/runenv"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// TestNewPipelineAgent_AppliesAgentEnvScrub is the production-wiring half of
// agent_env_scrub: the agent the daemon builds for a run removes the
// configured variables from the environment of a shell the agent starts, while
// the same setup with the setting off keeps them. internal/agent owns the
// per-adapter and managed-server proofs.
func TestNewPipelineAgent_AppliesAgentEnvScrub(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake agent")
	}
	t.Setenv("SSH_AUTH_SOCK", "/run/user/ambient/agent.sock")
	t.Setenv("SSH_AGENT_PID", "4242")

	for _, tc := range []struct {
		name  string
		scrub []string
		want  string
	}{
		{"off", nil, "sock:set pid:set"},
		{"default list", config.DefaultAgentEnvScrubVariables, "sock: pid:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			capture := filepath.Join(dir, "env.txt")
			bin := filepath.Join(dir, "codex")
			script := "#!/bin/sh\n" +
				"sh -c 'printf \"sock:%s pid:%s\\n\" \"${SSH_AUTH_SOCK+set}\" \"${SSH_AGENT_PID+set}\"' > \"$CAPTURE_FILE\"\n" +
				"printf '%s\\n' '{\"type\":\"item.completed\",\"item\":{\"type\":\"agent_message\",\"text\":\"ok\"}}'\n" +
				"printf '%s\\n' '{\"type\":\"turn.completed\",\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}'\n"
			if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			cfg := &config.Config{
				Agent:             types.AgentCodex,
				AgentPathOverride: map[string]string{"codex": bin},
				AgentEnvScrub:     tc.scrub,
			}
			ag, _, err := newPipelineAgent(context.Background(), cfg, t.TempDir(), func(name string) (string, error) { return name, nil }, runenv.Overlay{Set: map[string]string{"CAPTURE_FILE": capture}}, nil)
			if err != nil {
				t.Fatalf("newPipelineAgent: %v", err)
			}
			defer ag.Close()
			if _, err := ag.Run(context.Background(), agent.RunOpts{Prompt: "test", CWD: dir}); err != nil {
				t.Fatalf("Run: %v", err)
			}
			data, err := os.ReadFile(capture)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.TrimSpace(string(data)); got != tc.want {
				t.Fatalf("agent shell environment = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNewPipelineAgentRefusesScrubbingPinnedIdentity(t *testing.T) {
	for _, variable := range []string{"GH_TOKEN", "GH_ENTERPRISE_TOKEN", "GH_CONFIG_DIR", "GLAB_CONFIG_DIR"} {
		cfg := &config.Config{Agent: types.AgentCodex, AgentEnvScrub: []string{variable}}
		ag, _, err := newPipelineAgent(context.Background(), cfg, t.TempDir(), func(name string) (string, error) { return name, nil }, runenv.Overlay{Set: map[string]string{variable: "private-value"}}, nil)
		if ag != nil {
			ag.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "reserved") || strings.Contains(err.Error(), "private-value") {
			t.Fatalf("expected pinned identity refusal: %v", err)
		}
	}
}
