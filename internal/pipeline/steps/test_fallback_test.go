package steps

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

const (
	oracle     = `{"name":"grader","result":"pass","live":true,"evidence":"grader transcript","reason":""}`
	nativeGap  = `{"name":"native launch","result":"untested","live":false,"evidence":"","reason":"missing account"}`
	nativePass = `{"name":"native launch","result":"pass","live":true,"evidence":"launch transcript","reason":""}`
	question   = `{"severity":"warning","action":"ask-user","description":"Should native launch require consent?"}`
)

func fallbackReport(verdict, scenarios, items string) string {
	return `{"summary":"checks","tested":["check"],"testing_summary":"ran checks","artifacts":[],"findings":[` + items + `],"scenarios":[` + scenarios + `],"verdict":"` + verdict + `"}`
}

func testProvider(name, report string, err error) agent.Agent {
	return &mockAgent{name: name, runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
		if report == "" {
			return nil, err
		}
		return &agent.Result{Output: json.RawMessage(report)}, err
	}}
}

func rejectedTestProvider(report string) agent.Agent {
	return testProvider("primary", report, errors.New("primary exited: native check completion is unverified: agent exited with active owned children"))
}

// executeUntilTestParks runs the Test step through the executor and returns
// the findings of its gate, with the run still waiting there.
func executeUntilTestParks(t *testing.T, sctx *pipeline.StepContext, ag agent.Agent, dir string) (*pipeline.Executor, <-chan error, types.Findings) {
	t.Helper()
	// No deadline here: a parent deadline would replace the Test agent budget.
	ctx, cancel := context.WithCancel(context.Background())
	parked := make(chan string, 1)
	exec := pipeline.NewExecutor(sctx.DB, paths.WithRoot(t.TempDir()), sctx.Config, ag, []pipeline.Step{&TestStep{}}, func(e ipc.Event) {
		if e.Type == ipc.EventStepCompleted && e.Status != nil && *e.Status == string(types.StepStatusAwaitingApproval) && e.Findings != nil {
			select {
			case parked <- *e.Findings:
			default:
			}
		}
	})
	done := make(chan error, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		done <- exec.Execute(ctx, sctx.Run, sctx.Repo, dir)
	}()
	t.Cleanup(func() {
		cancel()
		<-finished
	})
	select {
	case err := <-done:
		t.Fatalf("Test finished without parking (err %v)", err)
	case raw := <-parked:
		f, err := types.ParseFindingsJSON(raw)
		if err != nil {
			t.Fatal(err)
		}
		return exec, done, f
	case <-time.After(30 * time.Second):
		t.Fatal("Test neither finished nor parked")
	}
	return nil, nil, types.Findings{}
}

func hasAskUserFinding(f types.Findings, parts ...string) bool {
	return slices.ContainsFunc(f.Items, func(item types.Finding) bool {
		return item.Action == types.ActionAskUser && !slices.ContainsFunc(parts, func(part string) bool {
			return !strings.Contains(item.Description, part)
		})
	})
}

func TestExecutor_TestFallbackPreservesUnresolvedEvidence(t *testing.T) {
	dir, base, head := setupGitRepo(t)
	gitCmd(t, dir, "checkout", "--detach", head)
	ag := agent.NewFallback([]agent.Agent{
		rejectedTestProvider(fallbackReport("inconclusive", oracle+","+nativeGap, question)),
		testProvider("replacement", fallbackReport("go", oracle, ""), nil),
	})
	sctx := newTestContextWithDBRecords(t, ag, dir, base, head, config.Commands{})
	sctx.Config.AutoFix.Test = 2
	exec, done, f := executeUntilTestParks(t, sctx, ag, dir)
	if f.Verdict != "inconclusive" || len(f.Scenarios) != 2 || f.Scenarios[1].Name != "native launch" || f.Scenarios[1].Result != "untested" || !strings.Contains(f.Scenarios[1].Reason, "missing account") {
		t.Fatalf("missing unresolved scenario: %+v", f)
	}
	if !hasAskUserFinding(f, "primary", "Should native launch require consent?") {
		t.Fatalf("missing attributed question: %+v", f.Items)
	}
	const reason = "accept missing native coverage for this run"
	if _, err := exec.RespondWithOverrides(types.StepTest, types.ActionApprove, nil, nil, nil, nil, reason); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	steps, err := sctx.DB.GetStepsByRun(sctx.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 || !strings.Contains(steps[0].TestOverrideReason(), reason) {
		t.Fatalf("expected recorded Test exception, got %+v", steps)
	}
}

func TestTestAnalyzerFallback(t *testing.T) {
	graded := fallbackReport("go", oracle, "")
	covered := fallbackReport("go", nativePass, "")
	missing := fallbackReport("go", nativeGap, "")
	inconclusive := fallbackReport("inconclusive", nativeGap, "")
	for _, tc := range []struct {
		name, first, next, want string
	}{
		{"no output", "", graded, "go"},
		{"unusable output", `{"verdict":"inconclusive"}`, graded, "go"},
		{"clean attempt cannot contribute passes", covered, graded, "go"},
		{"inconclusive alone", fallbackReport("inconclusive", nativePass, ""), graded, "inconclusive"},
		{"ask-user alone", fallbackReport("go", oracle, question), graded, "inconclusive"},
		{"untested repeated", missing, missing, "go"},
		{"inconclusive untested repeated", inconclusive, missing, "inconclusive"},
		{"named live evidence", inconclusive, covered, "go"},
		{"ambiguous evidence", inconclusive, fallbackReport("go", nativePass+","+nativeGap, ""), "inconclusive"},
		{"unrelated question remains", fallbackReport("inconclusive", nativeGap, question), covered, "inconclusive"},
		{"replacement no-go", inconclusive, fallbackReport("no-go", oracle, ""), "no-go"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ag := agent.NewFallback([]agent.Agent{rejectedTestProvider(tc.first), testProvider("replacement", tc.next, nil)})
			got, err := runTestAnalyzer(&pipeline.StepContext{Ctx: t.Context(), Agent: ag}, "gather evidence")
			if err != nil {
				t.Fatal(err)
			}
			if got.Verdict != tc.want {
				t.Fatalf("verdict = %s, want %s", got.Verdict, tc.want)
			}
			if tc.want == "go" {
				want, err := parseTestAnalyzerOutput(&agent.Result{Output: json.RawMessage(tc.next)})
				if err != nil || !slices.Equal(got.Scenarios, want.Scenarios) || len(got.Items) != 0 || len(got.Tested) != 1 {
					t.Fatalf("expected only replacement evidence, got %+v (err %v)", got, err)
				}
			} else if len(got.Items) == 0 || got.Items[0].Action != types.ActionAskUser || !strings.Contains(got.Items[0].Description, "primary") {
				t.Fatalf("missing attributed decision: %+v", got.Items)
			}
		})
	}
}

func TestTestAnalyzerSingleProviderUntestedDoesNotPark(t *testing.T) {
	ag := testProvider("only", fallbackReport("go", nativeGap, ""), nil)
	got, err := runTestAnalyzer(&pipeline.StepContext{Ctx: t.Context(), Agent: ag}, "gather evidence")
	if err != nil || got.Verdict != "go" || len(got.Items) != 0 || len(got.Scenarios) != 1 || got.Scenarios[0].Result != "untested" {
		t.Fatalf("single provider result = %+v, err %v", got, err)
	}
}

func TestTestAnalyzerFallbackAcrossCorrection(t *testing.T) {
	calls := 0
	first := &mockAgent{name: "primary", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
		calls++
		if calls == 1 {
			return &agent.Result{Output: json.RawMessage(fallbackReport("inconclusive", nativeGap, ""))}, errors.New("primary exited: unverified")
		}
		return &agent.Result{Output: json.RawMessage(fallbackReport("go", oracle, ""))}, nil
	}}
	ag := agent.NewFallback([]agent.Agent{first, testProvider("replacement", `{}`, nil)})
	got, err := runTestAnalyzer(&pipeline.StepContext{Ctx: t.Context(), Agent: ag, Log: func(string) {}}, "gather evidence")
	if err != nil || calls != 2 || got.Verdict != "inconclusive" || len(got.Scenarios) != 2 {
		t.Fatalf("correction lost the unresolved scenario: %+v, err %v", got, err)
	}
}

func TestExecutor_TestCrashRetryKeepsUnresolvedEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, first string
		wantCalls   int
	}{
		{"unresolved report is not replaced", fallbackReport("inconclusive", nativeGap, question), 1},
		{"clean report still retries", fallbackReport("go", oracle, ""), 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, base, head := setupGitRepo(t)
			calls := 0
			ag := &mockAgent{name: "primary", runFn: func(_ context.Context, opts agent.RunOpts) (*agent.Result, error) {
				calls++
				if calls == 1 {
					result, err := &agent.Result{Output: json.RawMessage(tc.first)}, processExitError{"primary exited: exit status 1"}
					// The native adapters report each attempt themselves.
					opts.OnAttempt(agent.Attempt{Agent: "primary", Result: result, Err: err})
					return result, err
				}
				return &agent.Result{Output: json.RawMessage(fallbackReport("go", oracle, ""))}, nil
			}}
			sctx := newTestContextWithDBRecords(t, ag, dir, base, head, config.Commands{})
			sctx.Config.AgentCrashRetries = 1
			exec := pipeline.NewExecutor(sctx.DB, paths.WithRoot(t.TempDir()), sctx.Config, ag, []pipeline.Step{&TestStep{}}, nil)
			err := exec.Execute(t.Context(), sctx.Run, sctx.Repo, dir)
			if calls != tc.wantCalls || (err != nil) != (tc.wantCalls == 1) {
				t.Fatalf("calls = %d, want %d (err %v)", calls, tc.wantCalls, err)
			}
		})
	}
}

func TestExecutor_TestFallbackTimeoutKeepsUnresolvedEvidence(t *testing.T) {
	dir, base, head := setupGitRepo(t)
	failure := `{"name":"native launch","result":"fail","live":true,"evidence":"launch crashed","reason":""}`
	ag := agent.NewFallback([]agent.Agent{
		rejectedTestProvider(fallbackReport("no-go", failure, question)),
		&mockAgent{name: "replacement", runFn: func(ctx context.Context, _ agent.RunOpts) (*agent.Result, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}},
	})
	sctx := newTestContextWithDBRecords(t, ag, dir, base, head, config.Commands{})
	sctx.Config.TestAgentTimeout = 500 * time.Millisecond
	_, _, f := executeUntilTestParks(t, sctx, ag, dir)
	if !hasAskUserFinding(f, "primary", "launch crashed") || !hasAskUserFinding(f, "primary", "Should native launch require consent?") {
		t.Fatalf("the cut hid the failed attempt: %+v", f.Items)
	}
	if len(f.Scenarios) != 1 || f.Scenarios[0].Name != "native launch" || f.Scenarios[0].Result != "untested" || f.Verdict != "inconclusive" {
		t.Fatalf("verdict %q, scenarios %+v", f.Verdict, f.Scenarios)
	}
	if cut := f.Items[0]; cut.ID != types.FindingIDTestAgentTimeout || strings.Contains(cut.Description, "not a code failure") {
		t.Fatalf("cut finding = %+v", cut)
	}
	if strings.Contains(f.TestingSummary, "no evidence was gathered") {
		t.Fatalf("testing summary = %q", f.TestingSummary)
	}
}

func TestTestAnalyzerFallbackKeepsReportWithContractSlip(t *testing.T) {
	slip := `{"name":"grader","result":"pass","live":false,"evidence":"","reason":""}`
	ag := agent.NewFallback([]agent.Agent{
		rejectedTestProvider(fallbackReport("inconclusive", slip+","+nativeGap, question)),
		testProvider("replacement", fallbackReport("go", oracle, ""), nil),
	})
	got, err := runTestAnalyzer(&pipeline.StepContext{Ctx: t.Context(), Agent: ag}, "gather evidence")
	if err != nil {
		t.Fatal(err)
	}
	if got.Verdict != "inconclusive" || !hasAskUserFinding(got, "primary", "Should native launch require consent?") {
		t.Fatalf("contract slip hid the question: %+v", got)
	}
	if len(got.Scenarios) != 2 || !got.Scenarios[0].Live || got.Scenarios[1].Name != "native launch" || got.Scenarios[1].Result != "untested" {
		t.Fatalf("scenarios = %+v", got.Scenarios)
	}
}

func TestTestAnalyzerFallbackListsOmittedUntestedWithoutParking(t *testing.T) {
	ag := agent.NewFallback([]agent.Agent{
		rejectedTestProvider(fallbackReport("go", oracle+","+nativeGap, "")),
		testProvider("replacement", fallbackReport("go", oracle, ""), nil),
	})
	got, err := runTestAnalyzer(&pipeline.StepContext{Ctx: t.Context(), Agent: ag}, "gather evidence")
	if err != nil || got.Verdict != "go" || len(got.Items) != 0 {
		t.Fatalf("an untested scenario parked: %+v, err %v", got, err)
	}
	if len(got.Scenarios) != 2 || got.Scenarios[1].Name != "native launch" || got.Scenarios[1].Result != "untested" || !strings.Contains(got.Scenarios[1].Reason, "missing account") {
		t.Fatalf("scenarios = %+v", got.Scenarios)
	}
}

func TestTestAnalyzerFallbackReportsRepeatedFindingOnce(t *testing.T) {
	defect := `{"severity":"error","action":"auto-fix","description":"launcher exits 1"}`
	for _, tc := range []struct {
		name          string
		first, second string
		next          string
		want          string
		wantActions   []string
	}{
		{"replacement repeats the defect", fallbackReport("no-go", oracle, defect), "", fallbackReport("no-go", oracle, defect), "no-go", []string{types.ActionAutoFix}},
		{"replacement disagrees on the verdict", fallbackReport("no-go", oracle, defect), "", fallbackReport("go", oracle, defect), "inconclusive", []string{types.ActionAutoFix, types.ActionAskUser}},
		{"replacement changes the action", fallbackReport("go", oracle, strings.Replace(defect, "auto-fix", "ask-user", 1)), "", fallbackReport("go", oracle, defect), "inconclusive", []string{types.ActionAutoFix, types.ActionAskUser}},
		{"two failed attempts ask the same", fallbackReport("inconclusive", nativeGap, ""), fallbackReport("inconclusive", nativeGap, ""), fallbackReport("go", oracle, ""), "inconclusive", []string{types.ActionAskUser}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agents := []agent.Agent{rejectedTestProvider(tc.first)}
			if tc.second != "" {
				agents = append(agents, testProvider("secondary", tc.second, errors.New("secondary exited: unverified")))
			}
			ag := agent.NewFallback(append(agents, testProvider("replacement", tc.next, nil)))
			got, err := runTestAnalyzer(&pipeline.StepContext{Ctx: t.Context(), Agent: ag}, "gather evidence")
			if err != nil {
				t.Fatal(err)
			}
			var actions []string
			for _, item := range got.Items {
				actions = append(actions, item.Action)
			}
			if got.Verdict != tc.want || !slices.Equal(actions, tc.wantActions) {
				t.Fatalf("verdict %q, items %+v", got.Verdict, got.Items)
			}
		})
	}
}

func TestTestAnalyzerFallbackDuplicateFailedNamesStayOpen(t *testing.T) {
	second := strings.Replace(nativeGap, "missing account", "missing display", 1)
	ag := agent.NewFallback([]agent.Agent{
		rejectedTestProvider(fallbackReport("inconclusive", nativeGap+","+second, "")),
		testProvider("replacement", fallbackReport("go", nativePass, ""), nil),
	})
	got, err := runTestAnalyzer(&pipeline.StepContext{Ctx: t.Context(), Agent: ag}, "gather evidence")
	if err != nil {
		t.Fatal(err)
	}
	if got.Verdict != "inconclusive" || !hasAskUserFinding(got, "missing account") || !hasAskUserFinding(got, "missing display") || len(got.Scenarios) != 3 {
		t.Fatalf("one pass cleared two checks: %+v", got)
	}
}
