package steps

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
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
	// Each shape carries, typed out, the category it must get under each list;
	// "" means a passing check, which gets no finding.
	const fix, report = types.FindingCategoryCICheck, types.FindingCategoryCIReportOnly
	lists := [][]string{nil, {"lint"}, {"preview"}, {"lint", "preview"}}
	type shape struct {
		check scm.Check
		want  [4]string
	}
	pass, fail := scm.CheckBucketPass, scm.CheckBucketFail
	shapes := []shape{
		{scm.Check{Name: "lint", Bucket: pass}, [4]string{}},
		{scm.Check{Name: "lint", Bucket: pass, Optional: true}, [4]string{}},
		{scm.Check{Name: "lint", Bucket: fail}, [4]string{fix, fix, fix, fix}},
		{scm.Check{Name: "lint", Bucket: fail, Optional: true}, [4]string{fix, report, fix, report}},
		{scm.Check{Name: "preview", Bucket: pass}, [4]string{}},
		{scm.Check{Name: "preview", Bucket: pass, Optional: true}, [4]string{}},
		{scm.Check{Name: "preview", Bucket: fail}, [4]string{fix, fix, fix, fix}},
		{scm.Check{Name: "preview", Bucket: fail, Optional: true}, [4]string{fix, fix, report, report}},
	}
	observations := [][]shape{nil}
	for first, size := 0, 1; size <= 3; size++ {
		last := len(observations)
		for _, prefix := range observations[first:last] {
			for _, next := range shapes {
				next.check.ProviderID = fmt.Sprintf("check-%d", size)
				observations = append(observations, append(slices.Clone(prefix), next))
			}
		}
		first = last
	}
	for l, list := range lists {
		for _, observed := range observations {
			var checks []scm.Check
			want := map[string]string{}
			for _, s := range observed {
				checks = append(checks, s.check)
				if s.want[l] != "" {
					want[s.check.ProviderID] = s.want[l]
				}
			}
			findings := ciObservationFindings(ciIssues{reportOnly: list, checks: checks, failing: failingCheckNames(checks)})
			got := map[string]string{}
			for _, item := range findings.Items {
				got[item.CheckID] = item.Category
				action := types.ActionAutoFix
				if item.Category == report {
					action = types.ActionAskUser
				}
				if item.Action != action {
					t.Fatalf("list %v checks %+v: %+v, want action %s", list, checks, item, action)
				}
			}
			if len(findings.Items) != len(want) || !maps.Equal(got, want) {
				t.Fatalf("list %v checks %+v: categories = %v, want %v", list, checks, got, want)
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

// A monitor that times out still holds the failure it saw: the listed check
// stays report-only and says why, and a listed required one is warned about.
func TestCIStep_ReportOnlyCheckStaysReportOnlyAtTimeout(t *testing.T) {
	t.Parallel()
	outcome, logs, _ := reportOnlyCIRun(t,
		`[{"name":"preview","bucket":"fail","required":false},{"name":"build","bucket":"fail","required":true},{"name":"slow","status":"IN_PROGRESS","bucket":"pending","required":true}]`,
		[]string{"preview", "build"}, 30*time.Minute)
	findings, err := types.ParseFindingsJSON(outcome.Findings)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, item := range findings.Items {
		got[item.Check] = item.Category
		if item.Check == "preview" && !strings.HasSuffix(item.Description, "report-only (ci.report_only_checks), so no automatic fix") {
			t.Errorf("preview description = %q, want it to say why", item.Description)
		}
	}
	want := map[string]string{"preview": types.FindingCategoryCIReportOnly, "build": types.FindingCategoryCICheck}
	if !maps.Equal(got, want) {
		t.Fatalf("categories = %v, want %v\n%s", got, want, logs)
	}
	if !strings.Contains(logs, `"build" is listed in ci.report_only_checks but the provider does not report it as optional`) {
		t.Fatalf("no warning for the listed required check:\n%s", logs)
	}
}

// A setup failure is bucketed as cancelled for the rerun policy; once no rerun
// will replace it, a listed optional one must still stay out of the fixer.
func TestCIObservationFindings_ReportOnlyCoversSetupFailures(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		check scm.Check
		want  string
	}{
		{"listed optional setup failure", scm.Check{Name: "preview", Bucket: scm.CheckBucketCancel, State: "FAILURE", PreRunFailure: true, Optional: true}, types.FindingCategoryCITransientReportOnly},
		{"listed required setup failure", scm.Check{Name: "preview", Bucket: scm.CheckBucketCancel, State: "FAILURE", PreRunFailure: true}, types.FindingCategoryCITransient},
		{"listed optional cancellation", scm.Check{Name: "preview", Bucket: scm.CheckBucketCancel, State: "CANCELLED", Optional: true}, types.FindingCategoryCITransient},
	} {
		findings := ciObservationFindings(ciIssues{
			reportOnly:          []string{"preview"},
			checks:              []scm.Check{tc.check},
			unresolvedCancelled: []string{"preview"},
			reruns:              func(string) int { return 1 },
		})
		if len(findings.Items) != 1 || findings.Items[0].Category != tc.want || findings.Items[0].Action != types.ActionAskUser {
			t.Errorf("%s: findings = %+v, want one ask-user %s", tc.name, findings.Items, tc.want)
		}
	}
}

// Intent (issue #1794): the fixer's log lookup names only the required failure,
// never the report-only one left beside it at the gate.
func TestCIStep_RepairLooksUpOnlySelectedCheckLogs(t *testing.T) {
	t.Parallel()
	dir, baseSHA, headSHA := setupGitRepo(t)
	ag := &mockAgent{name: "test", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
		return &agent.Result{Output: json.RawMessage(`{"summary":"no code change","code_change_needed":false}`)}, nil
	}}
	sctx := newTestContext(t, ag, dir, baseSHA, headSHA, config.Commands{})
	sctx.Config.CI.ReportOnlyChecks = []string{"preview"}
	checks := []scm.Check{
		{Name: "preview", ProviderID: "github-check-run:1", Bucket: scm.CheckBucketFail, Optional: true},
		{Name: "build", ProviderID: "github-check-run:2", Bucket: scm.CheckBucketFail},
	}
	observed := ciObservationFindings(ciIssues{reportOnly: []string{"preview"}, checks: checks, failing: []string{"build", "preview"}})
	selected := types.ForUnattendedFix(observed)
	encoded, err := json.Marshal(selected)
	if err != nil {
		t.Fatal(err)
	}
	sctx.PreviousFindings = string(encoded)
	logs := &targetedLogTestHost{}
	host := &loggingSnapshotHost{completionSnapshotHost: completionSnapshotHost{checks: checks}, logs: logs}
	if _, err := (&CIStep{}).repairFromFindings(sctx, host, &scm.PR{Number: "42"}); err != nil {
		t.Fatalf("repair: %v", err)
	}
	if !slices.Equal(logs.targets, []string{"github-check-run:2"}) {
		t.Fatalf("log targets = %v, want only the required check", logs.targets)
	}
}

// Intent (issue #1794): the provider can stop requiring a check, or replace its
// job, between the observation that selected it and the repair. A repair nobody
// chose follows the new answer. Without a list, or for a check still required,
// nothing is refused.
func TestCIStep_ResolveDispatch(t *testing.T) {
	t.Parallel()
	finding := func(category, checkID string) string {
		return fmt.Sprintf(`{"findings":[{"id":"ci-1","severity":"error","description":"preview","action":"auto-fix","category":%q,"check":"preview","check_id":%q}]}`, category, checkID)
	}
	const fix, setup = types.FindingCategoryCICheck, types.FindingCategoryCITransient
	const first = "github-check-run:1"
	listed := []string{"preview"}
	for _, tc := range []struct {
		name     string
		selected string
		checks   string
		list     []string
		moved    bool
		withheld []string
		pending  string // the category the withheld finding stays open as; "" leaves none
	}{
		{name: "a failed check no longer required", selected: finding(fix, first), checks: `[{"id":1,"name":"preview","bucket":"fail","required":false}]`, list: listed, withheld: []string{"ci-1"}, pending: types.FindingCategoryCIReportOnly},
		{name: "a setup failure no longer required", selected: finding(setup, first), checks: `[{"id":1,"name":"preview","bucket":"cancel","required":false}]`, list: listed},
		{name: "a check still required", selected: finding(fix, first), checks: `[{"id":1,"name":"preview","bucket":"fail","required":true}]`, list: listed},
		{name: "a requirement the provider does not answer", selected: finding(fix, first), checks: `[{"id":1,"name":"preview","bucket":"fail"}]`, list: listed},
		{name: "no list", selected: finding(fix, first), checks: `[{"id":1,"name":"preview","bucket":"fail","required":false}]`},
		{name: "a replaced job", selected: finding(setup, first), checks: `[{"id":2,"name":"preview","bucket":"fail","required":false}]`, list: listed, withheld: []string{"ci-1"}},
		{name: "a check the provider no longer publishes", selected: finding(setup, first), checks: `[{"id":2,"name":"build","bucket":"pass","required":true}]`, list: listed},
		{name: "a moved head", selected: finding(fix, first), checks: `[]`, list: listed, moved: true, withheld: []string{"ci-1"}, pending: fix},
		{name: "an unlisted check at a moved head", selected: finding(fix, first), checks: `[]`, list: []string{"other"}, moved: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, baseSHA, headSHA := setupGitRepo(t)
			sctx := newTestContext(t, &mockAgent{name: "test"}, dir, baseSHA, headSHA, config.Commands{})
			prURL := "https://github.com/test/repo/pull/42"
			sctx.Run.PRURL = &prURL
			sctx.Config.CI.ReportOnlyChecks = tc.list
			sctx.Env = fakeCIGH(t, "OPEN", tc.checks)
			liveHead := headSHA
			if tc.moved {
				liveHead = baseSHA
			}
			sctx.Env = append(sctx.Env, "FAKE_CLI_PR_HEAD_SHA="+liveHead)
			withheld, err := (&CIStep{}).ResolveDispatch(sctx, tc.selected)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(withheld.IDs, tc.withheld) {
				t.Fatalf("withheld = %v, want %v", withheld.IDs, tc.withheld)
			}
			var pending []string
			for _, item := range withheld.Pending {
				pending = append(pending, item.Category)
				if tc.pending == types.FindingCategoryCIReportOnly && (item.Severity != types.FindingSeverityWarning || item.Action != types.ActionAskUser || !strings.HasSuffix(item.Description, "report-only (ci.report_only_checks), so no automatic fix")) {
					t.Errorf("pending = %+v, want an ask-user warning that says why", item)
				}
				if tc.moved && !strings.Contains(item.Description, "PR head moved") {
					t.Errorf("pending = %+v, want it to say the head moved", item)
				}
			}
			var want []string
			if tc.pending != "" {
				want = []string{tc.pending}
			}
			if !slices.Equal(pending, want) {
				t.Fatalf("pending = %v, want %v", pending, want)
			}
		})
	}
}

// Intent (issue #1794): a person who chooses a report-only check gets it
// repaired like any other check, so only while it still fails.
func TestCIStep_RepairsAPersonsReportOnlySelection(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		bucket scm.CheckBucket
		calls  int
		logged []string
	}{
		{name: "still failing", bucket: scm.CheckBucketFail, calls: 1, logged: []string{"github-check-run:1"}},
		{name: "passing by the time of the repair", bucket: scm.CheckBucketPass},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, baseSHA, headSHA := setupGitRepo(t)
			ag := &mockAgent{name: "test", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
				return &agent.Result{Output: json.RawMessage(`{"summary":"no code change","code_change_needed":false}`)}, nil
			}}
			sctx := newTestContext(t, ag, dir, baseSHA, headSHA, config.Commands{})
			sctx.Config.CI.ReportOnlyChecks = []string{"preview"}
			sctx.PreviousFindings = `{"findings":[{"id":"ci-1","severity":"warning","description":"preview","action":"ask-user","category":"ci-report-only","check":"preview","check_id":"github-check-run:1"}]}`
			logs := &targetedLogTestHost{}
			host := &loggingSnapshotHost{completionSnapshotHost: completionSnapshotHost{checks: []scm.Check{{Name: "preview", ProviderID: "github-check-run:1", Bucket: tc.bucket, Optional: true}}}, logs: logs}
			if _, err := (&CIStep{}).repairFromFindings(sctx, host, &scm.PR{Number: "42"}); err != nil {
				t.Fatalf("repair: %v", err)
			}
			if len(ag.calls) != tc.calls || !slices.Equal(logs.targets, tc.logged) {
				t.Fatalf("fixer ran %d times with log targets %v, want %d with %v", len(ag.calls), logs.targets, tc.calls, tc.logged)
			}
		})
	}
}

type loggingSnapshotHost struct {
	completionSnapshotHost
	logs *targetedLogTestHost
}

func (h *loggingSnapshotHost) Capabilities() scm.Capabilities {
	return scm.Capabilities{FailedCheckLogs: true}
}

func (h *loggingSnapshotHost) FetchFailedCheckTargetLogs(ctx context.Context, pr *scm.PR, branch, headSHA string, targets []scm.CheckTarget) ([]scm.FailedCheckLog, error) {
	return h.logs.FetchFailedCheckTargetLogs(ctx, pr, branch, headSHA, targets)
}
