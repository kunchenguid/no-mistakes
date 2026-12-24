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
	"github.com/kunchenguid/no-mistakes/internal/db"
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

// Intent (issue #1794): the provider can stop requiring a check between the
// observation that selected it and the repair. A selection nobody made follows
// the new answer, whether the check failed in its own step or during setup; a
// person's own selection stands.
func TestCIStep_RepairFollowsFreshRequirement(t *testing.T) {
	t.Parallel()
	const failed = `{"findings":[{"id":"ci-1","severity":"error","description":"preview","action":"auto-fix","category":"ci-check","check":"preview"}]}`
	const setup = `{"findings":[{"id":"ci-1","severity":"warning","description":"preview","action":"ask-user","category":"ci-transient","check":"preview"}]}`
	const chosen = `{"findings":[{"id":"ci-1","severity":"error","description":"preview","action":"auto-fix","category":"ci-check","check":"preview","person_chose":true}]}`
	for _, tc := range []struct {
		name     string
		selected string
		fixes    int
	}{
		{name: "an unattended round drops a failed check", selected: failed},
		{name: "an unattended round drops a setup failure", selected: setup},
		{name: "a person's selection is repaired", selected: chosen, fixes: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, baseSHA, headSHA := setupGitRepo(t)
			ag := &mockAgent{name: "test", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
				return &agent.Result{Output: json.RawMessage(`{"summary":"no code change","code_change_needed":false}`)}, nil
			}}
			sctx := newTestContext(t, ag, dir, baseSHA, headSHA, config.Commands{})
			sctx.Config.CI.ReportOnlyChecks = []string{"preview"}
			sctx.PreviousFindings = tc.selected
			host := &completionSnapshotHost{checks: []scm.Check{{Name: "preview", Bucket: scm.CheckBucketFail, Optional: true}}}
			if _, err := (&CIStep{}).repairFromFindings(sctx, host, &scm.PR{Number: "42"}); err != nil {
				t.Fatalf("repair: %v", err)
			}
			if len(ag.calls) != tc.fixes {
				t.Fatalf("fixer ran %d times, want %d", len(ag.calls), tc.fixes)
			}
		})
	}
}

// Intent (issue #1794): a check dropped from a repair is still reported, and
// neither the fixer's history nor the eval corpus is told it was repaired.
func TestCIStep_DroppedCheckStaysPendingAndUnrepaired(t *testing.T) {
	t.Parallel()
	dir, baseSHA, headSHA := setupGitRepo(t)
	ag := &mockAgent{name: "test", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
		return &agent.Result{Output: json.RawMessage(`{"summary":"no code change","code_change_needed":false}`)}, nil
	}}
	sctx := newTestContextWithDBRecords(t, ag, dir, baseSHA, headSHA, config.Commands{})
	sctx.Config.CI.ReportOnlyChecks = []string{"preview"}
	stepResult, err := sctx.DB.InsertStepResult(sctx.Run.ID, types.StepCI)
	if err != nil {
		t.Fatal(err)
	}
	sctx.StepResultID = stepResult.ID
	const selected = `{"findings":[{"id":"ci-1","severity":"error","description":"preview","action":"auto-fix","category":"ci-check","check":"preview","check_id":"github-check-run:1"},{"id":"ci-2","severity":"error","description":"build","action":"auto-fix","category":"ci-check","check":"build","check_id":"github-check-run:2"}]}`
	observed := selected
	round, err := sctx.DB.InsertStepRound(stepResult.ID, 1, "initial", &observed, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	ids := `["ci-1","ci-2"]`
	if err := sctx.DB.SetStepRoundSelection(round.ID, &ids, db.RoundSelectionSourceAutoFix); err != nil {
		t.Fatal(err)
	}
	sctx.PreviousFindings = selected
	logs := &targetedLogTestHost{}
	host := &loggingSnapshotHost{completionSnapshotHost: completionSnapshotHost{checks: []scm.Check{
		{Name: "preview", ProviderID: "github-check-run:1", Bucket: scm.CheckBucketFail, Optional: true},
		{Name: "build", ProviderID: "github-check-run:2", Bucket: scm.CheckBucketFail},
	}}, logs: logs}
	outcome, err := (&CIStep{}).repairFromFindings(sctx, host, &scm.PR{Number: "42"})
	if err != nil || outcome == nil {
		t.Fatalf("outcome = %+v err = %v, want the unchanged repair to park", outcome, err)
	}
	parked, err := types.ParseFindingsJSON(outcome.Findings)
	if err != nil {
		t.Fatal(err)
	}
	categories := make(map[string]string)
	for _, finding := range parked.Items {
		categories[finding.Check] = finding.Category
		if finding.Check == "preview" && (finding.Severity != types.FindingSeverityWarning || finding.Action != types.ActionAskUser || !strings.HasSuffix(finding.Description, "report-only (ci.report_only_checks), so no automatic fix")) {
			t.Errorf("withheld finding = %+v, want an ask-user warning that says why", finding)
		}
	}
	want := map[string]string{"build": types.FindingCategoryCICheck, "preview": types.FindingCategoryCIReportOnly}
	if !maps.Equal(categories, want) {
		t.Fatalf("parked checks = %v, want %v", categories, want)
	}
	rounds, err := sctx.DB.GetRoundsByStep(stepResult.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(logs.targets, []string{"github-check-run:2"}) {
		t.Fatalf("log targets = %v, want only the required check", logs.targets)
	}
	if got := *rounds[0].DispatchedFindingIDs(); got != `["ci-2"]` {
		t.Fatalf("dispatched = %s, want only the required check", got)
	}
	history := stepRoundHistorySection(sctx)
	_, after, _ := strings.Cut(history, "\nauto_selected_to_fix:")
	chosenBlock, _, _ := strings.Cut(after, "\nauto_fix_left_unselected:")
	if !strings.Contains(chosenBlock, `"ci-2"`) || strings.Contains(chosenBlock, `"ci-1"`) {
		t.Fatalf("history names the dropped check as selected for repair:\n%s", history)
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

// Intent (issue #1794): a setup failure's job can be replaced before the repair
// reads the checks. The old job reaches no fixer, and a same-named job is not
// borrowed to decide what it was.
func TestCIStep_ReplacedSetupJobReturnsToObservation(t *testing.T) {
	t.Parallel()
	const selected = `{"findings":[{"id":"ci-1","severity":"warning","description":"preview","action":"ask-user","category":"ci-transient","check":"preview","check_id":"github-check-run:1"}]}`
	const chosen = `{"findings":[{"id":"ci-1","severity":"warning","description":"preview","action":"ask-user","category":"ci-transient","check":"preview","check_id":"github-check-run:1","person_chose":true}]}`
	replacement := []scm.Check{
		{Name: "preview", ProviderID: "github-check-run:2", Bucket: scm.CheckBucketFail, Optional: true},
		{Name: "preview", ProviderID: "github-check-run:3", Bucket: scm.CheckBucketFail},
	}
	cancelled := []scm.Check{{Name: "preview", ProviderID: "github-check-run:1", Bucket: scm.CheckBucketCancel}}
	for _, tc := range []struct {
		name     string
		selected string
		checks   []scm.Check
		provider scm.Provider
		fixes    int
	}{
		{name: "the list has no effect outside GitHub", selected: selected, checks: replacement, provider: scm.ProviderGitLab, fixes: 1},
		{name: "a replaced job waits", selected: selected, checks: replacement},
		{name: "a job still cancelled is repaired as before", selected: selected, checks: cancelled, fixes: 1},
		{name: "a person's selection is repaired", selected: chosen, checks: replacement, fixes: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, baseSHA, headSHA := setupGitRepo(t)
			ag := &mockAgent{name: "test", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
				return &agent.Result{Output: json.RawMessage(`{"summary":"no code change","code_change_needed":false}`)}, nil
			}}
			sctx := newTestContext(t, ag, dir, baseSHA, headSHA, config.Commands{})
			sctx.Config.CI.ReportOnlyChecks = []string{"preview"}
			sctx.PreviousFindings = tc.selected
			host := &completionSnapshotHost{checks: tc.checks, provider: tc.provider}
			if _, err := (&CIStep{}).repairFromFindings(sctx, host, &scm.PR{Number: "42"}); err != nil {
				t.Fatalf("repair: %v", err)
			}
			if len(ag.calls) != tc.fixes {
				t.Fatalf("fixer ran %d times, want %d", len(ag.calls), tc.fixes)
			}
		})
	}
}

// Intent (issue #1794): when the PR head moved, nothing is known about whether a
// listed check is still required, so it stays pending under what was observed
// and is not presented as report-only.
func TestCIStep_StaleHeadDoesNotCallACheckReportOnly(t *testing.T) {
	t.Parallel()
	dir, baseSHA, headSHA := setupGitRepo(t)
	ag := &mockAgent{name: "test", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
		return &agent.Result{Output: json.RawMessage(`{"summary":"no code change","code_change_needed":false}`)}, nil
	}}
	sctx := newTestContext(t, ag, dir, baseSHA, headSHA, config.Commands{})
	sctx.Config.CI.ReportOnlyChecks = []string{"preview"}
	sctx.PreviousFindings = `{"findings":[{"id":"ci-1","severity":"error","description":"preview","action":"auto-fix","category":"ci-check","check":"preview"},{"id":"ci-2","severity":"warning","description":"bot comment","action":"auto-fix","category":"ci-review-bot"}]}`
	host := &completionSnapshotHost{err: scm.ErrHeadChanged}
	outcome, err := (&CIStep{}).repairFromFindings(sctx, host, &scm.PR{Number: "42"})
	if err != nil || outcome == nil {
		t.Fatalf("outcome = %+v err = %v, want the unchanged sibling repair to park", outcome, err)
	}
	parked, err := types.ParseFindingsJSON(outcome.Findings)
	if err != nil {
		t.Fatal(err)
	}
	var stale *Finding
	for i := range parked.Items {
		if parked.Items[i].Check == "preview" {
			stale = &parked.Items[i]
		}
	}
	if stale == nil || stale.Category != types.FindingCategoryCICheck || !strings.Contains(stale.Description, "PR head moved") {
		t.Fatalf("parked = %+v, want preview pending as a stale ci-check", parked.Items)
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
