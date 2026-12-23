package citest

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/cimonitor"
	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/pipeline/steps"
	"github.com/kunchenguid/no-mistakes/internal/pipeline/steps/internal/stepstest"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// TestCIStep_GreenChecksReleaseWithoutWaitingForTheMerge proves the opt-in
// ci.release_after_checks_pass: the green observation finishes the step there,
// so it never waits another poll interval (the recorded step duration is the CI
// window) and it leaves the checks verdict for the executor to complete
// atomically. Reading the PR state exactly once pins the other half: with no
// further poll, a merge that happens afterwards cannot be observed and cannot
// change what this run records.
func TestCIStep_GreenChecksReleaseWithoutWaitingForTheMerge(t *testing.T) {
	t.Parallel()
	dir, baseSHA, headSHA := stepstest.SetupGitRepo(t)

	env, logFile := stepstest.FakeCIGHLoggedSequence(t, "OPEN",
		[]string{`[{"name":"build","state":"SUCCESS","bucket":"pass"}]`}, "MERGEABLE", "")

	prURL := "https://github.com/test/repo/pull/42"
	ag := &stepstest.MockAgent{AgentName: "test"}
	sctx := stepstest.NewTestContextWithDBRecords(t, ag, dir, baseSHA, headSHA, config.Commands{})
	sctx.CIReadinessChanged = func(ready, _ bool) {
		if ready {
			t.Error("release must not publish live-monitor readiness")
		}
	}
	sctx.Env = env
	sctx.Run.PRURL = &prURL
	sctx.Config.CITimeout = 10 * time.Minute
	sctx.Config.CI.ReleaseAfterChecksPass = true

	var logs []string
	sctx.Log = func(s string) { logs = append(logs, s) }

	step := (&steps.CIStep{}).SetWaitForNextPoll(func(context.Context, time.Duration) error {
		t.Fatal("the opt-in release finishes at green and must never poll again")
		return nil
	})
	outcome, err := step.Execute(sctx)
	if err != nil {
		t.Fatalf("CI step returned error: %v", err)
	}
	if outcome == nil || outcome.NeedsApproval || outcome.AutoFixable || outcome.Findings != "" {
		t.Fatalf("outcome = %#v, want a plain success verdict", outcome)
	}

	run, err := sctx.DB.GetRun(sctx.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.CIReadyAt != nil {
		t.Fatal("release readiness must wait for atomic step completion")
	}
	if outcome.CIReadyNoCI == nil || *outcome.CIReadyNoCI {
		t.Fatal("green verdict must request completion with observed-check readiness")
	}
	if run.CIReadyNoCI {
		t.Fatal("green checks must not claim the trusted no_ci declaration")
	}
	if run.PRState == nil || *run.PRState != "open" {
		t.Fatalf("PR state = %v, want open at the release point", run.PRState)
	}

	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, cimonitor.ChecksPassedCompleteMsg) {
		t.Fatalf("logs = %v, want the release verdict", logs)
	}
	if strings.Contains(joined, cimonitor.ChecksPassedMsg) {
		t.Fatalf("logs = %v, must not claim the monitor is still watching", logs)
	}

	if got := countGHStateReads(t, logFile); got != 1 {
		t.Fatalf("PR state reads = %d, want the single observation the release is made on", got)
	}
}

func TestCIStep_RequiredCheckMustRegisterAndPassBeforeRelease(t *testing.T) {
	t.Parallel()
	dir, base, head := stepstest.SetupGitRepo(t)
	const fast = `{"name":"fast","bucket":"pass"}`
	env, _ := stepstest.FakeCIGHLoggedSequence(t, "OPEN", []string{
		`[` + fast + `]`,
		`[` + fast + `,{"name":"slow","bucket":"pending"}]`,
		`[` + fast + `,{"name":"slow","bucket":"pass"}]`,
	}, "MERGEABLE", "")
	sctx := stepstest.NewTestContextWithDBRecords(t, nil, dir, base, head, config.Commands{})
	url := "https://github.com/test/repo/pull/42"
	sctx.Run.PRURL = &url
	sctx.Env = append(env, "FAKE_CLI_REQUIRED_CONTEXT=slow", "FAKE_CLI_PR_HEAD_SHA="+head)
	sctx.Config.CI.ReleaseAfterChecksPass = true
	logs := []string{cimonitor.ChecksPassedMsg}
	sctx.Log = func(line string) { logs = append(logs, line) }
	waits := 0
	step := (&steps.CIStep{}).SetWaitForNextPoll(func(context.Context, time.Duration) error {
		waits++
		var want string
		switch waits {
		case 1:
			want = `Required CI checks have not registered: "slow"`
		case 2:
			want = cimonitor.ChecksRunningMsg
		default:
			t.Fatal("still waiting after the required check passed")
		}
		activity := cimonitor.ParseActivity(logs)
		if activity.Ready || activity.LastEvent != want {
			t.Fatalf("poll %d activity = %+v, want non-ready with latest status %q", waits, activity, want)
		}
		return nil
	})
	out, err := step.Execute(sctx)
	if err != nil || out == nil || out.CIReadyNoCI == nil || *out.CIReadyNoCI || waits != 2 {
		t.Fatalf("waits=%d outcome=%+v err=%v, want release only after missing and pending polls", waits, out, err)
	}
}

func TestCIStep_UnreadableRequiredChecksParkInsteadOfReleasing(t *testing.T) {
	t.Parallel()
	dir, base, head := stepstest.SetupGitRepo(t)
	// Even if gh exits zero with partial data, null protection alongside a
	// GraphQL error is not evidence of an unprotected branch.
	const partial = `{"errors":[{"type":"FORBIDDEN","path":["repository","pullRequest","baseRef","refUpdateRule"]}],` +
		`"data":{"repository":{"pullRequest":{"baseRef":{"refUpdateRule":null,"branchProtectionRule":null,"rules":{"nodes":[],"pageInfo":{"hasNextPage":false}}}},` +
		`"object":{"statusCheckRollup":{"contexts":{"nodes":[{"__typename":"CheckRun","name":"fast","conclusion":"SUCCESS"}]}}}}}}`
	sctx := stepstest.NewTestContextWithDBRecords(t, nil, dir, base, head, config.Commands{})
	url := "https://github.com/test/repo/pull/42"
	sctx.Run.PRURL = &url
	sctx.Env = append(stepstest.FakeCIGH(t, "OPEN", partial), "FAKE_CLI_PR_HEAD_SHA="+head)
	sctx.Config.CI.ReleaseAfterChecksPass = true
	waits := 0
	step := (&steps.CIStep{}).SetWaitForNextPoll(func(context.Context, time.Duration) error {
		waits++
		if waits >= steps.ConsecutiveCheckErrorLimit() {
			t.Fatal("kept polling after persistent required-check read failures")
		}
		return nil
	})
	out, err := step.Execute(sctx)
	if err != nil || out == nil || !out.NeedsApproval || out.CIReadyNoCI != nil || !strings.Contains(out.Findings, "GraphQL errors reading head and required checks") {
		t.Fatalf("outcome=%+v err=%v, want a required-check read finding", out, err)
	}
}

func TestCIStep_BranchLookupWithoutRequirementsAllowsRelease(t *testing.T) {
	t.Parallel()
	dir, base, head := stepstest.SetupGitRepo(t)
	const rollup = `{"errors":[{"type":"FORBIDDEN","path":["repository","pullRequest","baseRef","branchProtectionRule"]}],` +
		`"data":{"repository":{"pullRequest":{"baseRef":{"name":"main","refUpdateRule":{"requiredStatusCheckContexts":[]},"branchProtectionRule":null,"rules":{"nodes":[],"pageInfo":{"hasNextPage":false}}}},` +
		`"object":{"statusCheckRollup":{"contexts":{"nodes":[{"__typename":"CheckRun","name":"fast","conclusion":"SUCCESS","isRequired":false}]}}}}}}`
	sctx := stepstest.NewTestContextWithDBRecords(t, nil, dir, base, head, config.Commands{})
	url := "https://github.com/test/repo/pull/42"
	sctx.Run.PRURL = &url
	sctx.Env = append(stepstest.FakeCIGH(t, "OPEN", rollup), "FAKE_CLI_PR_HEAD_SHA="+head,
		`FAKE_CLI_BRANCH_PROTECTION={"name":"main","protection":{"required_status_checks":{"contexts":[]}}}`)
	sctx.Config.CI.ReleaseAfterChecksPass = true
	step := (&steps.CIStep{}).SetWaitForNextPoll(func(context.Context, time.Duration) error {
		t.Fatal("the green rollup and explicit empty requirements should release on the first poll")
		return nil
	})
	out, err := step.Execute(sctx)
	if err != nil || out == nil || out.CIReadyNoCI == nil || *out.CIReadyNoCI {
		t.Fatalf("outcome=%+v err=%v, want release with observed-check readiness", out, err)
	}
}

func TestCIStep_MissingRequiredCheckDoesNotDeferMergeConflict(t *testing.T) {
	t.Parallel()
	dir, base, head := stepstest.SetupGitRepo(t)
	env, _ := stepstest.FakeCIGHLoggedSequence(t, "OPEN", []string{"[]"}, "CONFLICTING", "")
	sctx := stepstest.NewTestContextWithDBRecords(t, nil, dir, base, head, config.Commands{})
	url := "https://github.com/test/repo/pull/42"
	sctx.Run.PRURL = &url
	sctx.Env = append(env, "FAKE_CLI_REQUIRED_CONTEXT=build", "FAKE_CLI_PR_HEAD_SHA="+head)
	sctx.Config.CI.ReleaseAfterChecksPass = true

	step := (&steps.CIStep{}).SetWaitForNextPoll(func(context.Context, time.Duration) error {
		t.Fatal("a required check without a job must not defer the conflict")
		return nil
	})
	out, err := step.Execute(sctx)
	if err != nil || out == nil || !out.NeedsApproval || out.CIReadyNoCI != nil {
		t.Fatalf("outcome=%+v err=%v, want a conflict finding before release", out, err)
	}
	findings, err := types.ParseFindingsJSON(out.Findings)
	if err != nil || len(findings.Items) != 1 || findings.Items[0].Category != types.FindingCategoryCIMergeConflict || findings.Items[0].Action != types.ActionAutoFix {
		t.Fatalf("findings=%+v err=%v, want one auto-fix merge conflict", findings, err)
	}
}

// TestCIStep_TrustedNoCIReleasesWithoutWaiting is the same opt-in release for
// the other readiness path: a trusted default-branch no_ci declaration with zero
// registered checks. The declaration stays inspectable on the release line.
func TestCIStep_TrustedNoCIReleasesWithoutWaiting(t *testing.T) {
	t.Parallel()
	dir, baseSHA, headSHA := stepstest.SetupGitRepo(t)

	env := stepstest.FakeCIGH(t, "OPEN", "[]")

	prURL := "https://github.com/test/repo/pull/42"
	ag := &stepstest.MockAgent{AgentName: "test"}
	sctx := stepstest.NewTestContextWithDBRecords(t, ag, dir, baseSHA, headSHA, config.Commands{})
	sctx.CIReadinessChanged = func(ready, _ bool) {
		if ready {
			t.Error("release must not publish live-monitor readiness")
		}
	}
	sctx.Env = env
	sctx.Run.PRURL = &prURL
	sctx.Config.CITimeout = 10 * time.Minute
	sctx.Config.NoCI = true
	sctx.Config.CI.ReleaseAfterChecksPass = true

	var logs []string
	sctx.Log = func(s string) { logs = append(logs, s) }

	step := (&steps.CIStep{}).SetWaitForNextPoll(func(context.Context, time.Duration) error {
		t.Fatal("a declared no-CI head releases at readiness and must never poll again")
		return nil
	})
	outcome, err := step.Execute(sctx)
	if err != nil {
		t.Fatalf("CI step returned error: %v", err)
	}
	if outcome == nil || outcome.NeedsApproval || outcome.AutoFixable || outcome.Findings != "" {
		t.Fatalf("outcome = %#v, want a plain success verdict", outcome)
	}

	run, err := sctx.DB.GetRun(sctx.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.CIReadyAt != nil {
		t.Fatal("release readiness must wait for atomic step completion")
	}
	if outcome.CIReadyNoCI == nil || !*outcome.CIReadyNoCI {
		t.Fatal("no-CI verdict must request completion with declared readiness")
	}
	if !strings.Contains(strings.Join(logs, "\n"), cimonitor.NoChecksPassedCompleteMsg) {
		t.Fatalf("logs = %v, want the declared no-CI release verdict", logs)
	}
}

// TestCIStep_DefaultKeepsMonitoringAfterGreenChecks pins the default the opt-in
// leaves untouched: a green observation only clears the failure signal, the step
// never declares the release verdict, and the monitor keeps polling until the PR
// is merged, closed, or its idle timeout elapses.
func TestCIStep_DefaultKeepsMonitoringAfterGreenChecks(t *testing.T) {
	t.Parallel()
	dir, baseSHA, headSHA := stepstest.SetupGitRepo(t)

	checksJSON := `[{"name":"build","state":"SUCCESS","bucket":"pass"}]`
	env := stepstest.FakeCIGH(t, "OPEN", checksJSON)

	prURL := "https://github.com/test/repo/pull/42"
	ag := &stepstest.MockAgent{AgentName: "test"}
	sctx := stepstest.NewTestContextWithDBRecords(t, ag, dir, baseSHA, headSHA, config.Commands{})
	sctx.Env = env
	sctx.Run.PRURL = &prURL
	sctx.Config.CITimeout = 10 * time.Minute

	var logs []string
	sctx.Log = func(s string) { logs = append(logs, s) }

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sctx.Ctx = ctx

	polls := 0
	step := (&steps.CIStep{}).SetWaitForNextPoll(func(ctx context.Context, interval time.Duration) error {
		polls++
		cancel()
		return ctx.Err()
	})
	outcome, err := step.Execute(sctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("default mode must keep monitoring after green checks, got outcome=%#v err=%v", outcome, err)
	}
	if polls != 1 {
		t.Fatalf("polls after green checks = %d, want the monitor's wait", polls)
	}
	if outcome != nil && outcome.CIReadyNoCI != nil {
		t.Fatal("default mode must never declare the opt-in release verdict")
	}
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, cimonitor.ChecksPassedMsg) {
		t.Fatalf("logs = %v, want the still-monitoring checks-passed line", logs)
	}
	if strings.Contains(joined, cimonitor.ChecksPassedCompleteMsg) {
		t.Fatalf("logs = %v, must not claim the release verdict by default", logs)
	}
}

// countGHStateReads counts the `gh pr view --json state` invocations the CI
// step issued, which is its observation window over the PR's lifecycle.
func countGHStateReads(t *testing.T, logFile string) int {
	t.Helper()
	count := 0
	for _, line := range strings.Split(strings.TrimSpace(ghLog(t, logFile)), "\n") {
		if strings.Contains(line, "pr view") && strings.Contains(line, "--json state") {
			count++
		}
	}
	return count
}
