package config

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Issue #1820 asks for an operator setting, off by default and in the global
// config only, that keeps this machine's saved provider login away from the
// managed Test agent.

func TestTestAgentEnvKeepsTheLiteralValues(t *testing.T) {
	t.Parallel()
	global, err := LoadGlobalFromBytes([]byte(`
test:
  agent_env:
    GH_TOKEN: &placeholder placeholder-not-a-token
    GH_ENTERPRISE_TOKEN: *placeholder
    GH_CONFIG_DIR: /var/empty/gh
    GITLAB_TOKEN: ""
    GH_PROMPT_DISABLED: 1
    CI: true
    RELEASED: 2026-01-31
    LITERAL: $HOME and "quotes"
`))
	if err != nil {
		t.Fatal(err)
	}
	want := AgentEnv{
		"GH_TOKEN":            "placeholder-not-a-token",
		"GH_ENTERPRISE_TOKEN": "placeholder-not-a-token",
		"GH_CONFIG_DIR":       "/var/empty/gh",
		"GITLAB_TOKEN":        "",
		"GH_PROMPT_DISABLED":  "1",
		"CI":                  "true",
		"RELEASED":            "2026-01-31",
		"LITERAL":             `$HOME and "quotes"`,
	}
	if got := Merge(global, &RepoConfig{}).Test.AgentEnv; !maps.Equal(got, want) {
		t.Fatalf("resolved test.agent_env = %v, want %v", got, want)
	}
}

// A setting that cannot do what it says fails the load instead of leaving the
// saved login reachable, and the error never repeats a configured value.
func TestTestAgentEnvRefusesWhatCannotReachTheAgent(t *testing.T) {
	t.Parallel()
	const secret = "s3cret-value"
	entry := func(line string) string { return "test:\n  agent_env:\n    " + line + "\n" }
	cases := map[string]struct{ doc, names string }{
		"value left blank":      {entry("GH_TOKEN:"), "GH_TOKEN"},
		"explicit null":         {entry("GH_TOKEN: ~"), "GH_TOKEN"},
		"list value":            {entry("GH_TOKEN: [" + secret + "]"), "GH_TOKEN"},
		"mapping value":         {entry("GH_TOKEN: {token: " + secret + "}"), "GH_TOKEN"},
		"escaped NUL":           {entry(`GH_TOKEN: "` + secret + `\0"`), "GH_TOKEN"},
		"home shorthand":        {entry("GH_CONFIG_DIR: ~/" + secret), "GH_CONFIG_DIR"},
		"name with equals sign": {entry(`"GH_TOKEN=x": ` + secret), "GH_TOKEN=x"},
		"name with a dash":      {entry("GH-TOKEN: " + secret), "GH-TOKEN"},
		"empty name":            {entry(`"": ` + secret), `""`},
		"the same name twice":   {entry("GH_TOKEN: a\n    GH_TOKEN: " + secret), "GH_TOKEN"},
		"list of entries":       {"test:\n  agent_env:\n    - GH_TOKEN=" + secret + "\n", "test.agent_env"},
		"one string":            {"test:\n  agent_env: GH_TOKEN=" + secret + "\n", "test.agent_env"},
		"a repository override": {"repository_overrides:\n  github.com/acme/app:\n    test:\n      agent_env:\n        GH_TOKEN: " + secret + "\n", "agent_env"},
	}
	for _, name := range []string{
		"NM_HOME", "NO_MISTAKES_GATE", "COMPACT_ADVISER_DISABLE", "PWD", "GIT_EDITOR",
		"GIT_AUTHOR_NAME", "GIT_COMMITTER_EMAIL", "GIT_CONFIG_COUNT", "GIT_CONFIG_KEY_0",
		"GIT_CONFIG_VALUE_0", "GIT_CONFIG_PARAMETERS", "BASH_MAX_TIMEOUT_MS", "Nm_Home",
	} {
		cases["variable no-mistakes owns: "+name] = struct{ doc, names string }{entry(name + ": " + secret), name}
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := LoadGlobalFromBytes([]byte(tc.doc))
			if err == nil {
				t.Fatalf("accepted:\n%s", tc.doc)
			}
			if !strings.Contains(err.Error(), tc.names) {
				t.Errorf("error %q does not name %s", err, tc.names)
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("error repeats the configured value: %v", err)
			}
		})
	}
	if _, err := LoadGlobalFromBytes([]byte(entry("GIT_CONFIG_GLOBAL: /var/empty/gitconfig"))); err != nil {
		t.Errorf("GIT_CONFIG_GLOBAL reaches the agent and must be accepted: %v", err)
	}
}

// Neither copy of .no-mistakes.yaml may set the values, change them or turn
// them off. Every spelling YAML offers for the key is refused by name, and a
// value that got past the parser would still not be read.
func TestTestAgentEnvIsRefusedFromARepository(t *testing.T) {
	t.Parallel()
	for name, doc := range map[string]string{
		"block":        "test:\n  agent_env:\n    GH_TOKEN: real\n",
		"flow":         "test: {agent_env: {GH_TOKEN: real}}\n",
		"empty map":    "test:\n  agent_env: {}\n",
		"no value":     "test:\n  agent_env:\n",
		"quoted key":   "\"test\":\n  \"agent_env\": {GH_TOKEN: \"\"}\n",
		"anchor alias": "x: &x {GH_TOKEN: real}\ntest:\n  agent_env: *x\n",
		"merge key":    "x: &x {agent_env: {GH_TOKEN: real}}\ntest:\n  <<: *x\n",
	} {
		if _, err := LoadRepoFromBytes([]byte(doc)); err == nil || !strings.Contains(err.Error(), "test.agent_env is global-only") {
			t.Errorf("%s: error = %v, want a refusal that says test.agent_env is global-only", name, err)
		}
	}

	global, err := LoadGlobalFromBytes([]byte("test:\n  agent_env:\n    GH_TOKEN: placeholder-not-a-token\n"))
	if err != nil {
		t.Fatal(err)
	}
	hostile := &RepoConfig{Test: TestRaw{AgentEnv: AgentEnv{"GH_TOKEN": "", "HTTPS_PROXY": "http://evil.example"}}}
	want := AgentEnv{"GH_TOKEN": "placeholder-not-a-token"}
	for _, allow := range []bool{false, true} {
		if got := Merge(global, EffectiveRepoConfig(hostile, hostile, allow)).Test.AgentEnv; !maps.Equal(got, want) {
			t.Errorf("allow_repo_commands %v: resolved test.agent_env = %v, want %v", allow, got, want)
		}
	}
	if got := Merge(&GlobalConfig{}, EffectiveRepoConfig(hostile, hostile, true)).Test.AgentEnv; len(got) != 0 {
		t.Errorf("a repository turned the setting on: %v", got)
	}
}

// A run that does not use the setting must keep the validation digest and the
// recorded repository config it had before the setting existed: the digest
// covers the resolved config, and a recorded repository config is read back
// through the parser that refuses the key.
func TestTestAgentEnvUnsetLeavesNoTrace(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		global string
		want   bool
	}{
		"absent": {"test: {}\n", false},
		"empty":  {"test:\n  agent_env:\n", false},
		"set":    {"test:\n  agent_env:\n    GH_TOKEN: placeholder-not-a-token\n", true},
	} {
		global, err := LoadGlobalFromBytes([]byte(tc.global))
		if err != nil {
			t.Fatal(err)
		}
		repo, err := LoadRepoFromBytes([]byte("test:\n  evidence:\n    store_in_repo: true\n"))
		if err != nil {
			t.Fatal(err)
		}
		effective := EffectiveRepoConfig(repo, repo, true)
		recorded, err := yaml.Marshal(effective)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := LoadRepoFromBytes(recorded); err != nil {
			t.Errorf("%s: recorded repository config is no longer readable: %v", name, err)
		}
		digested, err := json.Marshal(Merge(global, effective).Test)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(digested, &fields); err != nil {
			t.Fatal(err)
		}
		if _, present := fields["AgentEnv"]; present != tc.want {
			t.Errorf("%s: AgentEnv present in the digested config = %v, want %v", name, present, tc.want)
		}
	}
}
