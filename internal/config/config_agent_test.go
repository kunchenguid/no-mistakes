package config

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/types"
)

func TestAgentPath_Override(t *testing.T) {
	cfg := &Config{
		Agent:             types.AgentClaude,
		AgentPathOverride: map[string]string{"claude": "/custom/claude"},
	}
	if got := cfg.AgentPath(); got != "/custom/claude" {
		t.Errorf("AgentPath() = %q, want %q", got, "/custom/claude")
	}
}

func TestAgentPath_DefaultBinaries(t *testing.T) {
	tests := []struct {
		agent types.AgentName
		want  string
	}{
		{types.AgentClaude, "claude"},
		{types.AgentCodex, "codex"},
		{types.AgentGrok, "grok"},
		{types.AgentRovoDev, "acli"},
		{types.AgentOpenCode, "opencode"},
		{types.AgentPi, "pi"},
		{types.AgentCopilot, "copilot"},
	}
	for _, tt := range tests {
		cfg := &Config{Agent: tt.agent}
		if got := cfg.AgentPath(); got != tt.want {
			t.Errorf("AgentPath() for %q = %q, want %q", tt.agent, got, tt.want)
		}
	}
}

func TestResolveAgentExplicitGrok(t *testing.T) {
	cfg := &Config{Agent: types.AgentGrok}
	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		if bin != "grok" {
			t.Fatalf("lookPath(%q), want grok", bin)
		}
		return "/usr/local/bin/grok", nil
	})
	if err != nil {
		t.Fatalf("ResolveAgent() error = %v", err)
	}
	if cfg.Agent != types.AgentGrok {
		t.Fatalf("agent = %q, want grok", cfg.Agent)
	}
}

func TestResolveAgentAutoFallsBackToGrok(t *testing.T) {
	cfg := &Config{Agent: types.AgentAuto}
	var probes []string
	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		probes = append(probes, bin)
		if bin == "grok" {
			return "/usr/local/bin/grok", nil
		}
		return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
	})
	if err != nil {
		t.Fatalf("ResolveAgent() error = %v", err)
	}
	if cfg.Agent != types.AgentGrok {
		t.Fatalf("agent = %q, want grok", cfg.Agent)
	}
	want := []string{"claude", "codex", "grok"}
	if len(probes) != len(want) {
		t.Fatalf("probe order = %v, want %v", probes, want)
	}
	for i := range want {
		if probes[i] != want[i] {
			t.Fatalf("probe order = %v, want %v", probes, want)
		}
	}
}

func TestAgentPath_ACPAndAliasesUseAcpxPath(t *testing.T) {
	tests := []struct {
		name string
		cfg  *Config
		want string
	}{
		{name: "default", cfg: &Config{Agent: "acp:gemini"}, want: "acpx"},
		{name: "override", cfg: &Config{Agent: "acp:gemini", ACPXPath: "/opt/bin/acpx"}, want: "/opt/bin/acpx"},
		{name: "alias-default", cfg: &Config{Agent: types.AgentCursor}, want: "acpx"},
		{name: "alias-override", cfg: &Config{Agent: types.AgentCursor, ACPXPath: "/opt/bin/acpx"}, want: "/opt/bin/acpx"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.cfg.AgentPath(); got != tt.want {
				t.Errorf("AgentPath() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestParseLogLevel(t *testing.T) {
	tests := []struct {
		input string
		want  slog.Level
	}{
		{"debug", slog.LevelDebug},
		{"info", slog.LevelInfo},
		{"warn", slog.LevelWarn},
		{"error", slog.LevelError},
		{"", slog.LevelInfo},
		{"unknown", slog.LevelInfo},
		{"DEBUG", slog.LevelInfo}, // case-sensitive, unrecognized defaults to info
	}
	for _, tt := range tests {
		got := ParseLogLevel(tt.input)
		if got != tt.want {
			t.Errorf("ParseLogLevel(%q) = %v, want %v", tt.input, got, tt.want)
		}
	}
}

func TestResolveAgent_ExplicitAgent(t *testing.T) {
	cfg := &Config{Agent: types.AgentCodex}
	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		if bin != "codex" {
			t.Fatalf("lookPath(%q), want codex", bin)
		}
		return "/usr/local/bin/codex", nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Agent != types.AgentCodex {
		t.Errorf("agent = %q, want %q", cfg.Agent, types.AgentCodex)
	}
}

func TestResolveAgent_ExplicitAgentMustBeRunnable(t *testing.T) {
	cfg := &Config{Agent: types.AgentCodex}
	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
	})
	if err == nil {
		t.Fatal("expected unavailable explicit agent to fail resolution")
	}
	for _, want := range []string{"no runnable agent", "codex", "gate cannot validate"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("ResolveAgent() error should contain %q, got: %v", want, err)
		}
	}
}

func TestResolveAgent_ExplicitACPAgent(t *testing.T) {
	cfg := &Config{Agent: "acp:gemini"}
	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		if bin != "acpx" {
			t.Fatalf("lookPath(%q), want acpx", bin)
		}
		return "/usr/local/bin/acpx", nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Agent != "acp:gemini" {
		t.Errorf("agent = %q, want %q", cfg.Agent, "acp:gemini")
	}
}

func TestResolveAgent_ExplicitACPAgentMustHaveACPX(t *testing.T) {
	cfg := &Config{Agent: "acp:gemini"}
	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
	})
	if err == nil {
		t.Fatal("expected ACP agent without acpx to fail resolution")
	}
	for _, want := range []string{"no runnable agent", "acp:gemini", "acpx", "gate cannot validate"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("ResolveAgent() error should contain %q, got: %v", want, err)
		}
	}
}

func TestLoadGlobal_ACPConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	data := []byte(`agent: acp:gemini
acpx_path: /opt/bin/acpx
acp_registry_overrides:
  local-gemini: node /tmp/mock-acp.mjs
`)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfg, err := LoadGlobal(path)
	if err != nil {
		t.Fatalf("LoadGlobal() error = %v", err)
	}
	if cfg.Agent != "acp:gemini" {
		t.Errorf("agent = %q, want acp:gemini", cfg.Agent)
	}
	if cfg.ACPXPath != "/opt/bin/acpx" {
		t.Errorf("ACPXPath = %q, want /opt/bin/acpx", cfg.ACPXPath)
	}
	if got := cfg.ACPRegistryOverrides["local-gemini"]; got != "node /tmp/mock-acp.mjs" {
		t.Errorf("ACPRegistryOverrides[local-gemini] = %q", got)
	}
}

func TestResolveAgent_AutoPicksFirstAvailable(t *testing.T) {
	cfg := &Config{Agent: types.AgentAuto}
	// Simulate: claude not found, codex found
	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		if bin == "codex" {
			return "/usr/bin/codex", nil
		}
		return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Agent != types.AgentCodex {
		t.Errorf("agent = %q, want %q", cfg.Agent, types.AgentCodex)
	}
}

func TestResolveAgent_ListPicksFirstAvailableAndKeepsFallbacks(t *testing.T) {
	cfg := &Config{Agents: []types.AgentName{types.AgentClaude, types.AgentCodex, types.AgentPi}}

	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		switch bin {
		case "codex", "pi":
			return "/usr/bin/" + bin, nil
		default:
			return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
		}
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Agent != types.AgentCodex {
		t.Errorf("agent = %q, want %q", cfg.Agent, types.AgentCodex)
	}
	want := []types.AgentName{types.AgentCodex, types.AgentPi}
	if len(cfg.Agents) != len(want) {
		t.Fatalf("agents = %v, want %v", cfg.Agents, want)
	}
	for i := range want {
		if cfg.Agents[i] != want[i] {
			t.Fatalf("agents = %v, want %v", cfg.Agents, want)
		}
	}
}

func TestResolveAgent_ListDeduplicatesEquivalentACPTargets(t *testing.T) {
	tests := []struct {
		name       string
		candidates []types.AgentName
		want       types.AgentName
	}{
		{name: "alias before target", candidates: []types.AgentName{types.AgentCursor, "acp:cursor"}, want: types.AgentCursor},
		{name: "target before alias", candidates: []types.AgentName{"acp:cursor", types.AgentCursor}, want: "acp:cursor"},
		{name: "auto before target", candidates: []types.AgentName{types.AgentAuto, "acp:cursor"}, want: types.AgentCursor},
		{name: "devin alias before target", candidates: []types.AgentName{types.AgentDevin, "acp:devin"}, want: types.AgentDevin},
		{name: "devin target before alias", candidates: []types.AgentName{"acp:devin", types.AgentDevin}, want: "acp:devin"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &Config{Agents: tt.candidates}
			err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
				switch bin {
				case "cursor-agent", "devin", "acpx":
					return "/usr/bin/" + bin, nil
				default:
					return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
				}
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg.Agent != tt.want {
				t.Errorf("agent = %q, want %q", cfg.Agent, tt.want)
			}
			if len(cfg.Agents) != 1 || cfg.Agents[0] != tt.want {
				t.Fatalf("agents = %v, want [%s]", cfg.Agents, tt.want)
			}
		})
	}
}

func TestResolveAgent_ListSkipsUnavailableAuto(t *testing.T) {
	cfg := &Config{Agents: []types.AgentName{types.AgentAuto, "acp:gemini"}}

	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		if bin == "acpx" {
			return "/usr/bin/acpx", nil
		}
		return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Agent != "acp:gemini" {
		t.Errorf("agent = %q, want acp:gemini", cfg.Agent)
	}
	if len(cfg.Agents) != 1 || cfg.Agents[0] != "acp:gemini" {
		t.Fatalf("agents = %v, want [acp:gemini]", cfg.Agents)
	}
}

func TestResolveAgent_AutoPicksClaude(t *testing.T) {
	cfg := &Config{Agent: types.AgentAuto}
	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		if bin == "claude" {
			return "/usr/bin/claude", nil
		}
		return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Agent != types.AgentClaude {
		t.Errorf("agent = %q, want %q", cfg.Agent, types.AgentClaude)
	}
}

func TestResolveAgent_AutoRespectsPathOverride(t *testing.T) {
	cfg := &Config{
		Agent:             types.AgentAuto,
		AgentPathOverride: map[string]string{"opencode": "/custom/opencode"},
	}
	// Only opencode override path exists
	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		if bin == "/custom/opencode" {
			return "/custom/opencode", nil
		}
		return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Agent != types.AgentOpenCode {
		t.Errorf("agent = %q, want %q", cfg.Agent, types.AgentOpenCode)
	}
}

func TestResolveAgent_AutoSkipsMissingOverrideAndFallsBack(t *testing.T) {
	cfg := &Config{
		Agent:             types.AgentAuto,
		AgentPathOverride: map[string]string{"claude": "/custom/claude"},
	}

	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		switch bin {
		case "/custom/claude":
			return "", &exec.Error{Name: bin, Err: fs.ErrNotExist}
		case "codex":
			return "/usr/bin/codex", nil
		default:
			return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
		}
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Agent != types.AgentCodex {
		t.Errorf("agent = %q, want %q", cfg.Agent, types.AgentCodex)
	}
}

func TestResolveAgent_AutoSkipsRovoDevWithoutSubcommand(t *testing.T) {
	cfg := &Config{Agent: types.AgentAuto}
	originalProbe := probeRovoDevSupport
	probeRovoDevSupport = func(_ context.Context, bin string) (bool, error) {
		if bin != "/usr/bin/acli" {
			t.Fatalf("unexpected rovodev probe for %q", bin)
		}
		return false, nil
	}
	t.Cleanup(func() {
		probeRovoDevSupport = originalProbe
	})

	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		switch bin {
		case "claude", "codex", "grok", "opencode", "rovo", "pi", "copilot", "agy", "cursor-agent", "devin", "acpx":
			return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
		case "acli":
			return "/usr/bin/acli", nil
		default:
			t.Fatalf("unexpected probe for %q", bin)
			return "", nil
		}
	})

	if err == nil {
		t.Fatal("expected error when rovodev subcommand is unavailable")
	}
	if cfg.Agent != types.AgentAuto {
		t.Errorf("agent = %q, want %q", cfg.Agent, types.AgentAuto)
	}
}

func TestResolveAgent_AutoReturnsRovoDevProbeExitError(t *testing.T) {
	cfg := &Config{Agent: types.AgentAuto}
	script := filepath.Join(t.TempDir(), "acli")
	contents := []byte("#!/bin/sh\nexit 1\n")
	if runtime.GOOS == "windows" {
		script += ".cmd"
		contents = []byte("@echo off\r\nexit /b 1\r\n")
	}
	if err := os.WriteFile(script, contents, 0o755); err != nil {
		t.Fatalf("write probe script: %v", err)
	}

	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		switch bin {
		case "claude", "codex", "grok", "opencode", "pi":
			return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
		case "acli":
			return script, nil
		default:
			t.Fatalf("unexpected probe for %q", bin)
			return "", nil
		}
	})

	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("expected exit error, got %v", err)
	}
	if cfg.Agent != types.AgentAuto {
		t.Errorf("agent = %q, want %q", cfg.Agent, types.AgentAuto)
	}
}

func TestResolveAgent_AutoReturnsOverrideProbeError(t *testing.T) {
	cfg := &Config{
		Agent:             types.AgentAuto,
		AgentPathOverride: map[string]string{"claude": "/custom/claude"},
	}
	wantErr := &exec.Error{Name: "/custom/claude", Err: fs.ErrPermission}

	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		if bin == "/custom/claude" {
			return "", wantErr
		}
		return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
	})

	if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("expected permission error, got %v", err)
	}
	if cfg.Agent != types.AgentAuto {
		t.Errorf("agent = %q, want %q", cfg.Agent, types.AgentAuto)
	}
}

func TestResolveAgent_AutoNoneAvailable(t *testing.T) {
	cfg := &Config{Agent: types.AgentAuto}
	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
	})
	if err == nil {
		t.Fatal("expected error when no agents found")
	}
	if !strings.Contains(err.Error(), "no runnable agent found") {
		t.Errorf("expected 'no runnable agent found' in error, got: %v", err)
	}
	if !strings.Contains(err.Error(), "config") {
		t.Errorf("expected config guidance in error, got: %v", err)
	}
}

func TestResolveAgent_AutoNoneAvailableIncludesOverridePaths(t *testing.T) {
	cfg := &Config{
		Agent: types.AgentAuto,
		AgentPathOverride: map[string]string{
			"claude":   "/custom/claude",
			"rovodev":  "/custom/acli",
			"opencode": "/custom/opencode",
		},
	}

	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
	})

	if err == nil {
		t.Fatal("expected error when no agents found")
	}
	for _, want := range []string{"/custom/claude", "/custom/opencode", "/custom/acli"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("expected error to mention %q, got: %v", want, err)
		}
	}
}

func TestResolveAgent_AutoSkipsACPAliasWithoutAcpx(t *testing.T) {
	// cursor is an ACP alias. Its underlying command is on PATH, but the acpx
	// shim it runs through is not, so auto must not select it.
	cfg := &Config{Agent: types.AgentAuto}
	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		if bin == "cursor-agent" {
			return "/usr/bin/cursor-agent", nil
		}
		return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
	})
	if err == nil {
		t.Fatalf("expected error when acpx is missing, got agent %q", cfg.Agent)
	}
	if !strings.Contains(err.Error(), "no runnable agent found") {
		t.Errorf("expected 'no runnable agent found', got: %v", err)
	}
	if !strings.Contains(err.Error(), "acpx") {
		t.Errorf("expected error to list the missing acpx binary, got: %v", err)
	}
}

func TestResolveAgent_AutoPicksACPAliasWhenBinariesPresent(t *testing.T) {
	cfg := &Config{Agent: types.AgentAuto}
	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		switch bin {
		case "cursor-agent":
			return "/usr/bin/cursor-agent", nil
		case "acpx":
			return "/usr/bin/acpx", nil
		default:
			return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
		}
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Agent != types.AgentCursor {
		t.Errorf("agent = %q, want %q", cfg.Agent, types.AgentCursor)
	}
}

// TestResolveAgent_AutoProbesDevinAfterNativeAgentsAndCursor proves auto
// selects devin only when both devin and acpx resolve, and only once every
// native agent and the cursor alias ahead of it is unavailable.
func TestResolveAgent_AutoProbesDevinAfterNativeAgentsAndCursor(t *testing.T) {
	tests := []struct {
		name      string
		available []string
		want      types.AgentName
		wantErr   bool
	}{
		{name: "devin and acpx", available: []string{"devin", "acpx"}, want: types.AgentDevin},
		{name: "native agent wins", available: []string{"codex", "devin", "acpx"}, want: types.AgentCodex},
		{name: "cursor wins", available: []string{"cursor-agent", "devin", "acpx"}, want: types.AgentCursor},
		{name: "devin without acpx", available: []string{"devin"}, wantErr: true},
		{name: "acpx without devin", available: []string{"acpx"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &Config{Agent: types.AgentAuto}
			var probes []string
			err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
				probes = append(probes, bin)
				for _, available := range tt.available {
					if bin == available {
						return "/usr/bin/" + bin, nil
					}
				}
				return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
			})
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected no runnable agent, got %q", cfg.Agent)
				}
				if !strings.Contains(err.Error(), "devin") {
					t.Errorf("error should list the probed devin binary, got: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg.Agent != tt.want {
				t.Errorf("agent = %q, want %q (probes %v)", cfg.Agent, tt.want, probes)
			}
			if tt.want == types.AgentDevin {
				cursorAt, devinAt := -1, -1
				for i, bin := range probes {
					switch bin {
					case "cursor-agent":
						cursorAt = i
					case "devin":
						devinAt = i
					}
				}
				if cursorAt < 0 || devinAt < cursorAt {
					t.Errorf("probes = %v, want devin probed after cursor-agent", probes)
				}
			}
		})
	}
}

func TestResolveAgent_ListSkipsDevinWithoutItsCommandBinary(t *testing.T) {
	for _, name := range []types.AgentName{types.AgentDevin, "acp:devin"} {
		t.Run(string(name), func(t *testing.T) {
			cfg := &Config{Agents: []types.AgentName{name, types.AgentClaude}}
			err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
				switch bin {
				case "acpx", "claude":
					return "/usr/bin/" + bin, nil
				default:
					return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
				}
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg.Agent != types.AgentClaude || len(cfg.Agents) != 1 {
				t.Fatalf("agent = %q agents = %v, want only claude", cfg.Agent, cfg.Agents)
			}
		})
	}
}

func TestResolveAgent_DevinRegistryOverrideBinaryProbed(t *testing.T) {
	cfg := &Config{
		Agents:               []types.AgentName{types.AgentDevin},
		ACPRegistryOverrides: map[string]string{"devin": "/opt/devin/bin/devin acp --model claude-opus-5-5-high"},
	}
	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		switch bin {
		case "acpx", "/opt/devin/bin/devin":
			return bin, nil
		case "devin":
			t.Fatalf("must probe the override binary, not the default devin")
			return "", nil
		default:
			return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
		}
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Agent != types.AgentDevin {
		t.Errorf("agent = %q, want %q", cfg.Agent, types.AgentDevin)
	}
}

func TestResolveAgent_ListSkipsACPAliasMissingCommandBinary(t *testing.T) {
	cfg := &Config{Agents: []types.AgentName{types.AgentCursor, types.AgentClaude}}
	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		switch bin {
		case "acpx", "claude":
			return "/usr/bin/" + bin, nil
		default:
			return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
		}
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Agent != types.AgentClaude {
		t.Errorf("agent = %q, want %q", cfg.Agent, types.AgentClaude)
	}
	if len(cfg.Agents) != 1 || cfg.Agents[0] != types.AgentClaude {
		t.Fatalf("agents = %v, want [claude]", cfg.Agents)
	}
}

func TestResolveAgent_ListPicksACPAliasWhenBinariesPresent(t *testing.T) {
	cfg := &Config{Agents: []types.AgentName{types.AgentCursor}}
	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		switch bin {
		case "acpx", "cursor-agent":
			return "/usr/bin/" + bin, nil
		default:
			return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
		}
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Agent != types.AgentCursor {
		t.Errorf("agent = %q, want %q", cfg.Agent, types.AgentCursor)
	}
}

func TestResolveAgent_ListSkipsACPTargetMissingCommandBinary(t *testing.T) {
	// acp:cursor runs the same raw command as the cursor alias, so list
	// resolution must skip it when cursor-agent is missing even though acpx
	// is present.
	cfg := &Config{Agents: []types.AgentName{"acp:cursor", types.AgentClaude}}
	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		switch bin {
		case "acpx", "claude":
			return "/usr/bin/" + bin, nil
		default:
			return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
		}
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Agent != types.AgentClaude {
		t.Errorf("agent = %q, want %q", cfg.Agent, types.AgentClaude)
	}
	if len(cfg.Agents) != 1 || cfg.Agents[0] != types.AgentClaude {
		t.Fatalf("agents = %v, want [claude]", cfg.Agents)
	}
}

func TestResolveAgent_ListKeepsACPTargetWhenBinariesPresent(t *testing.T) {
	cfg := &Config{Agents: []types.AgentName{"acp:cursor", types.AgentClaude}}
	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		switch bin {
		case "acpx", "cursor-agent", "claude":
			return "/usr/bin/" + bin, nil
		default:
			return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
		}
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Agent != "acp:cursor" {
		t.Errorf("agent = %q, want acp:cursor", cfg.Agent)
	}
}

func TestResolveAgent_ACPTargetRegistryOverrideBinaryProbed(t *testing.T) {
	// A registry override makes acp:gemini run `acpx --agent "gemini-cli acp"`,
	// so the override's binary must be probed alongside acpx.
	cfg := &Config{
		Agents:               []types.AgentName{"acp:gemini", types.AgentClaude},
		ACPRegistryOverrides: map[string]string{"gemini": "gemini-cli acp"},
	}
	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		switch bin {
		case "acpx", "claude":
			return "/usr/bin/" + bin, nil
		default:
			return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
		}
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Agent != types.AgentClaude {
		t.Errorf("agent = %q, want %q", cfg.Agent, types.AgentClaude)
	}
}

func TestResolveAgent_ACPAliasRegistryOverrideBinaryProbed(t *testing.T) {
	cfg := &Config{
		Agents:               []types.AgentName{types.AgentCursor},
		ACPRegistryOverrides: map[string]string{"cursor": "/opt/cursor/cursor-agent acp --profile work"},
	}
	err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
		switch bin {
		case "acpx", "/opt/cursor/cursor-agent":
			return bin, nil
		case "cursor-agent":
			t.Fatalf("must probe the override binary, not the default cursor-agent")
			return "", nil
		default:
			return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
		}
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Agent != types.AgentCursor {
		t.Errorf("agent = %q, want %q", cfg.Agent, types.AgentCursor)
	}
}

func TestResolveAgent_ACPAliasCommandAvailability(t *testing.T) {
	tests := []struct {
		name       string
		override   string
		wantErr    bool
		wantProbes string
	}{
		{name: "default requires command binary", wantErr: true, wantProbes: "cursor-agent"},
		{name: "relative override skips command probe", override: "./bin/local-agent acp", wantProbes: "acpx"},
		{name: "quoted override skips command probe", override: `"/opt/Cursor Agent/cursor-agent" acp`, wantProbes: "acpx"},
		{name: "escaped absolute override skips command probe", override: `/opt/Cursor\ Agent/cursor-agent acp`, wantProbes: "acpx"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &Config{Agent: types.AgentCursor}
			if tt.override != "" {
				cfg.ACPRegistryOverrides = map[string]string{"cursor": tt.override}
			}
			var probes []string
			err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
				probes = append(probes, bin)
				if bin == "acpx" {
					return "/usr/bin/acpx", nil
				}
				return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
			})
			if tt.wantErr && err == nil {
				t.Fatal("expected unavailable agent to fail resolution")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := strings.Join(probes, ", "); got != tt.wantProbes {
				t.Errorf("probes = %q, want %q", got, tt.wantProbes)
			}
		})
	}
}

func TestACPCommandBinaryForProbeForOS(t *testing.T) {
	tests := []struct {
		name    string
		goos    string
		command string
		wantBin string
		wantOK  bool
	}{
		{name: "windows drive path", goos: "windows", command: `C:\tools\cursor-agent.exe acp`, wantBin: `C:\tools\cursor-agent.exe`, wantOK: true},
		{name: "windows UNC path", goos: "windows", command: `\\host\share\cursor-agent.exe acp`, wantBin: `\\host\share\cursor-agent.exe`, wantOK: true},
		{name: "unix absolute path", goos: "linux", command: "/opt/cursor-agent acp", wantBin: "/opt/cursor-agent", wantOK: true},
		{name: "unix escaped space", goos: "linux", command: `/opt/Cursor\ Agent/cursor-agent acp`},
		{name: "windows double-quoted path", goos: "windows", command: `"C:\Program Files\cursor-agent.exe" acp`},
		{name: "windows single-quoted path", goos: "windows", command: `'C:\Program Files\cursor-agent.exe' acp`},
		{name: "unix double-quoted path", goos: "linux", command: `"/opt/Cursor Agent/cursor-agent" acp`},
		{name: "unix single-quoted path", goos: "linux", command: `'/opt/Cursor Agent/cursor-agent' acp`},
		{name: "relative path", goos: "linux", command: "./bin/x acp"},
		{name: "bare command", goos: "linux", command: "cursor-agent acp", wantBin: "cursor-agent", wantOK: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotBin, gotOK := acpCommandBinaryForProbeForOS(tt.command, tt.goos)
			if gotBin != tt.wantBin || gotOK != tt.wantOK {
				t.Errorf("acpCommandBinaryForProbeForOS(%q, %q) = (%q, %t), want (%q, %t)", tt.command, tt.goos, gotBin, gotOK, tt.wantBin, tt.wantOK)
			}
		})
	}
}

func TestResolveAgent_AutoPassesContextToRovoDevProbe(t *testing.T) {
	cfg := &Config{Agent: types.AgentAuto}
	originalProbe := probeRovoDevSupport
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	probeRovoDevSupport = func(ctx context.Context, bin string) (bool, error) {
		if bin != "/usr/bin/acli" {
			t.Fatalf("unexpected rovodev probe for %q", bin)
		}
		if !errors.Is(ctx.Err(), context.Canceled) {
			t.Fatalf("probe context error = %v, want %v", ctx.Err(), context.Canceled)
		}
		return false, ctx.Err()
	}
	t.Cleanup(func() {
		probeRovoDevSupport = originalProbe
	})

	err := cfg.ResolveAgent(ctx, func(bin string) (string, error) {
		switch bin {
		case "claude", "codex", "grok", "opencode", "pi":
			return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
		case "acli":
			return "/usr/bin/acli", nil
		default:
			t.Fatalf("unexpected probe for %q", bin)
			return "", nil
		}
	})

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected canceled error, got %v", err)
	}
	if cfg.Agent != types.AgentAuto {
		t.Errorf("agent = %q, want %q", cfg.Agent, types.AgentAuto)
	}
}

func TestResolveAgent_RovoCLISkipsRovoDevSubcommandProbe(t *testing.T) {
	originalProbe := probeRovoDevSupport
	probeRovoDevSupport = func(_ context.Context, bin string) (bool, error) {
		t.Fatalf("rovo has no rovodev subcommand to probe, got probe for %q", bin)
		return false, nil
	}
	t.Cleanup(func() {
		probeRovoDevSupport = originalProbe
	})

	for _, agent := range []types.AgentName{types.AgentRovoDev, types.AgentAuto} {
		cfg := &Config{Agent: agent, AgentPathOverride: map[string]string{"rovodev": "rovo"}}
		err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
			if bin == "rovo" {
				return "/Users/me/.local/bin/rovo", nil
			}
			return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
		})
		if err != nil {
			t.Fatalf("ResolveAgent(%s) error = %v", agent, err)
		}
		if cfg.Agent != types.AgentRovoDev {
			t.Errorf("ResolveAgent(%s) agent = %q, want %q", agent, cfg.Agent, types.AgentRovoDev)
		}
	}
}

func TestResolveAgent_RovoDevFallsBackToRovoCLIWithoutOverride(t *testing.T) {
	const (
		acliPath = "/opt/homebrew/bin/acli"
		rovoPath = "/Users/me/.local/bin/rovo"
	)
	tests := []struct {
		name     string
		override string
		onPath   map[string]string
		// acliRovoDev is what probing acli's rovodev subcommand reports.
		acliRovoDev bool
		// wantBin is the binary Rovo Dev runs through; empty means it is not runnable.
		wantBin string
	}{
		{name: "only rovo", onPath: map[string]string{"rovo": rovoPath}, wantBin: "rovo"},
		{name: "only rovo.exe on Windows", onPath: map[string]string{"rovo": `C:\Users\me\AppData\Local\Programs\rovo\rovo.exe`}, wantBin: "rovo"},
		{name: "only rovo.cmd on Windows", onPath: map[string]string{"rovo": `C:\Users\me\AppData\Roaming\npm\rovo.cmd`}, wantBin: "rovo"},
		{name: "only acli", onPath: map[string]string{"acli": acliPath}, acliRovoDev: true, wantBin: "acli"},
		{name: "both", onPath: map[string]string{"acli": acliPath, "rovo": rovoPath}, acliRovoDev: true, wantBin: "acli"},
		{name: "both, acli without rovodev", onPath: map[string]string{"acli": acliPath, "rovo": rovoPath}, wantBin: "rovo"},
		{name: "only acli, without rovodev", onPath: map[string]string{"acli": acliPath}},
		{name: "neither", onPath: map[string]string{}},
		{name: "override is never replaced by rovo", override: "/custom/acli", onPath: map[string]string{"/custom/acli": "/custom/acli", "rovo": rovoPath}},
	}
	for _, tt := range tests {
		for _, agent := range []types.AgentName{types.AgentRovoDev, types.AgentAuto} {
			t.Run(tt.name+"/"+string(agent), func(t *testing.T) {
				originalProbe := probeRovoDevSupport
				probeRovoDevSupport = func(_ context.Context, bin string) (bool, error) {
					if bin != tt.onPath["acli"] && bin != tt.onPath[tt.override] {
						t.Fatalf("probed %q for a rovodev subcommand; only acli has one", bin)
					}
					return tt.acliRovoDev, nil
				}
				t.Cleanup(func() {
					probeRovoDevSupport = originalProbe
				})

				cfg := &Config{Agent: agent}
				if tt.override != "" {
					cfg.AgentPathOverride = map[string]string{"rovodev": tt.override}
				}
				err := cfg.ResolveAgent(context.Background(), func(bin string) (string, error) {
					if path, ok := tt.onPath[bin]; ok {
						return path, nil
					}
					return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
				})

				if tt.wantBin == "" {
					if err == nil {
						t.Fatalf("ResolveAgent() resolved %q, want no runnable agent", cfg.Agent)
					}
					if !strings.Contains(err.Error(), "no runnable agent found") {
						t.Fatalf("ResolveAgent() error = %v, want no runnable agent", err)
					}
					if tt.override == "" && !strings.Contains(err.Error(), "acli, rovo") {
						t.Errorf("ResolveAgent() error = %v, want it to name acli and rovo", err)
					}
					return
				}
				if err != nil {
					t.Fatalf("ResolveAgent() error = %v", err)
				}
				if cfg.Agent != types.AgentRovoDev {
					t.Fatalf("agent = %q, want %q", cfg.Agent, types.AgentRovoDev)
				}
				if got := cfg.AgentPath(); got != tt.wantBin {
					t.Errorf("AgentPath() = %q, want %q", got, tt.wantBin)
				}
			})
		}
	}
}

func TestResolveAgent_ReResolvingDropsAStaleRovoCLIFallback(t *testing.T) {
	originalProbe := probeRovoDevSupport
	probeRovoDevSupport = func(context.Context, string) (bool, error) { return true, nil }
	t.Cleanup(func() {
		probeRovoDevSupport = originalProbe
	})

	cfg := &Config{Agent: types.AgentRovoDev}
	onPath := map[string]string{"rovo": "/Users/me/.local/bin/rovo"}
	lookPath := func(bin string) (string, error) {
		if path, ok := onPath[bin]; ok {
			return path, nil
		}
		return "", &exec.Error{Name: bin, Err: exec.ErrNotFound}
	}
	if err := cfg.ResolveAgent(context.Background(), lookPath); err != nil {
		t.Fatalf("ResolveAgent() with only rovo: %v", err)
	}
	if got := cfg.AgentPath(); got != "rovo" {
		t.Fatalf("AgentPath() with only rovo = %q, want rovo", got)
	}

	onPath["acli"] = "/opt/homebrew/bin/acli"
	if err := cfg.ResolveAgent(context.Background(), lookPath); err != nil {
		t.Fatalf("ResolveAgent() with acli back: %v", err)
	}
	if got := cfg.AgentPath(); got != "acli" {
		t.Errorf("AgentPath() with acli back = %q, want acli", got)
	}
}
