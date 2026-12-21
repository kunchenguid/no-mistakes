package config

import (
	"fmt"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

// DefaultAgentEnvScrubVariables is what agent_env_scrub removes when it is
// enabled without its own variables list: the ssh agent socket and pid, so an
// agent's shell cannot authenticate to a remote host with keys held in the
// operator's ssh agent.
var DefaultAgentEnvScrubVariables = []string{"SSH_AUTH_SOCK", "SSH_AGENT_PID"}

// agentEnvScrubStamps are the variables no-mistakes sets on every agent
// subprocess after the scrub runs (agent.GateRoleEnvVar and
// agent.CompactAdviserDisableEnvVar; config cannot import agent). A list that
// names one could never take effect, so it is refused rather than accepted as
// a removal that does not happen. internal/agent's
// TestConfigRefusesEveryProductStampInAgentEnvScrub keeps the two lists equal.
var agentEnvScrubStamps = []string{"NO_MISTAKES_GATE", "COMPACT_ADVISER_DISABLE"}

var agentEnvScrubName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// agentEnvScrubRaw is the on-disk agent_env_scrub block. A nil Variables means
// the key was absent (or null), which selects the default list.
type agentEnvScrubRaw struct {
	Enabled   bool     `yaml:"enabled"`
	Variables []string `yaml:"variables"`
}

// resolveAgentEnvScrub turns the raw block into the list of names removed from
// agent subprocess environments, nil when the setting is off. Every doubtful
// shape fails closed with an error instead of running agents with an
// environment the operator did not ask for.
func resolveAgentEnvScrub(raw agentEnvScrubRaw) ([]string, error) {
	if !raw.Enabled {
		if raw.Variables != nil {
			return nil, fmt.Errorf("agent_env_scrub.variables is set but agent_env_scrub.enabled is not true; set enabled: true to remove these variables from agent environments")
		}
		return nil, nil
	}
	names := raw.Variables
	if names == nil {
		names = DefaultAgentEnvScrubVariables
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("agent_env_scrub.variables is empty; name at least one variable, or remove the key to use the default list (%s)", strings.Join(DefaultAgentEnvScrubVariables, ", "))
	}
	resolved := make([]string, 0, len(names))
	seen := make(map[string]struct{}, len(names))
	for _, name := range names {
		if !agentEnvScrubName.MatchString(name) {
			return nil, fmt.Errorf("agent_env_scrub.variables: %q is not an environment variable name (letters, digits, and underscores, not starting with a digit)", name)
		}
		key := agentEnvScrubKey(name)
		for _, stamp := range agentEnvScrubStamps {
			if key == agentEnvScrubKey(stamp) {
				return nil, fmt.Errorf("agent_env_scrub.variables: %s cannot be removed; no-mistakes sets it on every agent subprocess", stamp)
			}
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		resolved = append(resolved, name)
	}
	return slices.Clip(resolved), nil
}

func agentEnvScrubKey(name string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(name)
	}
	return name
}
