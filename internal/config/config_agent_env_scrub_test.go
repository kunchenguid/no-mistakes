package config

import (
	"slices"
	"strings"
	"testing"
)

func TestAgentEnvScrubIsOffByDefault(t *testing.T) {
	for _, data := range []string{"{}\n", "agent: codex\n", "agent_env_scrub:\n  enabled: false\n"} {
		global, err := LoadGlobalFromBytes([]byte(data))
		if err != nil {
			t.Fatalf("LoadGlobalFromBytes(%q): %v", data, err)
		}
		if global.AgentEnvScrub != nil {
			t.Errorf("LoadGlobalFromBytes(%q).AgentEnvScrub = %v, want nil (off)", data, global.AgentEnvScrub)
		}
	}
	global, err := LoadGlobal(t.TempDir() + "/missing.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if global.AgentEnvScrub != nil {
		t.Errorf("missing config AgentEnvScrub = %v, want nil", global.AgentEnvScrub)
	}
}

func TestAgentEnvScrubResolvesTheList(t *testing.T) {
	for _, tc := range []struct {
		name, yaml string
		want       []string
	}{
		{"enabled alone uses the ssh agent default", "agent_env_scrub:\n  enabled: true\n", []string{"SSH_AUTH_SOCK", "SSH_AGENT_PID"}},
		{"null variables uses the default", "agent_env_scrub:\n  enabled: true\n  variables:\n", []string{"SSH_AUTH_SOCK", "SSH_AGENT_PID"}},
		{"explicit list replaces the default", "agent_env_scrub:\n  enabled: true\n  variables: [GH_TOKEN, GITHUB_TOKEN]\n", []string{"GH_TOKEN", "GITHUB_TOKEN"}},
		{"duplicates collapse", "agent_env_scrub:\n  enabled: true\n  variables: [SSH_AUTH_SOCK, SSH_AUTH_SOCK, _PRIVATE1]\n", []string{"SSH_AUTH_SOCK", "_PRIVATE1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			global, err := LoadGlobalFromBytes([]byte(tc.yaml))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(global.AgentEnvScrub, tc.want) {
				t.Fatalf("AgentEnvScrub = %v, want %v", global.AgentEnvScrub, tc.want)
			}
			merged := Merge(global, &RepoConfig{})
			if !slices.Equal(merged.AgentEnvScrub, tc.want) {
				t.Fatalf("merged AgentEnvScrub = %v, want %v", merged.AgentEnvScrub, tc.want)
			}
		})
	}
}

// TestAgentEnvScrubFailsClosed: every doubtful shape refuses the config
// instead of running agents with an environment the operator did not ask for.
func TestAgentEnvScrubFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name, yaml, want string
	}{
		{"variables without enabled", "agent_env_scrub:\n  variables: [SSH_AUTH_SOCK]\n", "enabled is not true"},
		{"enabled with an empty list", "agent_env_scrub:\n  enabled: true\n  variables: []\n", "is empty"},
		{"assignment instead of a name", "agent_env_scrub:\n  enabled: true\n  variables: [\"SSH_AUTH_SOCK=\"]\n", "not an environment variable name"},
		{"empty name", "agent_env_scrub:\n  enabled: true\n  variables: [\"\"]\n", "not an environment variable name"},
		{"name with a space", "agent_env_scrub:\n  enabled: true\n  variables: [\"SSH AUTH\"]\n", "not an environment variable name"},
		{"leading digit", "agent_env_scrub:\n  enabled: true\n  variables: [1TOKEN]\n", "not an environment variable name"},
		{"gate marker", "agent_env_scrub:\n  enabled: true\n  variables: [NO_MISTAKES_GATE]\n", "NO_MISTAKES_GATE cannot be removed"},
		{"compact-adviser stamp", "agent_env_scrub:\n  enabled: true\n  variables: [COMPACT_ADVISER_DISABLE]\n", "COMPACT_ADVISER_DISABLE cannot be removed"},
		{"scalar instead of a block", "agent_env_scrub: true\n", "cannot unmarshal"},
		{"misspelled key", "agent_env_scrub:\n  enable: true\n", "enable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadGlobalFromBytes([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("LoadGlobalFromBytes error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// TestAgentEnvScrubIsGlobalOnly: a pushed branch can never turn the setting
// off or change its list.
func TestAgentEnvScrubIsGlobalOnly(t *testing.T) {
	_, err := LoadRepoFromBytes([]byte("agent_env_scrub:\n  enabled: false\n"))
	if err == nil || !strings.Contains(err.Error(), "agent_env_scrub is global-only") {
		t.Fatalf("LoadRepoFromBytes error = %v, want a global-only refusal", err)
	}
}
