package steps

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/config"
)

// Issue #1820: off unless the operator turns it on, and then every Test agent
// turn runs with the values. The prompts must say so, because they also tell
// the agent to fix setup problems, and unsetting an unexpected placeholder
// token would bring the saved login back. Values stay out of the prompts and
// the step log, which are persisted.
func TestTestStep_AgentEnvReachesEveryTestTurn(t *testing.T) {
	t.Parallel()
	dir, baseSHA, headSHA := setupGitRepo(t)
	gitCmd(t, dir, "checkout", "--detach", headSHA)
	ag := &mockAgent{name: "test"}
	ag.runFn = func(context.Context, agent.RunOpts) (*agent.Result, error) {
		switch len(ag.calls) {
		case 1:
			return &agent.Result{Output: json.RawMessage(`{"summary":"no changes needed"}`)}, nil
		case 2:
			return &agent.Result{Output: json.RawMessage(`{"findings":[],"verdict":"go"}`)}, nil
		}
		return &agent.Result{Output: json.RawMessage(passingScenarioFindingsJSON)}, nil
	}
	sctx := newTestContextWithDBRecords(t, ag, dir, baseSHA, headSHA, config.Commands{})
	sctx.Fixing = true
	sctx.PreviousFindings = `{"findings":[{"id":"test-1","severity":"error","description":"scenario failed"}]}`
	sctx.Config.TestAgentTimeout = 7 * time.Minute
	var log strings.Builder
	sctx.Log = func(line string) { log.WriteString(line + "\n") }

	run := func(values config.AgentEnv) (turns []agent.RunOpts, logged string) {
		t.Helper()
		ag.calls = nil
		log.Reset()
		sctx.Config.Test.AgentEnv = values
		if _, err := (&TestStep{}).Execute(sctx); err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if len(ag.calls) != 3 {
			t.Fatalf("Test ran %d agent turns, want a repair, an evidence and a correction turn", len(ag.calls))
		}
		return ag.calls, log.String()
	}
	const token, configDir = "placeholder-not-a-token", "/var/empty/gh"
	off, offLog := run(nil)
	on, onLog := run(config.AgentEnv{"GH_TOKEN": token, "GH_CONFIG_DIR": configDir})

	limits := []string{"BASH_DEFAULT_TIMEOUT_MS=420000", "BASH_MAX_TIMEOUT_MS=420000"}
	for i, turn := range []string{"repair", "evidence", "correction"} {
		if !slices.Equal(off[i].Env, limits) || off[i].PrivateEnv {
			t.Errorf("%s turn without the setting: env = %v, private = %v, want %v on the shared agent", turn, off[i].Env, off[i].PrivateEnv, limits)
		}
		want := append(slices.Clone(limits), "GH_CONFIG_DIR="+configDir, "GH_TOKEN="+token)
		if !slices.Equal(on[i].Env, want) || !on[i].PrivateEnv {
			t.Errorf("%s turn with the setting: env = %v, private = %v, want %v on a private agent", turn, on[i].Env, on[i].PrivateEnv, want)
		}
		if strings.Contains(on[i].Prompt, token) || strings.Contains(on[i].Prompt, configDir) {
			t.Errorf("%s prompt repeats a configured value", turn)
		}
	}
	for i, turn := range []string{"repair", "evidence"} {
		added, only := addedText(off[i].Prompt, on[i].Prompt)
		if !only {
			t.Errorf("the setting changes the %s prompt beyond one added section", turn)
		}
		if !strings.Contains(added, "GH_CONFIG_DIR, GH_TOKEN") {
			t.Errorf("%s prompt adds %q, want the variables by name", turn, added)
		}
		if !strings.Contains(strings.TrimSpace(added), "\n") {
			t.Errorf("%s prompt adds only %q, so it carries the section without the setting too", turn, added)
		}
	}
	if strings.Contains(offLog, "agent_env") || !strings.Contains(onLog, "GH_CONFIG_DIR, GH_TOKEN") {
		t.Errorf("step log without the setting:\n%s\nwith it:\n%s", offLog, onLog)
	}
	if strings.Contains(onLog, token) || strings.Contains(onLog, configDir) {
		t.Errorf("step log repeats a configured value:\n%s", onLog)
	}
}

// addedText returns the one block after adds to before, and whether that block
// is the only difference.
func addedText(before, after string) (string, bool) {
	start := 0
	for start < len(before) && start < len(after) && before[start] == after[start] {
		start++
	}
	rest := before[start:]
	if len(after) < len(before) || !strings.HasSuffix(after[start:], rest) {
		return "", false
	}
	return after[start : len(after)-len(rest)], true
}
