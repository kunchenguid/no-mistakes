package steps

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/scm"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// Rule (issue #1794): a failing check is left out of automatic repair exactly
// when its name is listed and the provider says it is optional. Every other
// failing check stays an auto-fix finding, so an empty list changes nothing.
//
// Every observation of up to three checks over two names, each passing or
// failing and optional or not, under every list over those names.
func TestCIObservationFindings_ReportOnlyOnlyForListedOptionalFailures(t *testing.T) {
	t.Parallel()
	var shapes []scm.Check
	for _, name := range []string{"lint", "preview"} {
		for _, bucket := range []scm.CheckBucket{scm.CheckBucketPass, scm.CheckBucketFail} {
			for _, optional := range []bool{false, true} {
				shapes = append(shapes, scm.Check{Name: name, Bucket: bucket, Optional: optional})
			}
		}
	}
	observations := [][]scm.Check{nil}
	for first, size := 0, 1; size <= 3; size++ {
		last := len(observations)
		for _, prefix := range observations[first:last] {
			for _, shape := range shapes {
				shape.ProviderID = fmt.Sprintf("check-%d", size)
				observations = append(observations, append(slices.Clone(prefix), shape))
			}
		}
		first = last
	}
	for _, list := range [][]string{nil, {"lint"}, {"preview"}, {"lint", "preview"}} {
		for _, checks := range observations {
			findings := ciObservationFindings(ciIssues{reportOnly: list, checks: checks, failing: failingCheckNames(checks)})
			got := map[string]Finding{}
			for _, item := range findings.Items {
				got[item.CheckID] = item
			}
			failures := 0
			for _, check := range checks {
				if check.Bucket != scm.CheckBucketFail {
					continue
				}
				failures++
				action, category := types.ActionAutoFix, types.FindingCategoryCICheck
				if check.Optional && slices.Contains(list, check.Name) {
					action, category = types.ActionAskUser, types.FindingCategoryCIReportOnly
				}
				if item := got[check.ProviderID]; item.Action != action || item.Category != category {
					t.Fatalf("list %v checks %+v: %s = %+v, want %s %s", list, checks, check.ProviderID, item, action, category)
				}
			}
			if len(findings.Items) != failures {
				t.Fatalf("list %v checks %+v: findings = %+v, want one per failure", list, checks, findings.Items)
			}
		}
	}
}

// reportOnlyCIRun runs one CI observation of the given GitHub checks with a
// fix budget, returning the outcome, the step log and the fixer's prompts.
func reportOnlyCIRun(t *testing.T, checksJSON string, list []string, timeout time.Duration) (*pipeline.StepOutcome, string, *mockAgent) {
	t.Helper()
	dir, baseSHA, headSHA := setupGitRepo(t)
	ag := &mockAgent{name: "test", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
		return &agent.Result{}, nil
	}}
	prURL := "https://github.com/test/repo/pull/42"
	sctx := newTestContext(t, ag, dir, baseSHA, headSHA, config.Commands{})
	sctx.Env = fakeCIGH(t, "OPEN", checksJSON)
	sctx.Run.PRURL = &prURL
	sctx.Config.CITimeout = timeout
	sctx.Config.AutoFix = config.AutoFix{CI: 3}
	sctx.Config.CI.ReportOnlyChecks = list
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	sctx.Ctx = ctx
	var logs []string
	sctx.Log = func(line string) { logs = append(logs, line) }
	clock := time.Now()
	step := &CIStep{
		now:             func() time.Time { clock = clock.Add(time.Minute); return clock },
		waitForNextPoll: func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	}
	outcome, err := step.Execute(sctx)
	if err != nil {
		t.Fatalf("Execute: %v\n%s", err, strings.Join(logs, "\n"))
	}
	return outcome, strings.Join(logs, "\n"), ag
}

func TestCIStep_ReportOnlyChecks(t *testing.T) {
	t.Parallel()
	const optional = `[{"name":"preview","bucket":"fail","required":false}]`
	const required = `[{"name":"preview","bucket":"fail","required":true}]`
	const warning = `"preview" is listed in ci.report_only_checks but the provider does not report it as optional`
	for _, tc := range []struct {
		name        string
		checks      string
		list        []string
		autoFixable bool
		warns       bool
	}{
		{name: "listed optional check parks without a fix round", checks: optional, list: []string{"preview"}},
		{name: "unset list keeps the fix round", checks: optional, autoFixable: true},
		{name: "listed required check keeps the fix round and warns", checks: required, list: []string{"preview"}, autoFixable: true, warns: true},
		{name: "unanswered requirement keeps the fix round and warns", checks: `[{"name":"preview","bucket":"fail"}]`, list: []string{"preview"}, autoFixable: true, warns: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			outcome, logs, _ := reportOnlyCIRun(t, tc.checks, tc.list, time.Hour)
			if !outcome.NeedsApproval || outcome.AutoFixable != tc.autoFixable {
				t.Fatalf("outcome = %+v, want parked with AutoFixable=%v", outcome, tc.autoFixable)
			}
			if strings.Contains(logs, warning) != tc.warns {
				t.Fatalf("warning present = %v, want %v:\n%s", !tc.warns, tc.warns, logs)
			}
		})
	}
}

// A monitor that times out still holds the failure it saw, and must not hand
// an unattended resolver a report-only check as ordinary work.
func TestCIStep_ReportOnlyCheckStaysReportOnlyAtTimeout(t *testing.T) {
	t.Parallel()
	outcome, logs, ag := reportOnlyCIRun(t,
		`[{"name":"preview","bucket":"fail","required":false},{"name":"slow","status":"IN_PROGRESS","bucket":"pending","required":true}]`,
		[]string{"preview"}, 30*time.Minute)
	findings, err := types.ParseFindingsJSON(outcome.Findings)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings.Items) != 1 || findings.Items[0].Category != types.FindingCategoryCIReportOnly {
		t.Fatalf("findings = %+v, want the one report-only check\n%s", findings.Items, logs)
	}
	if len(ag.calls) != 0 {
		t.Fatalf("fixer ran %d times", len(ag.calls))
	}
}
