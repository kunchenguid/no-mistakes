package citest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/pipeline/steps"
	"github.com/kunchenguid/no-mistakes/internal/pipeline/steps/internal/stepstest"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

func TestCIStep_TimeoutWithOpenPRNeedsApprovalAndDoesNotSleepPastDeadline(t *testing.T) {
	t.Parallel()
	dir, baseSHA, headSHA := stepstest.SetupGitRepo(t)

	env := stepstest.FakeCIGH(t, "OPEN", "[]")

	prURL := "https://github.com/test/repo/pull/42"
	ag := &stepstest.MockAgent{AgentName: "test"}
	sctx := stepstest.NewTestContext(t, ag, dir, baseSHA, headSHA, config.Commands{})
	sctx.Env = env
	sctx.Run.PRURL = &prURL
	sctx.Config.CITimeout = 2 * time.Second

	started := time.Unix(1700000000, 0)
	now := started
	var intervals []time.Duration

	step := (&steps.CIStep{}).SetNow(func() time.Time {
		return now
	}).SetWaitForNextPoll(func(ctx context.Context, interval time.Duration) error {
		intervals = append(intervals, interval)
		now = now.Add(interval)
		return nil
	})
	outcome, err := stepstest.ExecuteWithAutoFix(t, step, sctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !outcome.NeedsApproval {
		t.Fatal("expected approval when CI monitoring times out before PR is merged or closed")
	}
	var findings types.Findings
	if err := json.Unmarshal([]byte(outcome.Findings), &findings); err != nil {
		t.Fatalf("unmarshal findings: %v", err)
	}
	if !strings.Contains(findings.Summary, "timed out") {
		t.Fatalf("expected timeout finding summary, got %+v", findings)
	}
	if len(intervals) != 1 {
		t.Fatalf("expected exactly one poll wait before timeout, got %d", len(intervals))
	}
	if intervals[0] != 2*time.Second {
		t.Fatalf("wait interval = %v, want clipped timeout %v", intervals[0], 2*time.Second)
	}
}

func TestCIStep_UnknownMergeableStateDoesNotExitCleanly(t *testing.T) {
	t.Parallel()
	dir, baseSHA, headSHA := stepstest.SetupGitRepo(t)

	checksJSON := `[{"name":"build","state":"SUCCESS","bucket":"pass"}]`
	env := stepstest.FakeCIGHMergeable(t, "OPEN", checksJSON, "UNKNOWN")

	prURL := "https://github.com/test/repo/pull/42"
	ag := &stepstest.MockAgent{AgentName: "test"}
	sctx := stepstest.NewTestContext(t, ag, dir, baseSHA, headSHA, config.Commands{})
	sctx.Env = env
	sctx.Run.PRURL = &prURL
	sctx.Config.CITimeout = 10 * time.Second

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sctx.Ctx = ctx

	var logs []string
	sctx.Log = func(s string) { logs = append(logs, s) }

	step := (&steps.CIStep{}).SetWaitForNextPoll(func(ctx context.Context, interval time.Duration) error {
		cancel()
		return ctx.Err()
	})

	_, err := stepstest.ExecuteWithAutoFix(t, step, sctx, 0)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected polling to continue until canceled, got %v", err)
	}

	for _, l := range logs {
		if strings.Contains(l, "all CI checks passed") {
			t.Fatalf("expected UNKNOWN mergeability to block clean exit, got logs: %v", logs)
		}
	}
}

// A green PR that only waits for the forge to compute mergeability is read
// again after seconds instead of a full poll interval, a bounded number of
// times and never before late checks had the first ordinary interval to appear.
func TestCIStep_RechecksPendingMergeabilityPromptly(t *testing.T) {
	t.Parallel()
	const green = `[{"name":"build","state":"SUCCESS","bucket":"pass"}]`
	const pending = `[{"name":"build","state":"PENDING","bucket":"pending"}]`
	s := time.Second
	for _, tc := range []struct {
		name, checks string
		mergeable    string
		noCI         bool
		want         []time.Duration
	}{
		{name: "green", checks: green, mergeable: "UNKNOWN", want: []time.Duration{30 * s, 2 * s, 4 * s, 8 * s, 30 * s, 30 * s}},
		{name: "declared no CI", checks: "[]", mergeable: "UNKNOWN", noCI: true, want: []time.Duration{2 * s, 4 * s, 8 * s, 30 * s}},
		{name: "undeclared empty checks", checks: "[]", mergeable: "UNKNOWN", want: []time.Duration{30 * s, 30 * s}},
		{name: "checks still running", checks: pending, mergeable: "UNKNOWN", want: []time.Duration{30 * s, 30 * s}},
		{name: "mergeability known", checks: green, mergeable: "MERGEABLE", want: []time.Duration{30 * s, 30 * s}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, baseSHA, headSHA := stepstest.SetupGitRepo(t)
			prURL := "https://github.com/test/repo/pull/42"
			sctx := stepstest.NewTestContext(t, &stepstest.MockAgent{AgentName: "test"}, dir, baseSHA, headSHA, config.Commands{})
			sctx.Env = stepstest.FakeCIGHMergeable(t, "OPEN", tc.checks, tc.mergeable)
			sctx.Run.PRURL = &prURL
			sctx.Config.CITimeout = time.Hour
			sctx.Config.NoCI = tc.noCI

			current := time.Unix(1700000000, 0)
			var waits []time.Duration
			step := (&steps.CIStep{}).SetNow(func() time.Time { return current }).SetWaitForNextPoll(func(_ context.Context, interval time.Duration) error {
				waits = append(waits, interval)
				current = current.Add(interval)
				if len(waits) == len(tc.want) {
					return context.Canceled
				}
				return nil
			})
			if _, err := step.Execute(sctx); !errors.Is(err, context.Canceled) {
				t.Fatalf("expected polling to continue until canceled, got %v", err)
			}
			if !slices.Equal(waits, tc.want) {
				t.Fatalf("waits = %v, want %v", waits, tc.want)
			}
		})
	}
}

func TestCIStep_MergeableLookupErrorDoesNotReportReadyWhenChecksPass(t *testing.T) {
	t.Parallel()
	dir, baseSHA, headSHA := stepstest.SetupGitRepo(t)

	checksJSON := `[{"name":"build","state":"SUCCESS","bucket":"pass"}]`
	env := stepstest.FakeCIGHMergeableError(t, "OPEN", checksJSON, "gh mergeable failed")

	prURL := "https://github.com/test/repo/pull/42"
	ag := &stepstest.MockAgent{AgentName: "test"}
	sctx := stepstest.NewTestContext(t, ag, dir, baseSHA, headSHA, config.Commands{})
	sctx.Env = env
	sctx.Run.PRURL = &prURL
	sctx.Config.CITimeout = 10 * time.Second

	var logs []string
	sctx.Log = func(s string) { logs = append(logs, s) }

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sctx.Ctx = ctx

	step := (&steps.CIStep{}).SetWaitForNextPoll(func(ctx context.Context, interval time.Duration) error {
		cancel()
		return ctx.Err()
	})

	_, err := stepstest.ExecuteWithAutoFix(t, step, sctx, 0)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected polling to continue after passing checks, got %v", err)
	}

	foundWarning := false
	for _, l := range logs {
		if strings.Contains(l, "could not check mergeable state") {
			foundWarning = true
		}
		if strings.Contains(l, "all CI checks passed - still monitoring until merged or closed") {
			t.Fatalf("expected mergeable lookup error to block ready log, got logs: %v", logs)
		}
	}
	if !foundWarning {
		t.Fatalf("expected mergeable lookup warning, got logs: %v", logs)
	}
}

func TestCIStep_PRStateLookupErrorDoesNotReportReadyWhenChecksPass(t *testing.T) {
	t.Parallel()
	dir, baseSHA, headSHA := stepstest.SetupGitRepo(t)

	checksJSON := `[{"name":"build","state":"SUCCESS","bucket":"pass"}]`
	env := stepstest.FakeCIGHStateError(t, "gh state failed", checksJSON)

	prURL := "https://github.com/test/repo/pull/42"
	ag := &stepstest.MockAgent{AgentName: "test"}
	sctx := stepstest.NewTestContext(t, ag, dir, baseSHA, headSHA, config.Commands{})
	sctx.Env = env
	sctx.Run.PRURL = &prURL
	sctx.Config.CITimeout = 10 * time.Second

	var logs []string
	sctx.Log = func(s string) { logs = append(logs, s) }

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sctx.Ctx = ctx

	step := (&steps.CIStep{}).SetWaitForNextPoll(func(ctx context.Context, interval time.Duration) error {
		cancel()
		return ctx.Err()
	})

	_, err := stepstest.ExecuteWithAutoFix(t, step, sctx, 0)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected polling to continue after passing checks, got %v", err)
	}

	foundWarning := false
	for _, l := range logs {
		if strings.Contains(l, "could not check PR state") {
			foundWarning = true
		}
		if strings.Contains(l, "all CI checks passed - still monitoring until merged or closed") {
			t.Fatalf("expected PR state lookup error to block ready log, got logs: %v", logs)
		}
	}
	if !foundWarning {
		t.Fatalf("expected PR state lookup warning, got logs: %v", logs)
	}
}

func TestCIStep_TimeoutWithUnknownMergeableState_NeedsApproval(t *testing.T) {
	t.Parallel()
	dir, baseSHA, headSHA := stepstest.SetupGitRepo(t)

	checksJSON := `[{"name":"build","state":"SUCCESS","bucket":"pass"}]`
	env := stepstest.FakeCIGHMergeable(t, "OPEN", checksJSON, "UNKNOWN")

	prURL := "https://github.com/test/repo/pull/42"
	ag := &stepstest.MockAgent{AgentName: "test"}
	sctx := stepstest.NewTestContext(t, ag, dir, baseSHA, headSHA, config.Commands{})
	sctx.Env = env
	sctx.Run.PRURL = &prURL
	sctx.Config.CITimeout = 2 * time.Second

	started := time.Unix(1700000000, 0)
	now := started
	step := (&steps.CIStep{}).SetNow(func() time.Time {
		return now
	}).SetWaitForNextPoll(func(ctx context.Context, interval time.Duration) error {
		now = now.Add(interval)
		return nil
	})

	outcome, err := stepstest.ExecuteWithAutoFix(t, step, sctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !outcome.NeedsApproval {
		t.Fatal("expected NeedsApproval when mergeability stays unknown until timeout")
	}

	var findings types.Findings
	if err := json.Unmarshal([]byte(outcome.Findings), &findings); err != nil {
		t.Fatalf("unmarshal findings: %v", err)
	}

	found := false
	for _, item := range findings.Items {
		if strings.Contains(strings.ToLower(item.Description), "mergeable") || strings.Contains(strings.ToLower(item.Description), "mergeability") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected unresolved mergeability finding, got %+v", findings.Items)
	}
}

func TestCIStep_TimeoutWithKnownFailureAndPendingCheck_NeedsApproval(t *testing.T) {
	t.Parallel()
	dir, baseSHA, headSHA := stepstest.SetupGitRepo(t)

	checksJSON := `[{"name":"build","state":"FAILURE","bucket":"fail"},{"name":"test","state":"PENDING","bucket":"pending"}]`
	env := stepstest.FakeCIGHMergeable(t, "OPEN", checksJSON, "CONFLICTING")

	prURL := "https://github.com/test/repo/pull/42"
	ag := &stepstest.MockAgent{AgentName: "test"}
	sctx := stepstest.NewTestContext(t, ag, dir, baseSHA, headSHA, config.Commands{})
	sctx.Env = env
	sctx.Run.PRURL = &prURL
	sctx.Config.CITimeout = 2 * time.Second
	sctx.Config.AutoFix = config.AutoFix{CI: 3}

	started := time.Unix(1700000000, 0)
	now := started
	step := (&steps.CIStep{}).SetNow(func() time.Time {
		return now
	}).SetWaitForNextPoll(func(ctx context.Context, interval time.Duration) error {
		now = now.Add(interval)
		return nil
	})

	outcome, err := stepstest.ExecuteWithAutoFix(t, step, sctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !outcome.NeedsApproval {
		t.Fatal("expected NeedsApproval when known CI issues remain at timeout")
	}

	var findings types.Findings
	if err := json.Unmarshal([]byte(outcome.Findings), &findings); err != nil {
		t.Fatalf("unmarshal findings: %v", err)
	}

	foundFailure := false
	foundConflict := false
	for _, item := range findings.Items {
		desc := strings.ToLower(item.Description)
		if strings.Contains(desc, "build") {
			foundFailure = true
		}
		if strings.Contains(desc, "merge conflict") {
			foundConflict = true
		}
	}
	if !foundFailure || !foundConflict {
		t.Fatalf("expected failing check and merge conflict findings, got %+v", findings.Items)
	}
}

func TestCIStep_TimeoutWithMergeConflictAndCheckLookupError_NeedsApproval(t *testing.T) {
	t.Parallel()
	dir, baseSHA, headSHA := stepstest.SetupGitRepo(t)

	env := stepstest.FakeCIGHChecksError(t, "OPEN", "CONFLICTING", "gh checks failed")

	prURL := "https://github.com/test/repo/pull/42"
	ag := &stepstest.MockAgent{AgentName: "test"}
	sctx := stepstest.NewTestContext(t, ag, dir, baseSHA, headSHA, config.Commands{})
	sctx.Env = env
	sctx.Run.PRURL = &prURL
	sctx.Config.CITimeout = 2 * time.Second

	started := time.Unix(1700000000, 0)
	now := started
	step := (&steps.CIStep{}).SetNow(func() time.Time {
		return now
	}).SetWaitForNextPoll(func(ctx context.Context, interval time.Duration) error {
		now = now.Add(interval)
		return nil
	})

	outcome, err := stepstest.ExecuteWithAutoFix(t, step, sctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !outcome.NeedsApproval {
		t.Fatal("expected NeedsApproval when merge conflict remains known but checks lookup fails")
	}

	var findings types.Findings
	if err := json.Unmarshal([]byte(outcome.Findings), &findings); err != nil {
		t.Fatalf("unmarshal findings: %v", err)
	}

	foundConflict := false
	for _, item := range findings.Items {
		if strings.Contains(strings.ToLower(item.Description), "merge conflict") {
			foundConflict = true
			break
		}
	}
	if !foundConflict {
		t.Fatalf("expected merge conflict finding, got %+v", findings.Items)
	}
}

func TestCIStep_WaitsForPendingChecksBeforeFixing(t *testing.T) {
	t.Parallel()
	upstream := t.TempDir()
	stepstest.GitCmd(t, upstream, "init", "--bare")

	dir := t.TempDir()
	stepstest.GitCmd(t, dir, "init")
	stepstest.GitCmd(t, dir, "config", "user.name", "test")
	stepstest.GitCmd(t, dir, "config", "user.email", "test@test.com")
	stepstest.GitCmd(t, dir, "checkout", "-b", "main")
	os.WriteFile(filepath.Join(dir, "init.txt"), []byte("init"), 0o644)
	stepstest.GitCmd(t, dir, "add", "-A")
	stepstest.GitCmd(t, dir, "commit", "-m", "initial")
	baseSHA := stepstest.GitCmd(t, dir, "rev-parse", "HEAD")
	stepstest.GitCmd(t, dir, "remote", "add", "origin", upstream)
	stepstest.GitCmd(t, dir, "push", "origin", "main")

	stepstest.GitCmd(t, dir, "checkout", "-b", "feature")
	os.WriteFile(filepath.Join(dir, "feature.txt"), []byte("feature"), 0o644)
	stepstest.GitCmd(t, dir, "add", "-A")
	stepstest.GitCmd(t, dir, "commit", "-m", "feature")
	headSHA := stepstest.GitCmd(t, dir, "rev-parse", "HEAD")
	stepstest.GitCmd(t, dir, "push", "origin", "feature")

	// Poll 1: build failing, test still pending -> should NOT fix yet
	// Poll 2: build failing, test also failing -> should fix now
	checksSequence := []string{
		`[{"name":"build","bucket":"fail"},{"name":"test","bucket":"pending"}]`,
		`[{"name":"build","bucket":"fail"},{"name":"test","bucket":"fail"}]`,
	}
	env := stepstest.FakeCIGHSequenceMergeable(t, "OPEN", checksSequence, "MERGEABLE")

	agentCalled := false
	ag := &stepstest.MockAgent{
		AgentName: "test",
		RunFn: func(ctx context.Context, opts agent.RunOpts) (*agent.Result, error) {
			agentCalled = true
			os.WriteFile(filepath.Join(opts.CWD, "fix.txt"), []byte("fixed"), 0o644)
			return &agent.Result{}, nil
		},
	}

	prURL := "https://github.com/test/repo/pull/42"
	sctx := stepstest.NewTestContext(t, ag, dir, baseSHA, headSHA, config.Commands{})
	sctx.Env = env
	sctx.Run.PRURL = &prURL
	sctx.Repo.UpstreamURL = upstream
	sctx.Run.Branch = "refs/heads/feature"
	sctx.Config.CITimeout = 30 * time.Second
	sctx.Config.AutoFix = config.AutoFix{CI: 3}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sctx.Ctx = ctx

	var logs []string
	sctx.Log = func(s string) { logs = append(logs, s) }

	pollCount := 0
	step := (&steps.CIStep{}).SetWaitForNextPoll(func(ctx context.Context, interval time.Duration) error {
		pollCount++
		if pollCount >= 3 {
			cancel()
			return ctx.Err()
		}
		return nil
	})
	_, err := stepstest.ExecuteWithAutoFix(t, step, sctx, 0)
	if err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected error: %v", err)
	}

	// Agent should have been called on poll 2 (after pending resolved), not poll 1
	if !agentCalled {
		t.Fatal("expected agent to be called after all checks completed")
	}

	// Should have logged about waiting for pending checks
	foundWaiting := false
	for _, l := range logs {
		if strings.Contains(l, "waiting for") && strings.Contains(l, "pending") {
			foundWaiting = true
			break
		}
	}
	if !foundWaiting {
		t.Fatalf("expected log about waiting for pending checks, got: %v", logs)
	}
}

func TestCIStep_GitHubObservedHeadOnReadErrorResetsTimeoutFailures(t *testing.T) {
	t.Parallel()
	for _, read := range []string{"commit-checks", "workflow-runs"} {
		for _, changedHead := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/changed=%v", read, changedHead), func(t *testing.T) {
				t.Parallel()
				dir, baseSHA, headSHA := stepstest.SetupGitRepo(t)
				env := stepstest.FakeCIGH(t, "OPEN", `[{"name":"old-head-failure","state":"FAILURE","bucket":"fail"},{"name":"slow-suite","state":"PENDING","bucket":"pending"}]`)
				sctx := stepstest.NewTestContext(t, &stepstest.MockAgent{AgentName: "test"}, dir, baseSHA, headSHA, config.Commands{})
				prURL := "https://github.com/test/repo/pull/42"
				sctx.Run.PRURL = &prURL
				sctx.Env = env
				sctx.Config.CITimeout = time.Minute
				now := time.Unix(1700000000, 0)
				waits := 0
				var logs []string
				sctx.Log = func(message string) { logs = append(logs, message) }
				step := (&steps.CIStep{}).SetNow(func() time.Time { return now }).SetBaseBranchTip(func(context.Context) (string, bool) { return "base-tip", true })
				step.SetWaitForNextPoll(func(context.Context, time.Duration) error {
					waits++
					switch waits {
					case 1:
						if changedHead {
							for i, entry := range sctx.Env {
								if strings.HasPrefix(entry, "FAKE_CLI_PR_HEAD_SHA=") {
									sctx.Env[i] = "FAKE_CLI_PR_HEAD_SHA=another-head"
								}
							}
						}
						if read == "commit-checks" {
							sctx.Env = append(sctx.Env, "FAKE_CLI_CHECKS_ERR=commit lookup failed")
						} else {
							sctx.Env = append(sctx.Env, "FAKE_CLI_WORKFLOW_RUNS=invalid-json")
						}
					case 2:
						now = now.Add(2 * time.Minute)
					default:
						return errors.New("monitor polled past timeout")
					}
					return nil
				})
				outcome, err := step.Execute(sctx)
				if err != nil {
					t.Fatal(err)
				}
				if outcome == nil || !outcome.NeedsApproval {
					t.Fatalf("outcome = %#v, want parked timeout", outcome)
				}
				if got := strings.Contains(outcome.Findings, "old-head-failure"); got == changedHead {
					t.Fatalf("timeout findings = %s, changed head = %v", outcome.Findings, changedHead)
				}
				errorLog := "warning: could not check CI:"
				if changedHead {
					errorLog = "waiting for the delivered commit"
				}
				if !strings.Contains(strings.Join(logs, "\n"), errorLog) {
					t.Fatalf("did not exercise check-read error: %v", logs)
				}
			})
		}
	}
}

func TestCIStep_GitHubHeadObservationAcrossLookupFailures(t *testing.T) {
	t.Parallel()
	for _, lateMovement := range []bool{false, true} {
		t.Run(fmt.Sprint(lateMovement), func(t *testing.T) {
			t.Parallel()
			dir, baseSHA, headSHA := stepstest.SetupGitRepo(t)
			env := stepstest.FakeCIGH(t, "OPEN", `[{"name":"remembered-failure","state":"FAILURE","bucket":"fail"},{"name":"slow","state":"PENDING","bucket":"pending"}]`)
			heads := []string{"head-B", "head-B", "ERROR"}
			if lateMovement {
				heads = []string{headSHA, headSHA, headSHA, "head-B"}
			}
			sequence, err := json.Marshal(heads)
			if err != nil {
				t.Fatal(err)
			}
			indexPath := filepath.Join(t.TempDir(), "head-index")
			env = append(env, "FAKE_CLI_PR_HEAD_SEQUENCE="+string(sequence), "FAKE_CLI_PR_HEAD_INDEX="+indexPath)
			sctx := stepstest.NewTestContext(t, &stepstest.MockAgent{AgentName: "test"}, dir, baseSHA, headSHA, config.Commands{})
			sctx.Env = env
			prURL := "https://github.com/test/repo/pull/42"
			sctx.Run.PRURL = &prURL
			sctx.Config.CITimeout = time.Minute
			now := time.Unix(1700000000, 0)
			waits := 0
			step := (&steps.CIStep{}).SetNow(func() time.Time { return now }).SetBaseBranchTip(func(context.Context) (string, bool) { return "base-tip", true })
			step.SetWaitForNextPoll(func(context.Context, time.Duration) error {
				waits++
				if waits == 2 {
					now = now.Add(2 * time.Minute)
				}
				if waits > 2 {
					return errors.New("polling past timeout")
				}
				return nil
			})
			outcome, err := step.Execute(sctx)
			if err != nil {
				t.Fatal(err)
			}
			if outcome == nil || !outcome.NeedsApproval {
				t.Fatalf("outcome = %#v, want timeout park", outcome)
			}
			findings, err := types.ParseFindingsJSON(outcome.Findings)
			if err != nil {
				t.Fatal(err)
			}
			remembered := false
			for _, finding := range findings.Items {
				if finding.Check == "remembered-failure" {
					remembered = true
				}
			}
			if remembered == lateMovement {
				t.Fatalf("timeout = %s, late movement = %v", outcome.Findings, lateMovement)
			}
			data, err := os.ReadFile(indexPath)
			if err != nil {
				t.Fatal(err)
			}
			wantLookups := "3"
			if lateMovement {
				wantLookups = "4"
			}
			if string(data) != wantLookups {
				t.Fatalf("head lookups = %s, want %s", data, wantLookups)
			}
		})
	}
}
