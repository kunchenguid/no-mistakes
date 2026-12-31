package config

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// AgentEnv is test.agent_env: the environment values the operator of this
// machine gives the Test agent, by variable name. Load errors name the variable
// and never its value, because an error reaches logs and terminals.
type AgentEnv map[string]string

// Names returns the variable names in a stable order.
func (e AgentEnv) Names() []string {
	return slices.Sorted(maps.Keys(e))
}

var agentEnvName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// UnmarshalYAML keeps the literal text of a scalar, so an unquoted 1 or true
// needs no quotes. It refuses a value left blank: YAML reads that as null,
// which would become an empty variable, and an empty GH_TOKEN sends gh back to
// the saved login the operator wanted out of reach. An explicit "" is allowed.
func (e *AgentEnv) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("test.agent_env must map variable names to values")
	}
	var nodes map[string]yaml.Node
	if err := node.Decode(&nodes); err != nil {
		return fmt.Errorf("test.agent_env: %w", err)
	}
	values := make(AgentEnv, len(nodes))
	for _, name := range slices.Sorted(maps.Keys(nodes)) {
		value := nodes[name]
		if value.Kind == yaml.AliasNode {
			value = *value.Alias
		}
		if !agentEnvName.MatchString(name) {
			return fmt.Errorf("test.agent_env: %q is not a variable name", name)
		}
		if reservedAgentEnv(name) {
			return fmt.Errorf("test.agent_env.%s: no-mistakes or the agent adapter sets or removes this variable itself", name)
		}
		if value.Kind != yaml.ScalarNode {
			return fmt.Errorf("test.agent_env.%s must be a single value", name)
		}
		if value.ShortTag() == "!!null" {
			return fmt.Errorf(`test.agent_env.%s has no value; write "" for an empty one`, name)
		}
		if strings.ContainsRune(value.Value, 0) {
			return fmt.Errorf("test.agent_env.%s contains a NUL character, which no environment variable can hold", name)
		}
		if strings.HasPrefix(value.Value, "~/") {
			return fmt.Errorf("test.agent_env.%s starts with ~/, which is not expanded here; write the full path", name)
		}
		values[name] = value.Value
	}
	*e = values
	return nil
}

// reservedAgentEnv reports a variable whose configured value could not reach
// the Test agent, or would break the run if it did: the agent environment and
// the adapters force or strip these after the configured values, and NM_HOME
// and PWD tie the agent to this daemon and its worktree. Compared without case
// because Windows does.
func reservedAgentEnv(name string) bool {
	name = strings.ToUpper(name)
	switch name {
	case "NM_HOME", "NO_MISTAKES_GATE", "COMPACT_ADVISER_DISABLE", "PWD",
		"GIT_EDITOR", "GIT_SEQUENCE_EDITOR", "GIT_TERMINAL_PROMPT", "GIT_OPTIONAL_LOCKS",
		"GIT_CONFIG_COUNT", "GIT_CONFIG_PARAMETERS",
		"BASH_DEFAULT_TIMEOUT_MS", "BASH_MAX_TIMEOUT_MS",
		"OPENCODE_PASSWORD", "OPENCODE_SERVER_PASSWORD",
		"GROK_MEMORY", "GROK_DISABLE_AUTOUPDATER":
		return true
	}
	for _, prefix := range []string{
		"GIT_AUTHOR_", "GIT_COMMITTER_", "GIT_CONFIG_KEY_", "GIT_CONFIG_VALUE_",
		"GROK_CLAUDE_", "GROK_CURSOR_",
	} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}
