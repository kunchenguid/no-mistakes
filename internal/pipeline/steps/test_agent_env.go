package steps

import (
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
)

// withTestAgentEnv gives one Test turn its environment: the foreground command
// limit, then the operator's test.agent_env values. A turn that carries those
// values is private, so a server-backed agent can neither miss them nor hand
// them to a later step such as CI repair, which needs its own login.
func withTestAgentEnv(sctx *pipeline.StepContext, opts agent.RunOpts) agent.RunOpts {
	opts.Env = append(opts.Env, testForegroundCommandEnv(sctx)...)
	names := testAgentEnvNames(sctx)
	for _, name := range names {
		opts.Env = append(opts.Env, name+"="+sctx.Config.Test.AgentEnv[name])
	}
	opts.PrivateEnv = len(names) > 0
	return opts
}

func testAgentEnvNames(sctx *pipeline.StepContext) []string {
	if sctx == nil || sctx.Config == nil {
		return nil
	}
	return sctx.Config.Test.AgentEnv.Names()
}

func logTestAgentEnv(sctx *pipeline.StepContext) {
	if names := testAgentEnvNames(sctx); len(names) > 0 {
		sctx.Log("Test agent environment set by test.agent_env in the global config: " + strings.Join(names, ", "))
	}
}

// testAgentEnvPromptSection tells the agent the values are deliberate. Without
// it, the prompt's own order to fix setup problems invites an unset of the
// placeholder, which reopens the login it stands in front of. It names the
// variables only, because the transcript is persisted.
func testAgentEnvPromptSection(sctx *pipeline.StepContext) string {
	names := testAgentEnvNames(sctx)
	if len(names) == 0 {
		return ""
	}
	return `

Environment values set by the operator:
- The operator of this machine set these variables of your process on purpose, for this step only: ` + strings.Join(names, ", ") + `.
- Do not unset, empty, or replace them, not even for one command, and do not look for another way to the account or service they keep out of reach. Some tools fall back to a saved login when such a variable is empty or missing.
- A failed sign-in that follows from these values is expected. It is not a setup problem to fix and not a defect in the change. Report a scenario that cannot run without that access as "untested" and name the variable in its reason.`
}
