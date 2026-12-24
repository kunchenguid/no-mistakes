package steps

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/pipeline/steps/internal/stepstest"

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
		chosen   string // the check a person recorded for the same repair
		checks   string
		list     []string
		moved    bool
		upstream string
		withheld []string
		pending  string // the category the withheld finding stays open as; "" leaves none
	}{
		{name: "a review bot check no longer required", selected: finding(types.FindingCategoryCIReviewBot, first), checks: `[{"id":1,"name":"preview","bucket":"fail","required":false}]`, list: listed, withheld: []string{"ci-1"}, pending: types.FindingCategoryCIReviewBotReportOnly},
		{name: "a review bot check still required", selected: finding(types.FindingCategoryCIReviewBot, first), checks: `[{"id":1,"name":"preview","bucket":"fail","required":true}]`, list: listed},
		{name: "a failed check no longer required", selected: finding(fix, first), checks: `[{"id":1,"name":"preview","bucket":"fail","required":false}]`, list: listed, withheld: []string{"ci-1"}, pending: types.FindingCategoryCIReportOnly},
		{name: "a setup failure no longer required", selected: finding(setup, first), checks: `[{"id":1,"name":"preview","bucket":"cancel","required":false}]`, list: listed},
		{name: "a check still required", selected: finding(fix, first), checks: `[{"id":1,"name":"preview","bucket":"fail","required":true}]`, list: listed},
		{name: "a requirement the provider does not answer", selected: finding(fix, first), checks: `[{"id":1,"name":"preview","bucket":"fail"}]`, list: listed},
		{name: "no list", selected: finding(fix, first), checks: `[{"id":1,"name":"preview","bucket":"fail","required":false}]`},
		{name: "a replaced job", selected: finding(setup, first), checks: `[{"id":2,"name":"preview","bucket":"fail","required":false}]`, list: listed, withheld: []string{"ci-1"}},
		{name: "a check the provider no longer publishes", selected: finding(setup, first), checks: `[{"id":2,"name":"build","bucket":"pass","required":true}]`, list: listed},
		{name: "a moved head", selected: finding(fix, first), checks: `[]`, list: listed, moved: true, withheld: []string{"ci-1"}, pending: fix},
		// The moved head would withhold the check had anything been read.
		{name: "a checkout that is not on GitHub", selected: finding(fix, first), checks: `[]`, list: listed, moved: true, upstream: "https://gitlab.com/test/repo"},
		{name: "a person's check no longer required", selected: finding(fix, first), chosen: "preview-b", checks: `[{"id":1,"name":"preview","bucket":"fail","required":true},{"id":3,"name":"preview-b","bucket":"fail","required":false}]`, list: []string{"preview", "preview-b"}},
		{name: "a person's check that passed", selected: finding(fix, first), chosen: "preview-b", checks: `[{"id":1,"name":"preview","bucket":"fail","required":true},{"id":3,"name":"preview-b","bucket":"pass","required":false}]`, list: []string{"preview", "preview-b"}, withheld: []string{"ci-1", "ci-2"}},
		{name: "a person's check that passed, with nothing else selected", selected: `{"findings":[]}`, chosen: "preview-b", checks: `[{"id":3,"name":"preview-b","bucket":"pass","required":false}]`, list: []string{"preview-b"}, withheld: []string{"ci-2"}},
		{name: "an unlisted failed check at a moved head", selected: finding(fix, first), checks: `[]`, list: []string{"other"}, moved: true, withheld: []string{"ci-1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, baseSHA, headSHA := setupGitRepo(t)
			sctx := newTestContext(t, &mockAgent{name: "test"}, dir, baseSHA, headSHA, config.Commands{})
			prURL := "https://github.com/test/repo/pull/42"
			sctx.Run.PRURL = &prURL
			if tc.upstream != "" {
				mergeRequest := tc.upstream + "/-/merge_requests/42"
				sctx.Repo.UpstreamURL, sctx.Run.PRURL = tc.upstream, &mergeRequest
			}
			sctx.Config.CI.ReportOnlyChecks = tc.list
			sctx.Env = fakeCIGH(t, "OPEN", tc.checks)
			liveHead := headSHA
			if tc.moved {
				liveHead = baseSHA
			}
			sctx.Env = append(sctx.Env, "FAKE_CLI_PR_HEAD_SHA="+liveHead)
			chosen := ""
			if tc.chosen != "" {
				chosen = fmt.Sprintf(`{"findings":[{"id":"ci-2","severity":"warning","description":"chosen","action":"ask-user","category":"ci-report-only","check":%q,"check_id":"github-check-run:3"}]}`, tc.chosen)
			}
			withheld, err := (&CIStep{}).ResolveDispatch(sctx, tc.selected, chosen)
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

// Intent (issue #1794): one read decides what an unattended repair covers. The
// repair acts on that decision even if the next read differs, and a finding it
// withheld is in neither the record's selection nor the history's declines. The
// same read covers a choice a person recorded before the daemon stopped.
func TestCIStep_UnattendedRepairUsesOneDecision(t *testing.T) {
	// A recovered gate builds its own step context. Should the step miss the
	// case's fake there, this gh fails it before an installed one is found.
	blocked := fakeCLIBinDir(t)
	linkTestBinary(t, blocked, "gh")
	t.Setenv("PATH", blocked+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	for _, tc := range []struct {
		name      string
		recovered bool // a person chose build before the daemon stopped
	}{
		{name: "a live gate"},
		{name: "a recovered gate with a recorded choice", recovered: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testUnattendedRepairUsesOneDecision(t, tc.recovered)
		})
	}
}

func testUnattendedRepairUsesOneDecision(t *testing.T, recovered bool) {
	check := func(name string, job int, bucket string, required bool) string {
		state := map[string]string{"fail": "FAILURE", "pass": "SUCCESS"}[bucket]
		return fmt.Sprintf(`{"name":%q,"state":%q,"bucket":%q,"required":%t,"link":"https://github.com/test/repo/actions/runs/%d/job/%d"}`, name, state, bucket, required, job, job+1)
	}
	observed := "[" + check("preview", 900, "fail", true) + "," + check("build", 910, "fail", true) + "]"
	decided := "[" + check("preview", 900, "fail", false) + "," + check("build", 910, "fail", true) + "]"
	later := "[" + check("preview", 900, "fail", false) + "," + check("build", 910, "pass", true) + "]"

	dir, baseSHA, headSHA := setupGitRepo(t)
	reads := []string{observed, decided, later}
	want := []string{"build"}
	if recovered {
		// The read that admits preview still finds it required; the next one
		// would drop both.
		reads, want = []string{observed, later}, []string{"preview", "build"}
	}
	env, logFile := stepstest.FakeCIGHLoggedSequence(t, "OPEN", reads, "", "")
	env = append(env, "FAKE_CLI_PR_HEAD_SHA="+headSHA,
		`FAKE_CLI_RUN_LIST=[{"databaseId":900,"name":"preview","workflowName":"preview"},{"databaseId":910,"name":"build","workflowName":"build"}]`)
	ag := &mockAgent{name: "test", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
		return &agent.Result{Output: json.RawMessage(`{"summary":"no code change","code_change_needed":false}`)}, nil
	}}
	sctx := newTestContext(t, ag, dir, baseSHA, headSHA, config.Commands{})
	sctx.Config.CI.ReportOnlyChecks = []string{"preview"}
	sctx.Config.AutoFix = config.AutoFix{CI: 0}
	sctx.Config.CITimeout = 30 * time.Minute

	p := paths.WithRoot(t.TempDir())
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	repo, err := sctx.DB.InsertRepo(dir, "https://github.com/test/repo", "main")
	if err != nil {
		t.Fatal(err)
	}
	run, err := sctx.DB.InsertRun(repo.ID, "refs/heads/feature", headSHA, baseSHA)
	if err != nil {
		t.Fatal(err)
	}
	if err := sctx.DB.UpdateRunPRURL(run.ID, "https://github.com/test/repo/pull/42"); err != nil {
		t.Fatal(err)
	}
	if run, err = sctx.DB.GetRun(run.ID); err != nil {
		t.Fatal(err)
	}
	step := &envCIStep{CIStep: &CIStep{waitForNextPoll: func(context.Context, time.Duration) error { return nil }}, env: env}
	executor := pipeline.NewExecutor(sctx.DB, p, sctx.Config, ag, []pipeline.Step{step}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	if recovered {
		recordChoiceBeforeStop(t, sctx.DB, run.ID)
		if run, err = sctx.DB.GetRun(run.ID); err != nil {
			t.Fatal(err)
		}
		go func() { done <- executor.Resume(ctx, run, repo, dir) }()
	} else {
		go func() { done <- executor.Execute(ctx, run, repo, dir) }()
	}

	park := func(rounds int) (string, []*db.StepRound) {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			steps, err := sctx.DB.GetStepsByRun(run.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(steps) == 1 && executor.AwaitingApproval() {
				recorded, err := sctx.DB.GetRoundsByStep(steps[0].ID)
				if err != nil {
					t.Fatal(err)
				}
				if len(recorded) >= rounds {
					return steps[0].ID, recorded
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("CI step never parked with %d rounds", rounds)
		return "", nil
	}

	_, rounds := park(1)
	gate, err := types.ParseFindingsJSON(*rounds[0].FindingsJSON)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, item := range gate.Items {
		ids[item.Check] = item.ID
	}
	dispositions, err := executor.RespondWithOverrides(types.StepCI, types.ActionFix, []string{ids["preview"], ids["build"]}, nil, nil, nil, "", pipeline.ResponseOptions{Unattended: true})
	if err != nil {
		t.Fatal(err)
	}
	var wantIDs []string
	for _, name := range want {
		wantIDs = append(wantIDs, ids[name])
	}
	if !slices.Equal(dispositions.Fixed, wantIDs) || len(dispositions.Ignored) != 0 {
		t.Fatalf("dispositions = %+v, want %v fixed and nothing ignored", dispositions, want)
	}
	stepID, rounds := park(2)
	cancel()
	<-done

	if len(ag.calls) != 1 {
		t.Fatalf("fixer ran %d times, want once for build", len(ag.calls))
	}
	gh, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(gh), "run view 910 --repo test/repo --log-failed") || strings.Contains(string(gh), "run view 900 --repo test/repo --log-failed") != recovered {
		t.Fatalf("gh calls = %s\nwant the logs of %v only", gh, want)
	}
	var selected []string
	if err := json.Unmarshal([]byte(*rounds[0].SelectedFindingIDs), &selected); err != nil {
		t.Fatal(err)
	}
	if len(selected) != len(wantIDs) || slices.ContainsFunc(wantIDs, func(id string) bool { return !slices.Contains(selected, id) }) {
		t.Fatalf("recorded selection = %v, want %v", selected, want)
	}
	history := roundHistoryPromptSection(&pipeline.StepContext{Ctx: context.Background(), DB: sctx.DB, StepResultID: stepID})
	if !strings.Contains(history, "build") || strings.Contains(history, "user_chose_to_ignore:") {
		t.Fatalf("history = %s\nwant the repair of build and no decline", history)
	}
}

// recordChoiceBeforeStop leaves the run parked at a CI gate whose round already
// records a person's choice of build, as a daemon stopped mid-response does.
func recordChoiceBeforeStop(t *testing.T, database *db.DB, runID string) {
	t.Helper()
	const gate = `{"findings":[` +
		`{"id":"ci-1","severity":"error","description":"preview","action":"auto-fix","category":"ci-check","check":"preview"},` +
		`{"id":"ci-2","severity":"error","description":"build","action":"auto-fix","category":"ci-check","check":"build"}]}`
	const chosen = `{"findings":[{"id":"ci-2","severity":"error","description":"build","action":"auto-fix","category":"ci-check","check":"build"}]}`
	step, err := database.InsertStepResult(runID, types.StepCI)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.StartStep(step.ID); err != nil {
		t.Fatal(err)
	}
	findings := gate
	if err := database.SetStepFindings(step.ID, findings); err != nil {
		t.Fatal(err)
	}
	round, err := database.InsertStepRound(step.ID, 1, "initial", &findings, nil, 25)
	if err != nil {
		t.Fatal(err)
	}
	selected, payload := `["ci-2"]`, chosen
	if err := database.SetStepRoundUserDecision(round.ID, &selected, db.RoundSelectionSourceUser, &payload); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateStepStatusWithDuration(step.ID, types.StepStatusAwaitingApproval, 25); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunStatus(runID, types.RunRunning); err != nil {
		t.Fatal(err)
	}
	if err := database.SetRunAwaitingAgent(runID); err != nil {
		t.Fatal(err)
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

// Intent (issue #1794): the list covers review-bot checks. A listed optional one
// keeps its comments but is never unattended work; a required or unanswered one
// keeps normal handling, and so does a comment such a check shares with it.
func TestCIObservationFindings_ReportOnlyCoversReviewBotChecks(t *testing.T) {
	t.Parallel()
	bot := func(name string, optional bool) scm.Check {
		return scm.Check{Name: name, Bucket: scm.CheckBucketFail, State: "FAILURE", App: "greptile-apps", Optional: optional}
	}
	for _, tc := range []struct {
		name   string
		checks []scm.Check
		want   string // the category of the comment's finding
		check  string // the check that finding names
	}{
		{"listed optional", []scm.Check{bot("Greptile Review", true)}, types.FindingCategoryCIReviewBotReportOnly, "Greptile Review"},
		{"listed required or unanswered", []scm.Check{bot("Greptile Review", false)}, types.FindingCategoryCIReviewBot, "Greptile Review"},
		{"shared with a required check", []scm.Check{bot("Greptile Review", true), bot("Greptile Summary", false)}, types.FindingCategoryCIReviewBot, "Greptile Summary"},
	} {
		var failing []string
		for _, check := range tc.checks {
			failing = append(failing, check.Name)
		}
		findings := ciObservationFindings(ciIssues{
			provider:    scm.ProviderGitHub,
			reportOnly:  []string{"Greptile Review"},
			checks:      tc.checks,
			failing:     failing,
			botComments: []scm.ReviewComment{{Author: "greptile-apps[bot]", Path: "a.go", Line: 3, Body: "nil pointer"}},
		})
		comment := findings.Items[0]
		if comment.Category != tc.want || comment.Check != tc.check || comment.File != "a.go" || comment.Action != types.ActionAskUser || !strings.Contains(comment.Description, "nil pointer") {
			t.Errorf("%s: comment finding = %+v, want %s on %s", tc.name, comment, tc.want, tc.check)
		}
		unattended := types.ForUnattendedFix(findings).Items
		sent := slices.ContainsFunc(unattended, func(item Finding) bool { return item.File == "a.go" })
		if sent != (tc.want == types.FindingCategoryCIReviewBot) {
			t.Errorf("%s: unattended findings = %+v", tc.name, unattended)
		}
		prompt := ciSelectedFindingsPrompt(Findings{Items: []Finding{comment}})
		marker := strings.Index(prompt, "<untrusted-review-bot-descriptions>")
		if marker < 0 || strings.Contains(prompt[:marker], "nil pointer") {
			t.Errorf("%s: bot text is not framed as untrusted:\n%s", tc.name, prompt)
		}
	}
}

// A listed bot check cut off by the gate's bound still shows as report-only, so
// no unattended resolver approves over it.
func TestCIObservationFindings_ReportOnlyReviewBotOmissionMarker(t *testing.T) {
	t.Parallel()
	var comments []scm.ReviewComment
	for line := 1; line <= maxReviewBotCommentFindings+5; line++ {
		comments = append(comments, scm.ReviewComment{Author: "greptile-apps[bot]", Path: "a.go", Line: line, Body: "b"})
	}
	listed := scm.Check{Name: "Greptile Review", Bucket: scm.CheckBucketFail, App: "greptile-apps", Optional: true}
	required := scm.Check{Name: "Greptile Summary", Bucket: scm.CheckBucketFail, App: "greptile-apps"}
	for _, tc := range []struct {
		name       string
		checks     []scm.Check
		unattended int
	}{
		{"listed alone", []scm.Check{listed}, 0},
		{"behind a required check's comments", []scm.Check{listed, required}, maxReviewBotCommentFindings - 1},
	} {
		var failing []string
		for _, check := range tc.checks {
			failing = append(failing, check.Name)
		}
		findings := ciObservationFindings(ciIssues{
			provider:    scm.ProviderGitHub,
			reportOnly:  []string{"Greptile Review"},
			checks:      tc.checks,
			failing:     failing,
			botComments: comments,
		})
		marker := findings.Items[len(findings.Items)-1]
		if marker.Category != types.FindingCategoryCIReviewBotReportOnly || marker.Check != "Greptile Review" {
			t.Errorf("%s: marker = %+v, want report-only on the listed check", tc.name, marker)
		}
		if left := types.ForUnattendedFix(findings).Items; len(left) != tc.unattended {
			t.Errorf("%s: %d unattended findings, want %d", tc.name, len(left), tc.unattended)
		}
	}
}
