package agent

import (
	"fmt"
	"runtime"
	"slices"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/runenv"
)

// GateRoleEnvVar is exported into every spawned gate agent's environment as an
// coarse diagnostic marker that the process is a no-mistakes gate agent (a
// review/fix/document/test/lint/rebase/pr/ci invocation), NOT a fleet operator.
// It is defense in depth only: it can be removed, forged, or inherited, so
// runtime authorization uses canonical managed Git identity plus authenticated
// daemon peer process ancestry. Its purpose is containment: when the target repository is itself an
// agent-orchestration harness (for example firstmate), the target's project
// agent-instruction file can otherwise convince the gate agent it is the fleet
// captain and drive it to spawn a crew and reset the shared branch it is
// validating (see the ambient-authority incident). A cooperating harness reads
// this marker and its fleet-lifecycle entrypoints fail closed. It is deliberately
// coarse (`=1`): presence is the whole signal.
const GateRoleEnvVar = "NO_MISTAKES_GATE"

// CompactAdviserDisableEnvVar is stamped onto every spawned gate-agent
// subprocess, including managed agent servers that can load host plugins, so
// compact-adviser stays inert during unattended pipeline work. The daemon
// process itself is unchanged; only agent children receive the flag. Truthy
// values recognized by compact-adviser are 1/true/yes/on; the product stamp
// is always "1". Appended last so forge/profile overlays and ambient values
// cannot drop or weaken it.
const CompactAdviserDisableEnvVar = "COMPACT_ADVISER_DISABLE"

// subprocessContext centralizes environment policy shared by every agent
// adapter, including persistent server-backed adapters. scrub is the
// operator's agent_env_scrub list: variable names removed from every
// environment this context builds.
type subprocessContext struct {
	environment runenv.Overlay
	scrub       []string
}

func newSubprocessContext(environment runenv.Overlay, scrub []string) subprocessContext {
	return subprocessContext{environment: environment.Clone(), scrub: slices.Clone(scrub)}
}

func (c subprocessContext) gitSafeEnv(dir string, extra ...[]string) []string {
	return agentSubprocessEnv(dir, c.environment, c.scrub, extra...)
}

func validateEnvScrub(names []string, environment runenv.Overlay) error {
	for _, name := range names {
		if runtime.GOOS == "windows" && envKey(name) == "SYSTEMROOT" {
			return fmt.Errorf("agent_env_scrub cannot remove SystemRoot on Windows")
		}
		for _, stamp := range []string{
			"NM_HOME",
			GateRoleEnvVar,
			CompactAdviserDisableEnvVar,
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
			if envKey(name) == envKey(stamp) {
				return fmt.Errorf("agent_env_scrub cannot remove %s: reserved for no-mistakes subprocess settings", stamp)
			}
		}
		for key := range environment.Set {
			if envKey(name) == envKey(key) {
				return fmt.Errorf("agent_env_scrub cannot remove %s: reserved by the run environment", key)
			}
		}
	}
	return nil
}

// gitSafeEnv returns the environment for a spawned agent subprocess with git
// forced into non-interactive mode. Agents shell out to git directly (for
// example `git rebase --continue` during conflict resolution), which would
// otherwise open $EDITOR and hang in the headless subprocess until the agent
// times out.
//
// It also stamps GateRoleEnvVar so a cooperating orchestration harness in the
// target repo can recognize the gate agent and refuse to let it act as a fleet
// operator, and CompactAdviserDisableEnvVar so compact-adviser stays inert.
// Both are appended last so they win over any ambient or overlay value.
//
// dir must be the value assigned to cmd.Dir so PWD stays coupled to the working
// directory; see git.NonInteractiveEnv for why this matters.
func gitSafeEnv(dir string, extra ...[]string) []string {
	return gitSafeEnvWithOverlay(dir, runenv.Overlay{}, extra...)
}

func gitSafeEnvWithOverlay(dir string, overlay runenv.Overlay, extra ...[]string) []string {
	return agentSubprocessEnv(dir, overlay, nil, extra...)
}

// agentSubprocessEnv builds the environment of one agent subprocess. The scrub
// list is removed after the run overlay, the non-interactive Git settings, and
// every adapter addition, so none of them can restore a removed variable. Only
// the two product stamps follow it, and validateEnvScrub refuses a list that
// names one of them.
func agentSubprocessEnv(dir string, overlay runenv.Overlay, scrub []string, extra ...[]string) []string {
	base := overlay.Apply(nil)
	env := git.NonInteractiveEnvFrom(base, dir)
	for _, entries := range extra {
		env = append(env, entries...)
	}
	env = git.SubprocessEnvironment(env)
	if len(scrub) > 0 {
		removed := make(map[string]struct{}, len(scrub))
		for _, name := range scrub {
			removed[envKey(name)] = struct{}{}
		}
		env = slices.DeleteFunc(env, func(entry string) bool {
			key, _, _ := strings.Cut(entry, "=")
			_, drop := removed[envKey(key)]
			return drop
		})
	}
	return append(env, GateRoleEnvVar+"=1", CompactAdviserDisableEnvVar+"=1")
}

// envKey matches environment variable names the way the platform does:
// case-insensitively on Windows, exactly elsewhere.
func envKey(name string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(name)
	}
	return name
}
