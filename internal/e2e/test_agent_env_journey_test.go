//go:build e2e

package e2e

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Intent (issue #1820): test.agent_env, off by default, gives only the Test
// agent the values the operator names, while Push, PR, CI and CI repair keep
// the operator's own login. OpenCode runs too because its one server serves
// every step, so values could stick to it or never reach it.
func TestTestAgentEnvJourney(t *testing.T) {
	login := map[string]string{"GH_TOKEN": "the-operators-own-login"}
	withheld := map[string]string{"GH_TOKEN": "placeholder-not-a-token", "GH_CONFIG_DIR": "/var/empty/gh"}
	const setting = "test:\n  agent_env:\n    GH_TOKEN: placeholder-not-a-token\n    GH_CONFIG_DIR: /var/empty/gh\n"
	for _, tc := range []struct {
		name, agent, config string
		testSees            map[string]string
	}{
		{name: "off by default", agent: "claude", testSees: login},
		{name: "one process per turn", agent: "claude", config: setting, testSees: withheld},
		{name: "one server for the run", agent: "opencode", config: setting, testSees: withheld},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := NewHarness(t, SetupOpts{Agent: tc.agent, GlobalConfigExtra: tc.config})
			setupStatefulGitHub(t, h)
			dir := filepath.Dir(h.AgentLog)
			checksPath := filepath.Join(dir, "gh-checks.json")
			if err := os.WriteFile(checksPath, []byte(`[{"__typename":"StatusContext","context":"build","state":"FAILURE","isRequired":true}]`), 0o644); err != nil {
				t.Fatal(err)
			}
			commandSaw := filepath.Join(dir, "configured-command")
			t.Setenv("FAKEAGENT_GH_CHECKS", checksPath)
			t.Setenv("FAKEAGENT_LOG_ENV", "GH_TOKEN,GH_CONFIG_DIR")
			t.Setenv("CONFIGURED_COMMAND_SAW", commandSaw)
			t.Setenv("GH_TOKEN", login["GH_TOKEN"])
			t.Setenv("GH_CONFIG_DIR", "")
			os.Unsetenv("GH_CONFIG_DIR")

			repoConfig := "auto_fix:\n  ci: 1\ncommands:\n  test: printf %s \"$GH_TOKEN\" > \"$CONFIGURED_COMMAND_SAW\"\n"
			if err := os.WriteFile(filepath.Join(h.WorkDir, ".no-mistakes.yaml"), []byte(repoConfig), 0o644); err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{{"commit", "-am", "configure the repository"}, {"push", "origin", "main"}} {
				if out, err := h.runGit(t.Context(), h.WorkDir, args...); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
			if out, err := h.Run("init"); err != nil {
				t.Fatalf("init: %v\n%s", err, out)
			}
			const branch = "feature/agent-env"
			h.CommitChange(branch, "feature.txt", "feature\n", "add feature")
			out, err := h.RunInDir(h.AddWorktree(branch), "axi", "run", "--intent", "add a feature")
			if err != nil {
				t.Fatalf("axi run: %v\n%s", err, out)
			}

			testTurns, otherTurns, ciRepairs := 0, 0, 0
			for _, call := range h.AgentInvocations() {
				want := login
				if strings.Contains(call.Prompt, testStepMarker) {
					testTurns++
					want = tc.testSees
				} else {
					otherTurns++
				}
				if strings.Contains(call.Prompt, "CI checks have failed on this PR") {
					ciRepairs++
				}
				if !maps.Equal(call.Env, want) {
					t.Errorf("agent saw %v, want %v, in the turn %.60q", call.Env, want, call.Prompt)
				}
			}
			if testTurns == 0 || otherTurns < 3 || ciRepairs == 0 {
				t.Fatalf("%d Test turns, %d other turns, %d CI repairs; the journey must reach Test, the steps around it and CI repair:\n%s", testTurns, otherTurns, ciRepairs, out)
			}

			ghLog, err := os.ReadFile(filepath.Join(dir, "gh-stateful.log"))
			if err != nil {
				t.Fatal(err)
			}
			created := false
			for _, line := range strings.Split(strings.TrimSpace(string(ghLog)), "\n") {
				var call struct {
					Args []string
					Env  map[string]string
				}
				if err := json.Unmarshal([]byte(line), &call); err != nil {
					t.Fatalf("%v\n%s", err, line)
				}
				created = created || len(call.Args) > 1 && call.Args[0] == "pr" && call.Args[1] == "create"
				if !maps.Equal(call.Env, login) {
					t.Errorf("gh %.40q ran with %v, want %v", call.Args, call.Env, login)
				}
			}
			if !created {
				t.Fatalf("the run opened no pull request:\n%s", out)
			}
			if saw, err := os.ReadFile(commandSaw); err != nil || string(saw) != login["GH_TOKEN"] {
				t.Errorf("configured commands.test saw %q (%v), want the operator's own login", saw, err)
			}
		})
	}
}
