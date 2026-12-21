package agent

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/runenv"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

func TestGitSafeEnvAppliesRunOverlayBeforeGateEnvironment(t *testing.T) {
	t.Setenv("GH_TOKEN", "ambient-token")
	env := gitSafeEnvWithOverlay("/work/dir", runenv.Overlay{
		Set:   map[string]string{"GH_CONFIG_DIR": "/profiles/personal"},
		Unset: []string{"GH_TOKEN"},
	})
	resolved := resolveAgentEnv(env)

	if _, ok := resolved["GH_TOKEN"]; ok {
		t.Fatal("GH_TOKEN remained in agent environment")
	}
	if got := resolved["GH_CONFIG_DIR"]; got != "/profiles/personal" {
		t.Fatalf("GH_CONFIG_DIR = %q, want /profiles/personal", got)
	}
	if got := resolved[GateRoleEnvVar]; got != "1" {
		t.Fatalf("%s = %q, want 1", GateRoleEnvVar, got)
	}
	if got := resolved[CompactAdviserDisableEnvVar]; got != "1" {
		t.Fatalf("%s = %q, want 1", CompactAdviserDisableEnvVar, got)
	}
}

func resolveAgentEnv(env []string) map[string]string {
	m := map[string]string{}
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		m[k] = v
	}
	return m
}

func TestGitSafeEnv_DisablesInteractiveGit(t *testing.T) {
	t.Setenv("GIT_EDITOR", "vim")

	resolved := resolveAgentEnv(gitSafeEnv("/work/dir"))

	if resolved["GIT_EDITOR"] != "true" {
		t.Errorf("GIT_EDITOR = %q, want \"true\"", resolved["GIT_EDITOR"])
	}
	if resolved["GIT_SEQUENCE_EDITOR"] != "true" {
		t.Errorf("GIT_SEQUENCE_EDITOR = %q, want \"true\"", resolved["GIT_SEQUENCE_EDITOR"])
	}
	if resolved["GIT_TERMINAL_PROMPT"] != "0" {
		t.Errorf("GIT_TERMINAL_PROMPT = %q, want \"0\"", resolved["GIT_TERMINAL_PROMPT"])
	}
}

// TestGitSafeEnv_CouplesPWDToWorkdir guards the regression where assigning
// cmd.Env dropped os/exec's automatic PWD=cmd.Dir, making os.Getwd in the agent
// report a symlink-resolved path instead of the worktree path.
func TestGitSafeEnv_CouplesPWDToWorkdir(t *testing.T) {
	t.Setenv("PWD", "/somewhere/else")

	resolved := resolveAgentEnv(gitSafeEnv("/work/dir"))

	if runtime.GOOS == "windows" || runtime.GOOS == "plan9" {
		if resolved["PWD"] != "/somewhere/else" {
			t.Errorf("PWD = %q, want ambient PWD on %s", resolved["PWD"], runtime.GOOS)
		}
		return
	}

	if resolved["PWD"] != "/work/dir" {
		t.Errorf("PWD = %q, want \"/work/dir\"", resolved["PWD"])
	}
}

// TestGitSafeEnv_StampsGateRoleMarker locks in the ambient-authority containment
// marker: every spawned gate agent must carry NO_MISTAKES_GATE=1 so a
// cooperating orchestration harness in the target repo can recognize the gate
// agent and refuse to let it drive the fleet. If this regresses, a gate agent
// validating a firstmate-shaped repo becomes indistinguishable from a real
// fleet operator.
func TestGitSafeEnv_StampsGateRoleMarker(t *testing.T) {
	resolved := resolveAgentEnv(gitSafeEnv("/work/dir"))
	if resolved[GateRoleEnvVar] != "1" {
		t.Errorf("%s = %q, want \"1\"", GateRoleEnvVar, resolved[GateRoleEnvVar])
	}
	if resolved[CompactAdviserDisableEnvVar] != "1" {
		t.Errorf("%s = %q, want \"1\"", CompactAdviserDisableEnvVar, resolved[CompactAdviserDisableEnvVar])
	}
}

func TestGitSafeEnvIsObservedBySpawnedProcess(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestAgentEnvProbe$")
	cmd.Env = gitSafeEnv(t.TempDir(), []string{
		"NM_HOME=/isolated/eval",
		GateRoleEnvVar + "=0",
		CompactAdviserDisableEnvVar + "=0",
		"NM_TEST_ENV_PROBE=1",
	})
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("run environment probe: %v", err)
	}
	if got := string(output); !strings.HasPrefix(got, "/isolated/eval|1|1") {
		t.Fatalf("spawned environment = %q, want isolated home, gate marker, and compact-adviser disable", got)
	}
}

// TestEverySupportedAdapterCarriesTheRunOverlayAndGateMarker executes the
// environment every adapter NewWithOptions can build. Native one-shot adapters
// spawn their command directly, OpenCode and Rovo Dev hand the same overlay to
// the shared managed-server launcher, and Cursor plus arbitrary ACP targets go
// through acpx - so the containment marker, compact-adviser disable flag, the
// run-scoped forge overlay, and the operator's agent_env_scrub list are
// asserted per adapter rather than trusted to stay in sync.
func TestEverySupportedAdapterCarriesTheRunOverlayAndGateMarker(t *testing.T) {
	t.Setenv("GH_TOKEN", "ambient-must-not-leak")
	t.Setenv("SSH_AUTH_SOCK", "/run/user/ambient/agent.sock")
	t.Setenv("SSH_AGENT_PID", "4242")
	t.Setenv(GateRoleEnvVar, "0")
	t.Setenv(CompactAdviserDisableEnvVar, "0")

	overlay := runenv.Overlay{
		Set:   map[string]string{"GH_CONFIG_DIR": "/profiles/personal"},
		Unset: []string{"GH_TOKEN"},
	}

	for _, name := range []types.AgentName{
		types.AgentClaude,
		types.AgentCodex,
		types.AgentGrok,
		types.AgentRovoDev,
		types.AgentOpenCode,
		types.AgentPi,
		types.AgentCopilot,
		types.AgentCursor,
		types.AgentDevin,
		types.AgentAntigravity,
		types.AgentName("acp:some-target"),
	} {
		t.Run(string(name), func(t *testing.T) {
			created, err := NewWithOptions(name, "fake-bin", nil, Options{Environment: overlay, EnvScrub: []string{"SSH_AUTH_SOCK", "SSH_AGENT_PID"}})
			if err != nil {
				t.Fatalf("NewWithOptions(%s): %v", name, err)
			}
			scoped, ok := created.(interface {
				gitSafeEnv(dir string, extra ...[]string) []string
			})
			if !ok {
				t.Fatalf("%s (%T) does not carry the run-scoped subprocess context", name, created)
			}

			resolved := resolveAgentEnv(scoped.gitSafeEnv("/work/dir"))
			if got := resolved["GH_CONFIG_DIR"]; got != "/profiles/personal" {
				t.Errorf("GH_CONFIG_DIR = %q, want /profiles/personal", got)
			}
			if _, leaked := resolved["GH_TOKEN"]; leaked {
				t.Error("ambient GH_TOKEN survived into the agent environment")
			}
			if got := resolved[GateRoleEnvVar]; got != "1" {
				t.Errorf("%s = %q, want \"1\"", GateRoleEnvVar, got)
			}
			if got := resolved[CompactAdviserDisableEnvVar]; got != "1" {
				t.Errorf("%s = %q, want \"1\"", CompactAdviserDisableEnvVar, got)
			}

			for _, scrubbed := range []string{"SSH_AUTH_SOCK", "SSH_AGENT_PID"} {
				if _, leaked := resolved[scrubbed]; leaked {
					t.Errorf("agent_env_scrub variable %s survived into the agent environment", scrubbed)
				}
			}
			// The managed-server route hands this same subprocess context to
			// the shared launcher; TestStartServerWithPortAppliesForgeEnvironment
			// and TestStartServerWithPortAppliesEnvScrub spawn the process that
			// observes it.
		})
	}
}

// TestAgentEnvScrubRemovesNamedVariablesAfterEveryAddition pins the ordering
// that makes agent_env_scrub fail closed: a named variable is gone whether it
// came from the daemon environment, the run overlay, or an adapter addition,
// while unrelated variables and the two product stamps survive.
func TestAgentEnvScrubRemovesNamedVariablesAfterEveryAddition(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "/run/user/ambient/agent.sock")
	t.Setenv("HOME", "/home/operator")
	env := agentSubprocessEnv("/work/dir", runenv.Overlay{
		Set: map[string]string{"SSH_AGENT_PID": "4242", "GH_CONFIG_DIR": "/profiles/personal"},
	}, []string{"SSH_AUTH_SOCK", "SSH_AGENT_PID", "NM_ADAPTER_OPTION"}, []string{"SSH_AUTH_SOCK=/tmp/adapter.sock"}, []string{"NM_ADAPTER_OPTION=0", "GROK_DISABLE_AUTOUPDATER=1"})

	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "SSH_AUTH_SOCK", "SSH_AGENT_PID", "NM_ADAPTER_OPTION":
			t.Errorf("scrubbed variable survived: %s", entry)
		}
	}
	resolved := resolveAgentEnv(env)
	for key, want := range map[string]string{
		"HOME":                      "/home/operator",
		"GH_CONFIG_DIR":             "/profiles/personal",
		"GROK_DISABLE_AUTOUPDATER":  "1",
		"GIT_TERMINAL_PROMPT":       "0",
		GateRoleEnvVar:              "1",
		CompactAdviserDisableEnvVar: "1",
	} {
		if got := resolved[key]; got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

// TestAgentEnvScrubOffLeavesTheEnvironmentUnchanged keeps the opt-in contract:
// with no scrub list the environment is exactly the pre-existing one.
func TestAgentEnvScrubOffLeavesTheEnvironmentUnchanged(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "/run/user/ambient/agent.sock")
	t.Setenv("NM_UNRELATED", "preserved")
	extra := []string{"NM_HOME=/isolated/eval"}
	resolved := resolveAgentEnv(agentSubprocessEnv("/work/dir", runenv.Overlay{}, nil, extra))
	for key, want := range map[string]string{"NM_UNRELATED": "preserved", "SSH_AUTH_SOCK": "/run/user/ambient/agent.sock", "NM_HOME": "/isolated/eval", "GIT_TERMINAL_PROMPT": "0", GateRoleEnvVar: "1", CompactAdviserDisableEnvVar: "1"} {
		if resolved[key] != want {
			t.Errorf("unexpected value for %s", key)
		}
	}
}

func TestNewWithOptionsRefusesScrubbingReservedSettings(t *testing.T) {
	for _, stamp := range []string{
		"NM_HOME",
		"NO_MISTAKES_GATE",
		"COMPACT_ADVISER_DISABLE",
		"GIT_EDITOR",
		"GIT_SEQUENCE_EDITOR",
		"GIT_TERMINAL_PROMPT",
		"GIT_OPTIONAL_LOCKS",
		"BASH_DEFAULT_TIMEOUT_MS",
		"BASH_MAX_TIMEOUT_MS",
		"PWD",
		"GROK_MEMORY",
		"GROK_DISABLE_AUTOUPDATER",
		"GROK_CLAUDE_SKILLS_ENABLED",
		"GROK_CLAUDE_RULES_ENABLED",
		"GROK_CLAUDE_AGENTS_ENABLED",
		"GROK_CLAUDE_MCPS_ENABLED",
		"GROK_CLAUDE_HOOKS_ENABLED",
		"GROK_CLAUDE_SESSIONS_ENABLED",
		"GROK_CURSOR_SKILLS_ENABLED",
		"GROK_CURSOR_RULES_ENABLED",
		"GROK_CURSOR_AGENTS_ENABLED",
		"GROK_CURSOR_MCPS_ENABLED",
		"GROK_CURSOR_HOOKS_ENABLED",
		"GROK_CURSOR_SESSIONS_ENABLED",
		"OPENCODE_PASSWORD",
		"OPENCODE_SERVER_PASSWORD",
	} {
		for _, name := range []types.AgentName{types.AgentClaude, types.AgentCodex, types.AgentGrok, types.AgentRovoDev, types.AgentOpenCode, types.AgentPi, types.AgentCopilot, types.AgentAntigravity, types.AgentName("acp:cursor")} {
			if _, err := NewWithOptions(name, "unused", nil, Options{EnvScrub: []string{"SSH_AUTH_SOCK", stamp}}); err == nil || !strings.Contains(err.Error(), stamp) {
				t.Errorf("NewWithOptions %s with %s in EnvScrub: err = %v, want a refusal naming it", name, stamp, err)
			}
		}
	}
}

func TestConfigRefusesEveryReservedSettingInAgentEnvScrub(t *testing.T) {
	for _, stamp := range []string{
		"NM_HOME",
		"NO_MISTAKES_GATE",
		"COMPACT_ADVISER_DISABLE",
		"GIT_EDITOR",
		"GIT_SEQUENCE_EDITOR",
		"GIT_TERMINAL_PROMPT",
		"GIT_OPTIONAL_LOCKS",
		"BASH_DEFAULT_TIMEOUT_MS",
		"BASH_MAX_TIMEOUT_MS",
		"PWD",
		"GROK_MEMORY",
		"GROK_DISABLE_AUTOUPDATER",
		"GROK_CLAUDE_SKILLS_ENABLED",
		"GROK_CLAUDE_RULES_ENABLED",
		"GROK_CLAUDE_AGENTS_ENABLED",
		"GROK_CLAUDE_MCPS_ENABLED",
		"GROK_CLAUDE_HOOKS_ENABLED",
		"GROK_CLAUDE_SESSIONS_ENABLED",
		"GROK_CURSOR_SKILLS_ENABLED",
		"GROK_CURSOR_RULES_ENABLED",
		"GROK_CURSOR_AGENTS_ENABLED",
		"GROK_CURSOR_MCPS_ENABLED",
		"GROK_CURSOR_HOOKS_ENABLED",
		"GROK_CURSOR_SESSIONS_ENABLED",
		"OPENCODE_PASSWORD",
		"OPENCODE_SERVER_PASSWORD",
	} {
		_, err := config.LoadGlobalFromBytes([]byte("agent_env_scrub:\n  enabled: true\n  variables: [" + stamp + "]\n"))
		if err == nil || !strings.Contains(err.Error(), stamp) {
			t.Errorf("LoadGlobalFromBytes with %s in agent_env_scrub.variables: err = %v, want a refusal naming it", stamp, err)
		}
	}
}

// TestGitSafeEnvIsTheEmptyOverlayCase pins the free helper as exactly the
// zero-overlay spelling of the overlay-aware one, so a caller that has no
// run-scoped forge context cannot drift onto a different environment policy.
func TestGitSafeEnvIsTheEmptyOverlayCase(t *testing.T) {
	t.Setenv("NM_UNRELATED", "preserved")
	extra := []string{"NM_HOME=/isolated/eval"}
	for _, env := range [][]string{gitSafeEnv("/work/dir", extra), gitSafeEnvWithOverlay("/work/dir", runenv.Overlay{}, extra)} {
		resolved := resolveAgentEnv(env)
		for key, want := range map[string]string{"NM_UNRELATED": "preserved", "NM_HOME": "/isolated/eval", "GIT_TERMINAL_PROMPT": "0", GateRoleEnvVar: "1", CompactAdviserDisableEnvVar: "1"} {
			if resolved[key] != want {
				t.Errorf("unexpected value for %s", key)
			}
		}
	}
}

func TestAgentEnvProbe(t *testing.T) {
	if os.Getenv("NM_TEST_ENV_PROBE") != "1" {
		return
	}
	fmt.Printf("%s|%s|%s", os.Getenv("NM_HOME"), os.Getenv(GateRoleEnvVar), os.Getenv(CompactAdviserDisableEnvVar))
}

// TestGitSafeEnv_GateMarkerWinsOverAmbient guards that a target repo (or a
// confused parent) cannot pre-empt the marker with its own ambient value: the
// stamp is appended last, and exec resolves duplicate keys to the last
// occurrence.
func TestGitSafeEnv_GateMarkerWinsOverAmbient(t *testing.T) {
	t.Setenv(GateRoleEnvVar, "0")
	resolved := resolveAgentEnv(gitSafeEnv("/work/dir"))
	if resolved[GateRoleEnvVar] != "1" {
		t.Errorf("%s = %q, want \"1\" (managed stamp must win over ambient)", GateRoleEnvVar, resolved[GateRoleEnvVar])
	}
}

// TestGitSafeEnv_CompactAdviserDisableWinsOverOverlay guards that a forge
// profile overlay cannot unset or weaken the compact-adviser kill switch:
// the stamp is appended last, and exec resolves duplicate keys to the last
// occurrence. Default product behavior is always-on disable for agents.
func TestGitSafeEnv_CompactAdviserDisableWinsOverOverlay(t *testing.T) {
	t.Setenv(CompactAdviserDisableEnvVar, "0")
	resolved := resolveAgentEnv(gitSafeEnvWithOverlay("/work/dir", runenv.Overlay{
		Set:   map[string]string{CompactAdviserDisableEnvVar: "false"},
		Unset: []string{CompactAdviserDisableEnvVar},
	}, []string{CompactAdviserDisableEnvVar + "=yes"}))
	if resolved[CompactAdviserDisableEnvVar] != "1" {
		t.Errorf("%s = %q, want \"1\" (managed stamp must win over overlay and extra)", CompactAdviserDisableEnvVar, resolved[CompactAdviserDisableEnvVar])
	}
}

func TestNewWithOptionsSystemRoot(t *testing.T) {
	for _, name := range []string{"SystemRoot", "systemroot", "SYSTEMROOT"} {
		_, err := NewWithOptions(types.AgentCodex, "codex", nil, Options{EnvScrub: []string{name}})
		if (err != nil) != (runtime.GOOS == "windows") {
			t.Fatalf("unexpected SystemRoot result: %v", err)
		}
	}
}

func TestNewWithOptionsRefusesScrubbingRunEnvironment(t *testing.T) {
	for _, variable := range []string{"GH_TOKEN", "GH_ENTERPRISE_TOKEN", "GH_CONFIG_DIR", "GLAB_CONFIG_DIR"} {
		for _, name := range []types.AgentName{types.AgentClaude, types.AgentCodex, types.AgentGrok, types.AgentRovoDev, types.AgentOpenCode, types.AgentPi, types.AgentCopilot, types.AgentAntigravity, types.AgentName("acp:cursor")} {
			t.Run(string(name)+"/"+variable, func(t *testing.T) {
				for _, key := range []string{variable, strings.ToLower(variable)} {
					created, err := NewWithOptions(name, "unused", nil, Options{Environment: runenv.Overlay{Set: map[string]string{key: "private-value"}}, EnvScrub: []string{variable}})
					if created != nil {
						created.Close()
					}
					conflict := key == variable || runtime.GOOS == "windows"
					if conflict {
						if err == nil || !strings.Contains(err.Error(), "reserved") || strings.Contains(err.Error(), "private-value") {
							t.Fatalf("expected safe conflict refusal: %v", err)
						}
					} else if err != nil {
						t.Fatalf("case-sensitive non-conflict refused: %v", err)
					}
				}
				ag, err := NewWithOptions(name, "unused", nil, Options{EnvScrub: []string{variable}})
				if err != nil {
					t.Fatalf("ambient-only scrub refused: %v", err)
				}
				ag.Close()
			})
		}
	}
}
