package config

import (
	"fmt"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// DefaultAgentEnvScrubVariables is what agent_env_scrub removes when it is
// enabled without its own variables list: ambient ssh agent socket and pid access.
var DefaultAgentEnvScrubVariables = []string{"SSH_AUTH_SOCK", "SSH_AGENT_PID"}

// agentEnvScrubReserved lists the variables no-mistakes sets or relies on in
// agent subprocesses. NM_HOME selects the state root an in-agent no-mistakes
// call reaches; removing it would silently send axi status and logs queries
// to the default instance instead of the daemon that started the agent.
var agentEnvScrubReserved = []string{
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
}

var agentEnvScrubName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// resolveAgentEnvScrub turns the raw block into the list of names removed from
// agent subprocess environments, nil when the setting is off. Every doubtful
// shape fails closed with an error instead of running agents with an
// environment the operator did not ask for.
func resolveAgentEnvScrub(node yaml.Node) ([]string, error) {
	if node.Kind == 0 {
		return nil, nil
	}
	if node.Kind != yaml.MappingNode || node.Tag != "!!map" {
		return nil, fmt.Errorf("agent_env_scrub must be a mapping")
	}
	var raw struct {
		Enabled   bool
		Variables []string
	}
	seenFields := map[string]bool{}
	for i := 0; i < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if key.Tag != "!!str" || seenFields[key.Value] {
			return nil, fmt.Errorf("agent_env_scrub has an invalid or duplicate field")
		}
		seenFields[key.Value] = true
		switch key.Value {
		case "enabled":
			if value.Kind != yaml.ScalarNode || value.Tag != "!!bool" {
				return nil, fmt.Errorf("agent_env_scrub.enabled must be a boolean")
			}
			if err := value.Decode(&raw.Enabled); err != nil {
				return nil, fmt.Errorf("agent_env_scrub.enabled must be a boolean")
			}
		case "variables":
			if value.Kind != yaml.SequenceNode || value.Tag != "!!seq" {
				return nil, fmt.Errorf("agent_env_scrub.variables must be a list of strings")
			}
			raw.Variables = make([]string, len(value.Content))
			for j, entry := range value.Content {
				if entry.Kind != yaml.ScalarNode || entry.Tag != "!!str" {
					return nil, fmt.Errorf("agent_env_scrub.variables entry %d must be a string", j+1)
				}
				raw.Variables[j] = entry.Value
			}
		default:
			return nil, fmt.Errorf("agent_env_scrub has an unknown field")
		}
	}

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
	for i, name := range names {
		if !agentEnvScrubName.MatchString(name) {
			return nil, fmt.Errorf("agent_env_scrub.variables entry %d is not an environment variable name (letters, digits, and underscores, not starting with a digit)", i+1)
		}
		key := agentEnvScrubKey(name)
		if runtime.GOOS == "windows" && key == "SYSTEMROOT" {
			return nil, fmt.Errorf("agent_env_scrub.variables cannot remove SystemRoot on Windows")
		}
		if stamp, ok := reservedAgentEnvScrubName(name); ok {
			return nil, fmt.Errorf("agent_env_scrub.variables: %s cannot be removed; reserved for no-mistakes subprocess settings", stamp)
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		resolved = append(resolved, name)
	}
	return slices.Clip(resolved), nil
}

// reservedAgentEnvScrubName reports the reserved spelling name matches, if any.
func reservedAgentEnvScrubName(name string) (string, bool) {
	key := agentEnvScrubKey(name)
	for _, stamp := range agentEnvScrubReserved {
		if key == agentEnvScrubKey(stamp) {
			return stamp, true
		}
	}
	return "", false
}

func agentEnvScrubKey(name string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(name)
	}
	return name
}
