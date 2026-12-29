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

func TestExecutor_TestFallbackPreservesUnresolvedEvidence(t *testing.T) {
	dir, base, head := setupGitRepo(t)
	gitCmd(t, dir, "checkout", "--detach", head)
	ag := agent.NewFallback([]agent.Agent{
		rejectedTestProvider(fallbackReport("inconclusive", oracle+","+nativeGap, question)),
		testProvider("replacement", fallbackReport("go", oracle, ""), nil),
	})
	sctx := newTestContextWithDBRecords(t, ag, dir, base, head, config.Commands{})
	sctx.Config.AutoFix.Test = 2
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	parked := make(chan string, 1)
	exec := pipeline.NewExecutor(sctx.DB, paths.WithRoot(t.TempDir()), sctx.Config, ag, []pipeline.Step{&TestStep{}}, func(e ipc.Event) {
		if e.Type == ipc.EventStepCompleted && e.Status != nil && *e.Status == string(types.StepStatusAwaitingApproval) && e.Findings != nil {
			parked <- *e.Findings
		}
	})
	done := make(chan error, 1)
	go func() { done <- exec.Execute(ctx, sctx.Run, sctx.Repo, dir) }()
	select {
	case err := <-done:
		t.Fatalf("Test finished without parking on the missing native scenario (err %v)", err)
	case raw := <-parked:
		f, err := types.ParseFindingsJSON(raw)
		if err != nil {
			t.Fatal(err)
		}
		if f.Verdict != "inconclusive" || len(f.Scenarios) != 2 || f.Scenarios[1].Name != "native launch" || f.Scenarios[1].Result != "untested" || !strings.Contains(f.Scenarios[1].Reason, "missing account") {
			t.Fatalf("missing unresolved scenario: %s", raw)
		}
		var attributed bool
		for _, item := range f.Items {
			if item.Action == types.ActionAskUser && strings.Contains(item.Description, "primary") && strings.Contains(item.Description, "Should native launch require consent?") {
				attributed = true
			}
		}
		if !attributed {
			t.Fatalf("missing attributed question: %s", raw)
		}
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
		{"untested omitted", missing, graded, "inconclusive"},
		{"untested repeated", missing, missing, "inconclusive"},
		{"named live evidence", inconclusive, covered, "go"},
		{"ambiguous evidence", inconclusive, fallbackReport("go", nativePass+","+nativeGap, ""), "inconclusive"},
		{"unrelated question remains", fallbackReport("inconclusive", nativeGap, question), covered, "inconclusive"},
		{"replacement no-go", missing, fallbackReport("no-go", oracle, ""), "no-go"},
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
