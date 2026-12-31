package config

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/kunchenguid/no-mistakes/internal/types"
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
		{"explicit sequence tag", "agent_env_scrub: {enabled: true, variables: !!seq [SSH_AUTH_SOCK]}\n", []string{"SSH_AUTH_SOCK"}},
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
		{"null block", "agent_env_scrub: null\n", "must be a mapping"},
		{"null enabled", "agent_env_scrub: {enabled: null}\n", "must be a boolean"},
		{"string-tagged sequence", "agent_env_scrub: {enabled: true, variables: !!str [SSH_AUTH_SOCK]}\n", "must be a list"},
		{"map-tagged sequence", "agent_env_scrub: {enabled: true, variables: !!map [SSH_AUTH_SOCK]}\n", "must be a list"},
		{"custom-tagged sequence", "agent_env_scrub: {enabled: true, variables: !custom [SSH_AUTH_SOCK]}\n", "must be a list"},
		{"null variables", "agent_env_scrub: {enabled: true, variables: null}\n", "must be a list"},
		{"null entry", "agent_env_scrub: {enabled: true, variables: [GH_TOKEN, null]}\n", "entry 2 must be a string"},
		{"boolean entry", "agent_env_scrub: {enabled: true, variables: [true]}\n", "entry 1 must be a string"},
		{"integer entry", "agent_env_scrub: {enabled: true, variables: [123]}\n", "entry 1 must be a string"},
		{"variables without enabled", "agent_env_scrub:\n  variables: [SSH_AUTH_SOCK]\n", "enabled is not true"},
		{"enabled with an empty list", "agent_env_scrub:\n  enabled: true\n  variables: []\n", "is empty"},
		{"assignment instead of a name", "agent_env_scrub:\n  enabled: true\n  variables: [\"SSH_AUTH_SOCK=\"]\n", "not an environment variable name"},
		{"empty name", "agent_env_scrub:\n  enabled: true\n  variables: [\"\"]\n", "not an environment variable name"},
		{"name with a space", "agent_env_scrub:\n  enabled: true\n  variables: [\"SSH AUTH\"]\n", "not an environment variable name"},
		{"leading digit", "agent_env_scrub:\n  enabled: true\n  variables: [1TOKEN]\n", "not an environment variable name"},
		{"gate marker", "agent_env_scrub:\n  enabled: true\n  variables: [NO_MISTAKES_GATE]\n", "NO_MISTAKES_GATE cannot be removed"},
		{"compact-adviser stamp", "agent_env_scrub:\n  enabled: true\n  variables: [COMPACT_ADVISER_DISABLE]\n", "COMPACT_ADVISER_DISABLE cannot be removed"},
		{"scalar instead of a block", "agent_env_scrub: true\n", "must be a mapping"},
		{"misspelled key", "agent_env_scrub:\n  enable: true\n", "unknown field"},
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

func TestAgentEnvScrubDiagnosticHidesInvalidValue(t *testing.T) {
	_, err := LoadGlobalFromBytes([]byte("agent_env_scrub: {enabled: true, variables: ['GH_TOKEN=private-credential']}"))
	if err == nil || !strings.Contains(err.Error(), "entry 1") || strings.Contains(err.Error(), "private-credential") {
		t.Fatalf("unsafe diagnostic: %v", err)
	}
}

func TestAgentEnvScrubSystemRoot(t *testing.T) {
	for _, name := range []string{"SystemRoot", "SYSTEMROOT", "systemroot"} {
		_, err := LoadGlobalFromBytes([]byte("agent_env_scrub: {enabled: true, variables: [" + name + "]}"))
		if (err != nil) != (runtime.GOOS == "windows") {
			t.Fatalf("unexpected SystemRoot result: %v", err)
		}
	}
}

func TestRovoProbeRefusesReservedEnvScrub(t *testing.T) {
	for _, name := range []string{"NM_HOME", "NO_MISTAKES_GATE"} {
		if _, err := probeRovoDevSupport(context.Background(), "unused", []string{"SSH_AUTH_SOCK", name}); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("probe with %s in scrub: err = %v, want a refusal naming it", name, err)
		}
	}
}

func TestRovoProbeAppliesEnvScrub(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX probe fixture")
	}
	t.Setenv("SSH_AUTH_SOCK", "ambient")
	for _, selection := range []types.AgentName{types.AgentAuto, types.AgentRovoDev} {
		t.Run(string(selection), func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "acli")
			if err := os.WriteFile(bin, []byte("#!/bin/sh\n[ \"${SSH_AUTH_SOCK+set}\" != set ]\n"), 0700); err != nil {
				t.Fatal(err)
			}
			cfg := &Config{Agent: selection, AgentPathOverride: map[string]string{"rovodev": bin}, AgentEnvScrub: []string{"SSH_AUTH_SOCK"}}
			err := cfg.ResolveAgent(context.Background(), func(name string) (string, error) {
				if name == bin {
					return bin, nil
				}
				return "", exec.ErrNotFound
			})
			if err != nil || cfg.Agent != types.AgentRovoDev {
				t.Fatalf("probe failed: %v", err)
			}
		})
	}
}
