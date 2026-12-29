package steps

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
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

// legacyItems is a go report that lists its findings under the legacy key.
func legacyItems(findings, items string) string {
	return strings.Replace(fallbackReport("go", oracle, items), `"findings":`, findings+`"items":`, 1)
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
		{"legacy note needs no human", fallbackReport("go", oracle, `{"severity":"info","description":"uses the default port","requires_human_review":false}`), graded, "go"},
		{"legacy note needs a human", fallbackReport("go", oracle, `{"severity":"info","description":"uses the default port","requires_human_review":true}`), graded, "inconclusive"},
		{"untested repeated", missing, missing, "go"},
		{"inconclusive untested repeated", inconclusive, missing, "inconclusive"},
		{"named live evidence", inconclusive, covered, "go"},
		{"ambiguous evidence", inconclusive, fallbackReport("go", nativePass+","+nativeGap, ""), "inconclusive"},
		{"unrelated question remains", fallbackReport("inconclusive", nativeGap, question), covered, "inconclusive"},
		{"failed check omitted", fallbackReport("no-go", strings.Replace(nativeGap, `"untested"`, `"fail"`, 1), ""), graded, "inconclusive"},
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
	if err != nil || calls != 2 || got.Verdict != "inconclusive" || len(got.Scenarios) != 2 || !hasAskUserFinding(got, "primary attempt 1", "missing account") {
		t.Fatalf("correction lost the unresolved scenario: %+v, err %v", got, err)
	}
}

func TestExecutor_TestFallbackConfirmedFailureIsFixedWithoutAsking(t *testing.T) {
	dir, base, head := setupGitRepo(t)
	gitCmd(t, dir, "checkout", "--detach", head)
	failing := fallbackReport("no-go", `{"name":"checkout","result":"fail","live":true,"evidence":"500 error","reason":""}`, "")
	calls := 0
	ag := agent.NewFallback([]agent.Agent{
		&mockAgent{name: "primary", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
			calls++
			switch calls {
			case 1:
				return &agent.Result{Output: json.RawMessage(failing)}, errors.New("primary exited: native check completion is unverified: agent exited with active owned children")
			case 2: // the repair turn
				return &agent.Result{Output: json.RawMessage(`{"summary":"fix checkout"}`)}, os.WriteFile(filepath.Join(dir, "fix.txt"), []byte("fix"), 0o644)
			}
			pass := `{"name":"checkout","result":"pass","live":true,"evidence":"200 ok","reason":""}`
			return &agent.Result{Output: json.RawMessage(fallbackReport("go", pass, ""))}, nil
		}},
		testProvider("replacement", failing, nil),
	})
	sctx := newTestContextWithDBRecords(t, ag, dir, base, head, config.Commands{})
	sctx.Config.AutoFix.Test = 2
	exec := pipeline.NewExecutor(sctx.DB, paths.WithRoot(t.TempDir()), sctx.Config, ag, []pipeline.Step{&TestStep{}}, nil)
	// A parked gate waits for an answer, so a timeout here means it asked.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- exec.Execute(ctx, sctx.Run, sctx.Repo, dir) }()
	select {
	case err := <-done:
		if err != nil || calls != 3 {
			t.Fatalf("calls = %d, err %v", calls, err)
		}
	case <-time.After(30 * time.Second):
		cancel()
		<-done
		t.Fatal("the fixed run is still waiting at the Test gate")
	}
}

func TestExecutor_TestCrashRetryKeepsUnresolvedEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, first string
		wantCalls   int
	}{
		{"unresolved report is not replaced", fallbackReport("inconclusive", nativeGap, question), 1},
		{"clean report still retries", fallbackReport("go", oracle, ""), 2},
		{"untested scenario still retries", fallbackReport("go", oracle+","+nativeGap, ""), 2},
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
			logs := paths.WithRoot(t.TempDir())
			exec := pipeline.NewExecutor(sctx.DB, logs, sctx.Config, ag, []pipeline.Step{&TestStep{}}, nil)
			err := exec.Execute(t.Context(), sctx.Run, sctx.Repo, dir)
			if calls != tc.wantCalls || (err != nil) != (tc.wantCalls == 1) {
				t.Fatalf("calls = %d, want %d (err %v)", calls, tc.wantCalls, err)
			}
			log, err := os.ReadFile(filepath.Join(logs.RunLogDir(sctx.Run.ID), "test.log"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(tc.first, "native launch") && !strings.Contains(string(log), "not validated: native launch: Failed primary attempt 1") {
				t.Fatalf("step log lost the untested scenario:\n%s", log)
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
	const blank = `{"severity":"error","action":"auto-fix","description":" "}`
	unproven := strings.Replace(nativePass, `"live":true`, `"live":false`, 1)
	noEvidence := strings.Replace(nativePass, "launch transcript", " ", 1)
	const failed = `{"name":"native launch","result":"fail","live":true,"evidence":"launch crashed","reason":""}`
	for _, tc := range []struct {
		name, first  string
		wantQuestion string
		wantNative   bool
	}{
		{"blank description", fallbackReport("inconclusive", nativeGap, question+","+blank), "Should native launch require consent?", true},
		{"blank description is kept", fallbackReport("go", oracle, blank), "without a description", false},
		{"pass not driven live", fallbackReport("inconclusive", unproven+","+nativeGap, question), "Should native launch require consent?", true},
		{"only a pass not driven live", fallbackReport("inconclusive", unproven, ""), "native launch remains unverified", true},
		{"pass without evidence beside a cleared gap", fallbackReport("inconclusive", noEvidence+","+strings.Replace(nativeGap, "native launch", "grader", 1), ""), "native launch remains unverified", true},
		{"no findings key beside a failed check", `{"scenarios":[` + failed + `],"verdict":"no-go"}`, "launch crashed", true},
		{"null findings beside a failed check", `{"findings":null,"scenarios":[` + failed + `],"verdict":"no-go"}`, "launch crashed", true},
		{"null scenarios beside a question", `{"findings":[` + question + `],"scenarios":null,"verdict":"inconclusive"}`, "Should native launch require consent?", false},
		{"wrong-typed line", fallbackReport("inconclusive", nativeGap, strings.Replace(question, "{", `{"line":"12",`, 1)), "Should native launch require consent?", true},
		{"wrong-typed finding beside a question", fallbackReport("inconclusive", nativeGap, `"broken",`+question), "Should native launch require consent?", true},
		{"wrong-typed scenario field", fallbackReport("no-go", strings.Replace(failed, `"live":true`, `"live":"yes"`, 1), ""), "launch crashed", true},
		{"wrong-typed scenario beside a failed check", fallbackReport("no-go", `"broken",`+failed, ""), "launch crashed", true},
		{"legacy items without findings", legacyItems("", question), "Should native launch require consent?", false},
		{"legacy items beside empty findings", legacyItems(`"findings":[],`, question), "Should native launch require consent?", false},
		{"legacy items beside null findings", legacyItems(`"findings":null,`, question), "Should native launch require consent?", false},
		{"wrong-typed legacy item beside a question", legacyItems("", `"broken",`+question), "Should native launch require consent?", false},
		{"untested without a reason", fallbackReport("inconclusive", strings.Replace(nativeGap, "missing account", "", 1), ""), "no reason given", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ag := agent.NewFallback([]agent.Agent{rejectedTestProvider(tc.first), testProvider("replacement", fallbackReport("go", oracle, ""), nil)})
			got, err := runTestAnalyzer(&pipeline.StepContext{Ctx: t.Context(), Agent: ag}, "gather evidence")
			if err != nil {
				t.Fatal(err)
			}
			if got.Verdict != "inconclusive" || !hasAskUserFinding(got, "primary", tc.wantQuestion) {
				t.Fatalf("contract slip hid an open point: %+v", got)
			}
			native := slices.ContainsFunc(got.Scenarios, func(s types.TestScenario) bool {
				return s.Name == "native launch" && s.Result == "untested" && !s.Live
			})
			if native != tc.wantNative {
				t.Fatalf("scenarios = %+v", got.Scenarios)
			}
		})
	}
}

func TestTestAnalyzerFallbackListsOmittedUntestedWithoutParking(t *testing.T) {
	noDisplay := strings.Replace(nativeGap, "missing account", "missing display", 1)
	for _, tc := range []struct{ name, first, next string }{
		{"omitted", nativeGap + "," + noDisplay, oracle},
		{"one of two reasons repeated", nativeGap + "," + noDisplay, nativeGap},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ag := agent.NewFallback([]agent.Agent{
				rejectedTestProvider(fallbackReport("go", tc.first, "")),
				testProvider("replacement", fallbackReport("go", tc.next, ""), nil),
			})
			got, err := runTestAnalyzer(&pipeline.StepContext{Ctx: t.Context(), Agent: ag}, "gather evidence")
			if err != nil || got.Verdict != "go" || len(got.Items) != 0 {
				t.Fatalf("an untested scenario parked: %+v, err %v", got, err)
			}
			for _, reason := range []string{"missing account", "missing display"} {
				count := 0
				for _, s := range got.Scenarios {
					if s.Name == "native launch" && s.Result == "untested" && strings.Contains(s.Reason, reason) {
						count++
					}
				}
				if count != 1 {
					t.Fatalf("%q listed %d times: %+v", reason, count, got.Scenarios)
				}
			}
		})
	}
}

func TestTestAnalyzerFallbackReportsRepeatedFindingOnce(t *testing.T) {
	defect := `{"severity":"error","action":"auto-fix","description":"launcher exits 1"}`
	note := `{"severity":"info","action":"no-op","description":"uses the default port"}`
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
		{"unrelated question and a later verdict", fallbackReport("go", oracle, question), fallbackReport("no-go", oracle, ""), fallbackReport("go", oracle, ""), "inconclusive", []string{types.ActionAskUser, types.ActionAskUser}},
		{"two unexplained verdicts", fallbackReport("inconclusive", oracle, ""), fallbackReport("no-go", oracle, ""), fallbackReport("go", oracle, ""), "inconclusive", []string{types.ActionAskUser, types.ActionAskUser}},
		{"two failed attempts report one defect", fallbackReport("no-go", oracle, defect), fallbackReport("no-go", oracle, defect), fallbackReport("go", oracle, ""), "inconclusive", []string{types.ActionAskUser}},
		{"repeated note does not explain a no-go", fallbackReport("go", oracle, note), fallbackReport("no-go", oracle, note), fallbackReport("go", oracle, ""), "inconclusive", []string{types.ActionAskUser}},
		{"defect kept by the replacement does not explain a no-go", fallbackReport("go", oracle, defect), fallbackReport("no-go", oracle, defect), fallbackReport("go", oracle, defect), "inconclusive", []string{types.ActionAutoFix, types.ActionAskUser}},
		{"covered gap does not explain a no-go", fallbackReport("no-go", nativeGap, ""), "", fallbackReport("go", nativePass, ""), "inconclusive", []string{types.ActionAskUser}},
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

func TestTestAnalyzerFallbackKeepsDifferentFailureEvidence(t *testing.T) {
	failure := func(evidence string) string {
		return fallbackReport("no-go", `{"name":"checkout","result":"fail","live":true,"evidence":"`+evidence+`","reason":""}`, "")
	}
	ag := agent.NewFallback([]agent.Agent{
		rejectedTestProvider(failure("500 on empty cart")),
		testProvider("replacement", failure("403 on expired token"), nil),
	})
	got, err := runTestAnalyzer(&pipeline.StepContext{Ctx: t.Context(), Agent: ag}, "gather evidence")
	if err != nil {
		t.Fatal(err)
	}
	if got.Verdict != "no-go" || len(got.Items) != 0 || len(got.Scenarios) != 2 || !strings.Contains(got.Scenarios[1].Reason, "500 on empty cart") {
		t.Fatalf("the first failure's evidence is gone: %+v", got)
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

// Answering a budget cut re-runs validation without a repair turn, on a gate
// that already recorded checkout. When that turn is cut too, a rejected
// report may supersede an old pass, but never a confirmed failure.
func TestTestStep_FixRoundCutKeepsEarlierFailure(t *testing.T) {
	t.Parallel()
	gap := strings.Replace(nativeGap, "native launch", "checkout", 1)
	for _, tc := range []struct {
		name, result, verdict string
		want                  []string
	}{
		{"failure is kept", "fail", "no-go", []string{"fail", "untested"}},
		{"stale pass is superseded", "pass", "go", []string{"untested"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sctx := humanFixRoundTestContext(t, "", `[]`)
			sctx.PreviousFindings = `{"summary":"checked","findings":[{"id":"` + types.FindingIDTestAgentTimeout + `","severity":"warning","action":"ask-user","description":"cut"}],"scenarios":[{"name":"checkout","result":"` + tc.result + `","live":true,"evidence":"checkout.png","reason":""}],"verdict":"` + tc.verdict + `"}`
			sctx.Config.TestAgentTimeout = 500 * time.Millisecond
			sctx.Agent = agent.NewFallback([]agent.Agent{
				rejectedTestProvider(fallbackReport("go", gap, "")),
				&mockAgent{name: "replacement", runFn: func(ctx context.Context, _ agent.RunOpts) (*agent.Result, error) {
					<-ctx.Done()
					return nil, ctx.Err()
				}},
			})
			outcome, err := (&TestStep{}).Execute(sctx)
			if err != nil {
				t.Fatal(err)
			}
			f, err := types.ParseFindingsJSON(outcome.Findings)
			if err != nil {
				t.Fatal(err)
			}
			var results []string
			for _, s := range f.Scenarios {
				results = append(results, s.Result)
			}
			if !slices.Equal(results, tc.want) || f.Verdict != tc.verdict || (tc.result == "fail" && f.Scenarios[0].Evidence != "checkout.png") {
				t.Fatalf("verdict %q, scenarios %+v", f.Verdict, f.Scenarios)
			}
		})
	}
}
