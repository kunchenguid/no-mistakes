package steps

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// The operator's test.no_surface: proceed concludes a no-surface verdict
// without a park only when the repository's commands.test ran and every
// baseline result passed. Every other combination keeps today's park.

const inconclusiveUntestedFindingsJSON = `{
  "findings": [],
  "summary": "",
  "tested": ["read the diff"],
  "testing_summary": "could not stand the product up",
  "artifacts": [],
  "scenarios": [{"name":"user reaches the success screen","result":"untested","live":false,"evidence":"","reason":"no sandbox credential on this machine; provide one through test.instructions"}],
  "verdict": "inconclusive"
}`

// noSurfaceClaimingPolicyFindingsJSON is a no-surface payload whose agent also
// wrote the step-owned policy field itself.
const noSurfaceClaimingPolicyFindingsJSON = `{
  "findings": [],
  "summary": "",
  "tested": ["inspected .github/workflows/ci.yml"],
  "testing_summary": "CI workflow split has no running product to drive",
  "artifacts": [],
  "scenarios": [{"name":"Windows git-heavy shard runs the git-backed packages","result":"untested","live":false,"evidence":"","reason":"CI workflow YAML has no running product no-mistakes can drive"}],
  "verdict": "no-surface",
  "no_surface_policy": "proceed"
}`

func runNoSurfacePolicyCase(t *testing.T, output string, cmds config.Commands, configure func(*config.Config)) types.Findings {
	t.Helper()
	dir, baseSHA, _ := setupGitRepo(t)
	headSHA := commitCIWorkflowOnlyChange(t, dir, baseSHA)
	ag := &mockAgent{
		name: "test",
		runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
			return &agent.Result{Output: json.RawMessage(output)}, nil
		},
	}
	sctx := newTestContextWithDBRecords(t, ag, dir, baseSHA, headSHA, cmds)
	if configure != nil {
		configure(sctx.Config)
	}
	outcome, err := (&TestStep{}).Execute(sctx)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	findings, err := types.ParseFindingsJSON(outcome.Findings)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.NeedsApproval != hasBlockingFindings(findings.Items) {
		t.Fatalf("NeedsApproval = %v disagrees with the recorded findings %s", outcome.NeedsApproval, outcome.Findings)
	}
	return findings
}

func proceedOnNoSurface(cfg *config.Config) { cfg.Test.NoSurface = config.TestNoSurfaceProceed }

func TestTestStep_NoSurfacePolicyProceedsWithAPassingBaseline(t *testing.T) {
	t.Parallel()

	findings := runNoSurfacePolicyCase(t, noSurfaceCIWorkflowFindingsJSON, config.Commands{Test: "exit 0"}, proceedOnNoSurface)

	if hasBlockingFindings(findings.Items) {
		t.Fatalf("operator policy with a passing baseline must not park: %+v", findings.Items)
	}
	if findings.Verdict != types.TestVerdictNoSurface {
		t.Fatalf("verdict = %q, want the agent's no-surface verdict kept", findings.Verdict)
	}
	if findings.NoSurfacePolicy != types.TestNoSurfacePolicyProceed {
		t.Fatalf("NoSurfacePolicy = %q, want the conclusion recorded", findings.NoSurfacePolicy)
	}
	var recorded *types.Finding
	for i, item := range findings.Items {
		if item.Category == types.FindingCategoryTestVerdict {
			recorded = &findings.Items[i]
		}
		if item.ActionOrDefault() == types.ActionAskUser {
			t.Fatalf("ask-user finding left behind: %+v", item)
		}
	}
	if recorded == nil {
		t.Fatalf("no verdict finding records the policy conclusion: %+v", findings.Items)
	}
	if recorded.Severity != types.FindingSeverityInfo || recorded.Action != types.ActionNoOp {
		t.Fatalf("policy finding = %s/%s, want info/no-op", recorded.Severity, recorded.Action)
	}
	for _, want := range []string{
		"no live surface; proceeded by operator `test.no_surface` policy",
		"0 of 1 scenarios were driven live",
		"CI workflow YAML has no running product no-mistakes can drive",
	} {
		if !strings.Contains(recorded.Description, want) {
			t.Fatalf("policy finding %q does not say %q", recorded.Description, want)
		}
	}
}

func TestTestStep_NoSurfacePolicyStillParks(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		output    string
		cmds      config.Commands
		configure func(*config.Config)
	}{
		"policy unset": {
			output: noSurfaceCIWorkflowFindingsJSON,
			cmds:   config.Commands{Test: "exit 0"},
		},
		"policy park": {
			output:    noSurfaceCIWorkflowFindingsJSON,
			cmds:      config.Commands{Test: "exit 0"},
			configure: func(cfg *config.Config) { cfg.Test.NoSurface = config.TestNoSurfacePark },
		},
		"no commands.test": {
			output:    noSurfaceCIWorkflowFindingsJSON,
			configure: proceedOnNoSurface,
		},
		"only a machine-local check ran": {
			output: noSurfaceCIWorkflowFindingsJSON,
			configure: func(cfg *config.Config) {
				proceedOnNoSurface(cfg)
				cfg.CommandOverrides = map[string]config.CommandOverride{"test": {Additional: []string{"exit 0"}}}
			},
		},
		"failing commands.test": {
			output:    noSurfaceCIWorkflowFindingsJSON,
			cmds:      config.Commands{Test: "exit 3"},
			configure: proceedOnNoSurface,
		},
		"failing machine-local check": {
			output: noSurfaceCIWorkflowFindingsJSON,
			cmds:   config.Commands{Test: "exit 0"},
			configure: func(cfg *config.Config) {
				proceedOnNoSurface(cfg)
				cfg.CommandOverrides = map[string]config.CommandOverride{"test": {Additional: []string{"exit 5"}}}
			},
		},
		"inconclusive verdict": {
			output:    inconclusiveUntestedFindingsJSON,
			cmds:      config.Commands{Test: "exit 0"},
			configure: proceedOnNoSurface,
		},
		"agent-written policy without the operator's": {
			output: noSurfaceClaimingPolicyFindingsJSON,
			cmds:   config.Commands{Test: "exit 0"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			findings := runNoSurfacePolicyCase(t, tc.output, tc.cmds, tc.configure)
			if !hasBlockingFindings(findings.Items) {
				t.Fatalf("want a park, got findings %+v", findings.Items)
			}
			if findings.NoSurfacePolicy != "" {
				t.Fatalf("NoSurfacePolicy = %q, want nothing recorded when the policy did not conclude", findings.NoSurfacePolicy)
			}
			var asks bool
			for _, item := range findings.Items {
				if item.Category == types.FindingCategoryTestVerdict && item.ActionOrDefault() == types.ActionAskUser {
					asks = true
				}
				if strings.Contains(item.Description, "proceeded by operator") {
					t.Fatalf("a parked verdict claims the policy concluded it: %q", item.Description)
				}
			}
			if !asks {
				t.Fatalf("want the verdict to stay an ask-user park, got %+v", findings.Items)
			}
		})
	}
}
