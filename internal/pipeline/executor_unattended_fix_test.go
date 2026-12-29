package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

const dispatchGate = `{"findings":[{"id":"ci-1","severity":"error","description":"preview","action":"auto-fix","category":"ci-check","check":"preview"},{"id":"ci-2","severity":"error","description":"build","action":"auto-fix","category":"ci-check","check":"build"}]}`

// dispatchStep is a CI step that always observes two failing checks and
// refuses the named ones for a repair nobody chose.
type dispatchStep struct {
	withhold     func(resolve int) []string
	resolveErr   error
	resolved     *[][]string   // the selection each resolve was asked about
	fixed        *[][]string   // what each fix round was handed
	observations *atomic.Int32 // read while the executor still runs
	recordedAt   *[]int        // selections already recorded when each resolve ran
	chosen       *[][]string   // the recorded choice each resolve was shown
	headJudged   bool          // the resolver answers for the selected checks
	decided      *[]bool       // what each fix round was told about them
	goneChosen   []string      // recorded choices the resolver finds are gone
}

func newDispatchStep(withhold ...string) dispatchStep {
	return dispatchStep{
		withhold: func(int) []string { return withhold },
		resolved: new([][]string), fixed: new([][]string), observations: new(atomic.Int32),
		recordedAt: new([]int), decided: new([]bool), chosen: new([][]string),
	}
}

func (s dispatchStep) Name() types.StepName { return types.StepCI }

func (s dispatchStep) Execute(sctx *StepContext) (*StepOutcome, error) {
	if sctx.Fixing {
		*s.fixed = append(*s.fixed, findingIDsInPayloadOrder(sctx.PreviousFindings))
		*s.decided = append(*s.decided, sctx.RepairDecided)
		return &StepOutcome{NeedsApproval: true, Findings: dispatchGate}, nil
	}
	s.observations.Add(1)
	return &StepOutcome{NeedsApproval: true, AutoFixable: true, Findings: dispatchGate}, nil
}

func (s dispatchStep) ResolveDispatch(sctx *StepContext, selected, chosen string) (Withheld, error) {
	*s.resolved = append(*s.resolved, findingIDsInPayloadOrder(selected))
	*s.chosen = append(*s.chosen, findingIDsInPayloadOrder(chosen))
	if s.resolveErr != nil {
		return Withheld{}, s.resolveErr
	}
	rounds, err := sctx.DB.GetRoundsByStep(sctx.StepResultID)
	if err != nil {
		return Withheld{}, err
	}
	recorded := 0
	for _, round := range rounds {
		if round.SelectedFindingIDs != nil {
			recorded++
		}
	}
	*s.recordedAt = append(*s.recordedAt, recorded)
	withheld := Withheld{Decided: s.headJudged}
	if len(*s.resolved) == 1 {
		withheld.IDs = append(withheld.IDs, s.goneChosen...)
	}
	refused := s.withhold(len(*s.resolved))
	for _, id := range findingIDsInPayloadOrder(selected) {
		if slices.Contains(refused, id) {
			withheld.IDs = append(withheld.IDs, id)
		}
	}
	return withheld, nil
}

type dispatchRun struct {
	t    *testing.T
	exec *Executor
	db   *db.DB
	run  *db.Run
	done chan error
}

func startDispatchRun(t *testing.T, step dispatchStep, budget int) dispatchRun {
	t.Helper()
	database, p, run, repo := setupTest(t)
	cfg := &config.Config{AutoFix: config.AutoFix{CI: budget}}
	r := dispatchRun{t: t, exec: NewExecutor(database, p, cfg, nil, []Step{step}, nil), db: database, run: run, done: make(chan error, 1)}
	workDir := t.TempDir()
	go func() { r.done <- r.exec.Execute(context.Background(), run, repo, workDir) }()
	return r
}

// respond retries until a gate is parked, then returns what it answered.
func (r dispatchRun) respond(action types.ApprovalAction, ids []string, unattended bool) (RespondDispositions, error) {
	r.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if r.exec.AwaitingApproval() {
			return r.exec.RespondWithOverrides(types.StepCI, action, ids, nil, nil, nil, "", ResponseOptions{Unattended: unattended})
		}
		if time.Now().After(deadline) {
			r.t.Fatal("the step never parked")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (r dispatchRun) finish() {
	r.t.Helper()
	if _, err := r.respond(types.ActionAbort, nil, false); err != nil {
		r.t.Fatal(err)
	}
	waitDone(r.t, r.done)
}

// recorded returns each round's recorded selection, in round order, and the
// number of automatic attempts the run counted.
func (r dispatchRun) recorded() (selections [][]string, autoFixes int) {
	r.t.Helper()
	steps, err := r.db.GetStepsByRun(r.run.ID)
	if err != nil {
		r.t.Fatal(err)
	}
	rounds, err := r.db.GetRoundsByStep(steps[0].ID)
	if err != nil {
		r.t.Fatal(err)
	}
	for _, round := range rounds {
		if round.SelectedFindingIDs == nil {
			continue
		}
		var ids []string
		if err := json.Unmarshal([]byte(*round.SelectedFindingIDs), &ids); err != nil {
			r.t.Fatal(err)
		}
		if len(ids) > 0 {
			selections = append(selections, ids)
		}
	}
	stats, err := r.db.StepRoundStats(steps[0].ID)
	if err != nil {
		r.t.Fatal(err)
	}
	return selections, stats.AutoFixRounds
}

// Rule (issue #1794): dispatch is decided once, before a round is recorded or
// charged. The fixer gets the selection minus what the step refused, a person's
// selection is never put to the step, the record names exactly what was
// dispatched, and an empty dispatch runs no fixer and spends no attempt.
//
// Every subset the step can refuse of a two-finding selection, made by the
// automatic loop, by an unattended gate response and by a person.
func TestExecutor_DispatchIsDecidedOnce(t *testing.T) {
	both := []string{"ci-1", "ci-2"}
	for _, tc := range []struct {
		withheld   []string
		dispatched []string // for a selection nobody chose
	}{
		{nil, both},
		{[]string{"ci-1"}, []string{"ci-2"}},
		{[]string{"ci-2"}, []string{"ci-1"}},
		{both, nil},
	} {
		for _, by := range []string{"the automatic loop", "an unattended response", "a person"} {
			want := tc.dispatched
			if by == "a person" {
				want = both
			}
			t.Run(by+" refused "+jsonIDs(tc.withheld), func(t *testing.T) {
				step := newDispatchStep(tc.withheld...)
				budget := 0
				if by == "the automatic loop" {
					budget = 1
				}
				r := startDispatchRun(t, step, budget)
				if budget == 0 {
					dispositions, err := r.respond(types.ActionFix, both, by == "an unattended response")
					if err != nil {
						t.Fatal(err)
					}
					if !slices.Equal(dispositions.Fixed, want) || dispositions.NothingDispatched != (want == nil) {
						t.Fatalf("dispositions = %+v, want fixed %v", dispositions, want)
					}
				}
				r.finish()

				var rounds [][]string
				if want != nil {
					rounds = [][]string{want}
				}
				if !equalIDLists(*step.fixed, rounds) {
					t.Fatalf("fix rounds = %v, want %v", *step.fixed, rounds)
				}
				selections, autoFixes := r.recorded()
				if !equalIDLists(selections, rounds) {
					t.Fatalf("recorded selections = %v, want %v", selections, rounds)
				}
				wantAuto := 0
				if budget == 1 && want != nil {
					wantAuto = 1
				}
				if autoFixes != wantAuto {
					t.Fatalf("automatic attempts = %d, want %d", autoFixes, wantAuto)
				}
				// One judgement per request or automatic observation, each
				// before anything about it is recorded.
				resolves := 1
				switch {
				case by == "a person":
					resolves = 0
				case by == "the automatic loop" && want == nil:
					resolves = 2
				}
				if len(*step.resolved) != resolves || !slices.Equal(*step.recordedAt, make([]int, resolves)) {
					t.Fatalf("resolves = %v with %v selections already recorded, want %d with none", *step.resolved, *step.recordedAt, resolves)
				}
				// An empty dispatch observes again, once.
				observations := int32(1)
				if want == nil {
					observations = 2
				}
				if step.observations.Load() != observations {
					t.Fatalf("observations = %d, want %d", step.observations.Load(), observations)
				}
			})
		}
	}
}

// Intent (issue #1794): a repair withheld whole leaves the automatic attempt for
// the next required failure.
func TestExecutor_EmptyDispatchKeepsTheAttempt(t *testing.T) {
	step := newDispatchStep()
	step.withhold = func(resolve int) []string {
		if resolve == 1 {
			return []string{"ci-1", "ci-2"}
		}
		return nil
	}
	r := startDispatchRun(t, step, 1)
	r.finish()
	selections, autoFixes := r.recorded()
	want := [][]string{{"ci-1", "ci-2"}}
	if !equalIDLists(*step.fixed, want) || !equalIDLists(selections, want) || autoFixes != 1 {
		t.Fatalf("fix rounds = %v, recorded = %v, attempts = %d, want one of both", *step.fixed, selections, autoFixes)
	}
}

// Intent (issue #1794): the fresh observation gets no new idle clock for ever. A
// second empty unattended request in a row is refused and the gate stays.
func TestExecutor_SecondEmptyUnattendedFixIsRefused(t *testing.T) {
	step := newDispatchStep("ci-1", "ci-2")
	r := startDispatchRun(t, step, 0)
	if _, err := r.respond(types.ActionFix, []string{"ci-1", "ci-2"}, true); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for step.observations.Load() < 2 {
		if time.Now().After(deadline) {
			t.Fatal("the step never observed again")
		}
		time.Sleep(5 * time.Millisecond)
	}
	_, err := r.respond(types.ActionFix, []string{"ci-1", "ci-2"}, true)
	var refusal *RespondRefusal
	if !errors.As(err, &refusal) {
		t.Fatalf("err = %v, want a refusal that leaves the gate parked", err)
	}
	r.finish()
	if step.observations.Load() != 2 || len(*step.fixed) != 0 {
		t.Fatalf("observations = %d, fix rounds = %v, want 2 and none", step.observations.Load(), *step.fixed)
	}
}

// Intent (issue #1794): what may be repaired is unknown when the provider cannot
// be read, so nothing unattended is dispatched and a person can still choose.
func TestExecutor_UnreadableDispatchWaitsForAPerson(t *testing.T) {
	for _, budget := range []int{0, 1} {
		step := newDispatchStep()
		step.resolveErr = errors.New("provider unavailable")
		r := startDispatchRun(t, step, budget)
		if budget == 0 {
			var refusal *RespondRefusal
			if _, err := r.respond(types.ActionFix, []string{"ci-1", "ci-2"}, true); !errors.As(err, &refusal) {
				t.Fatalf("err = %v, want a refusal", err)
			}
		}
		if _, err := r.respond(types.ActionFix, []string{"ci-1", "ci-2"}, false); err != nil {
			t.Fatal(err)
		}
		r.finish()
		selections, autoFixes := r.recorded()
		want := [][]string{{"ci-1", "ci-2"}}
		if !equalIDLists(*step.fixed, want) || !equalIDLists(selections, want) || autoFixes != 0 {
			t.Fatalf("budget %d: fix rounds = %v, recorded = %v, attempts = %d, want only the person's", budget, *step.fixed, selections, autoFixes)
		}
	}
}

// parkedGate is a CI gate a stopped daemon left parked, with no decision yet.
func parkedGate(t *testing.T, gate string) (*db.DB, *paths.Paths, *db.Run, *db.Repo, *db.StepResult, *db.StepRound) {
	t.Helper()
	database, p, run, repo := setupTest(t)
	if err := database.UpdateRunStatus(run.ID, types.RunRunning); err != nil {
		t.Fatal(err)
	}
	stepResult, err := database.InsertStepResult(run.ID, types.StepCI)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.StartStep(stepResult.ID); err != nil {
		t.Fatal(err)
	}
	if err := database.SetStepFindings(stepResult.ID, gate); err != nil {
		t.Fatal(err)
	}
	round, err := database.InsertStepRound(stepResult.ID, 1, "initial", &gate, nil, 25)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateStepStatusWithDuration(stepResult.ID, types.StepStatusAwaitingApproval, 25); err != nil {
		t.Fatal(err)
	}
	if err := database.SetRunAwaitingAgent(run.ID); err != nil {
		t.Fatal(err)
	}
	run, err = database.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	return database, p, run, repo, stepResult, round
}

func resumeDispatchRun(t *testing.T, step dispatchStep, database *db.DB, p *paths.Paths, run *db.Run, repo *db.Repo) dispatchRun {
	t.Helper()
	r := dispatchRun{t: t, exec: NewExecutor(database, p, &config.Config{}, nil, []Step{step}, nil), db: database, run: run, done: make(chan error, 1)}
	workDir := t.TempDir()
	go func() { r.done <- r.exec.Resume(context.Background(), run, repo, workDir) }()
	return r
}

// decision returns the first round's recorded selection and which recorded
// findings are marked withheld.
func decision(t *testing.T, database *db.DB, stepResultID string) (selected, withheld []string) {
	t.Helper()
	rounds, err := database.GetRoundsByStep(stepResultID)
	if err != nil {
		t.Fatal(err)
	}
	if rounds[0].SelectedFindingIDs != nil {
		selected = findingIDsFromSelectionJSON(*rounds[0].SelectedFindingIDs)
	}
	if rounds[0].UserFindingsJSON != nil {
		recorded, err := types.ParseFindingsJSON(*rounds[0].UserFindingsJSON)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range recorded.Items {
			if item.Withheld {
				withheld = append(withheld, item.ID)
			}
		}
	}
	return selected, withheld
}

// Intent (issue #1794): at a gate recovered after a daemon stop, a person's
// recorded choice is checked in the same read but not against the list, a
// recorded unattended request is judged again like a new one, and the reply
// names only what the repair is handed.
func TestExecutor_RecoveredGateDecidesOnlyTheNewSelection(t *testing.T) {
	both := []string{"ci-1", "ci-2"}
	for _, tc := range []struct {
		name         string
		earlier      types.ResponseOrigin // who selected ci-1 before the stop
		respond      []string
		refused      []string // what the list keeps from an unattended repair
		gone         bool     // the one read finds ci-1 no longer failing
		resolved     [][]string
		chosen       [][]string
		reply        []string // nil means nothing was dispatched
		selected     []string // the record of the recovered round
		withheld     []string
		decided      []bool
		observations int32
	}{
		{name: "a person's choice stands when repeated", earlier: types.ResponseOriginInteractive, respond: both, refused: both, resolved: [][]string{{"ci-2"}}, chosen: [][]string{{"ci-1"}}, reply: []string{"ci-1"}, selected: []string{"ci-1"}, withheld: []string{"ci-2"}, decided: []bool{true}},
		{name: "a person's choice stands when omitted", earlier: types.ResponseOriginInteractive, respond: []string{"ci-2"}, refused: both, resolved: [][]string{{"ci-2"}}, chosen: [][]string{{"ci-1"}}, reply: []string{"ci-1"}, selected: []string{"ci-1"}, withheld: []string{"ci-2"}, decided: []bool{true}},
		{name: "a gone choice beside a required repair", earlier: types.ResponseOriginInteractive, respond: both, gone: true, resolved: [][]string{{"ci-2"}}, chosen: [][]string{{"ci-1"}}, reply: []string{"ci-2"}, selected: both, withheld: []string{"ci-1"}, decided: []bool{true}},
		{name: "a gone choice and nothing else to repair", earlier: types.ResponseOriginInteractive, respond: both, refused: both, gone: true, resolved: [][]string{{"ci-2"}}, chosen: [][]string{{"ci-1"}}, selected: []string{"ci-1"}, observations: 1},
		{name: "a repeat of only a gone choice", earlier: types.ResponseOriginInteractive, respond: []string{"ci-1"}, gone: true, resolved: [][]string{{}}, chosen: [][]string{{"ci-1"}}, selected: []string{"ci-1"}, observations: 1},
		{name: "an unattended request is judged again", earlier: types.ResponseOriginAutoYes, respond: both, refused: []string{"ci-1"}, resolved: [][]string{both}, chosen: [][]string{{}}, reply: []string{"ci-2"}, selected: []string{"ci-2"}, withheld: []string{"ci-1"}, decided: []bool{true}},
		{name: "an unattended request repeated alone is judged again", earlier: types.ResponseOriginAutoYes, respond: []string{"ci-1"}, refused: []string{"ci-1"}, resolved: [][]string{{"ci-1"}}, chosen: [][]string{{}}, selected: []string{"ci-1"}, observations: 1},
		{name: "an empty request observes again", respond: both, refused: both, resolved: [][]string{both}, chosen: [][]string{{}}, observations: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, p, run, repo, stepResult, round := parkedGate(t, dispatchGate)
			if tc.earlier != "" {
				selected, chosen := `["ci-1"]`, filterFindingsJSON(dispatchGate, []string{"ci-1"})
				if err := database.SetStepRoundUserDecision(round.ID, &selected, db.RoundSelectionSourceUser, &chosen, tc.earlier); err != nil {
					t.Fatal(err)
				}
			}
			step := newDispatchStep()
			step.withhold = func(resolve int) []string {
				if resolve == 1 {
					return tc.refused
				}
				return nil
			}
			step.headJudged = true
			if tc.gone {
				step.goneChosen = []string{"ci-1"}
			}
			r := resumeDispatchRun(t, step, database, p, run, repo)
			dispositions, err := r.respond(types.ActionFix, tc.respond, true)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(dispositions.Fixed, tc.reply) || dispositions.NothingDispatched != (tc.reply == nil) {
				t.Fatalf("reply = %+v, want fixed %v", dispositions, tc.reply)
			}
			// An empty dispatch leaves the client its one repair: the next gate
			// takes it and the repair runs.
			want := [][]string{tc.reply}
			if tc.reply == nil {
				next, err := r.respond(types.ActionFix, both, true)
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(next.Fixed, both) {
					t.Fatalf("next reply = %+v, want both fixed", next)
				}
				want = [][]string{both}
				tc.resolved, tc.chosen = append(tc.resolved, both), append(tc.chosen, []string{})
			}
			r.finish()
			if !equalIDLists(*step.resolved, tc.resolved) || !equalIDLists(*step.chosen, tc.chosen) {
				t.Fatalf("resolver judged %v shown %v, want %v shown %v", *step.resolved, *step.chosen, tc.resolved, tc.chosen)
			}
			if !equalIDLists(*step.fixed, want) || step.observations.Load() != tc.observations {
				t.Fatalf("fixed %v, observations %d; want %v, %d", *step.fixed, step.observations.Load(), want, tc.observations)
			}
			selected, withheld := decision(t, database, stepResult.ID)
			if !slices.Equal(selected, tc.selected) || !slices.Equal(withheld, tc.withheld) {
				t.Fatalf("recorded selection %v, withheld %v; want %v, %v", selected, withheld, tc.selected, tc.withheld)
			}
			if tc.decided != nil && !slices.Equal(*step.decided, tc.decided) {
				t.Fatalf("repair told %v that its checks were judged, want %v", *step.decided, tc.decided)
			}
		})
	}
}

// Intent (issue #1794): an unattended request the daemon accepted and then did
// not dispatch is still unattended after the stop, whether --yes or the TUI's
// auto-approve sent it.
func TestExecutor_AcceptedUnattendedRequestIsNobodysChoiceAfterAStop(t *testing.T) {
	for _, origin := range []types.ResponseOrigin{types.ResponseOriginAutoYes, types.ResponseOriginInteractive} {
		t.Run(string(origin), func(t *testing.T) {
			database, p, run, repo, stepResult, round := parkedGate(t, dispatchGate)
			// The first daemon accepts the response and stops before reading it.
			stopping := NewExecutor(database, p, &config.Config{CI: config.CI{ReportOnlyChecks: []string{"preview"}}}, nil, nil, nil)
			stopping.waiting, stopping.waitingStep, stopping.waitingFindings = true, types.StepCI, dispatchGate
			stopping.waitingStepResultID, stopping.waitingRoundID = stepResult.ID, round.ID
			stopping.waitingDispatch = stopping.dispatchResolver(newDispatchStep(), &StepContext{Ctx: context.Background(), DB: database, StepResultID: stepResult.ID})
			if _, err := stopping.RespondWithOverrides(types.StepCI, types.ActionFix, []string{"ci-1"}, []string{"ci-2"}, nil, nil, "", ResponseOptions{Origin: origin, Unattended: true}); err != nil {
				t.Fatal(err)
			}

			step := newDispatchStep("ci-1")
			r := resumeDispatchRun(t, step, database, p, run, repo)
			dispositions, err := r.respond(types.ActionFix, []string{"ci-1", "ci-2"}, true)
			if err != nil {
				t.Fatal(err)
			}
			r.finish()
			want := [][]string{{"ci-2"}}
			if !slices.Equal(dispositions.Fixed, want[0]) || !equalIDLists(*step.fixed, want) || !equalIDLists(*step.resolved, [][]string{{"ci-1", "ci-2"}}) {
				t.Fatalf("reply %+v, fixed %v, judged %v; want both judged and only ci-2 repaired", dispositions, *step.fixed, *step.resolved)
			}
		})
	}
}

// Intent (issue #1794): an unattended request leaves a check already reported
// as optional open. It is not recorded or replied as a person's decline.
func TestExecutor_UnattendedRequestDeclinesNoReportOnlyCheck(t *testing.T) {
	gate := `{"findings":[{"id":"ci-1","severity":"warning","description":"preview","action":"ask-user","category":"ci-report-only","check":"preview"},{"id":"ci-2","severity":"error","description":"build","action":"auto-fix","category":"ci-check","check":"build"}]}`
	for _, unattended := range []bool{true, false} {
		database, p, run, repo, stepResult, round := parkedGate(t, gate)
		step := newDispatchStep()
		r := resumeDispatchRun(t, step, database, p, run, repo)
		for !r.exec.AwaitingApproval() {
			time.Sleep(5 * time.Millisecond)
		}
		dispositions, err := r.exec.RespondWithOverrides(types.StepCI, types.ActionFix, []string{"ci-2"}, []string{"ci-1"}, nil, nil, "", ResponseOptions{Unattended: unattended})
		if err != nil {
			t.Fatal(err)
		}
		r.finish()
		rounds, err := database.GetRoundsByStep(stepResult.ID)
		if err != nil {
			t.Fatal(err)
		}
		if rounds[0].ID != round.ID {
			t.Fatalf("first round = %s, want the parked one", rounds[0].ID)
		}
		_, withheld := decision(t, database, stepResult.ID)
		// The next gate lets a response omit only what a person decided.
		decided := earlierUserDecisionIDs(rounds[:1], gate)["ci-1"]
		if unattended {
			if len(dispositions.Ignored) != 0 || !slices.Equal(dispositions.Kept, []string{"ci-1"}) || !slices.Equal(withheld, []string{"ci-1"}) || decided {
				t.Fatalf("reply %+v, withheld %v, decided %v; want ci-1 kept open", dispositions, withheld, decided)
			}
		} else if !slices.Equal(dispositions.Ignored, []string{"ci-1"}) || len(withheld) != 0 || !decided {
			t.Fatalf("reply %+v, withheld %v, decided %v; want a person's decline", dispositions, withheld, decided)
		}
	}
}

// Intent (issue #1794): a finding dispatch keeps back stays open. It is recorded
// as withheld, and no later gate takes it for a person's decline.
func TestExecutor_WithheldFindingIsNobodysDecision(t *testing.T) {
	step := newDispatchStep("ci-1")
	r := startDispatchRun(t, step, 0)
	dispositions, err := r.respond(types.ActionFix, []string{"ci-1", "ci-2"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(dispositions.Ignored, "ci-1") {
		t.Fatalf("dispositions = %+v, want ci-1 not ignored", dispositions)
	}
	r.finish()
	steps, err := r.db.GetStepsByRun(r.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	rounds, err := r.db.GetRoundsByStep(steps[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if rounds[0].UserFindingsJSON == nil {
		t.Fatal("the response recorded no payload")
	}
	recorded, err := types.ParseFindingsJSON(*rounds[0].UserFindingsJSON)
	if err != nil {
		t.Fatal(err)
	}
	withheld := map[string]bool{}
	for _, item := range recorded.Items {
		withheld[item.ID] = item.Withheld
	}
	if !withheld["ci-1"] || withheld["ci-2"] {
		t.Fatalf("recorded payload = %+v, want only ci-1 marked withheld", recorded.Items)
	}
	// The abort that ends this run is a person's decision, on its own round.
	decided := earlierUserDecisionIDs(rounds[:1], dispatchGate)
	if decided["ci-1"] || !decided["ci-2"] {
		t.Fatalf("decided by a person = %v, want only ci-2", decided)
	}
}

// Intent (issue #1794): one read decides every check a repair names. A finding
// a person added, now or before a daemon stop, can name a check too, and one the
// read finds gone stays in the record and out of the repair.
func TestExecutor_AddedCheckFindingIsReadBeforeTheRepair(t *testing.T) {
	const added = `{"id":"user-1","severity":"error","description":"staging too","action":"auto-fix","category":"ci-check","check":"staging","source":"user"}`
	for _, recorded := range []bool{true, false} {
		for _, gone := range []bool{true, false} {
			t.Run(fmt.Sprintf("recorded=%t gone=%t", recorded, gone), func(t *testing.T) {
				database, p, run, repo, stepResult, round := parkedGate(t, dispatchGate)
				findings, err := types.ParseFindingsJSON(`{"findings":[` + added + `]}`)
				if err != nil {
					t.Fatal(err)
				}
				var additions []types.Finding
				if recorded {
					selected, payload := `["user-1"]`, `{"findings":[`+added+`]}`
					if err := database.SetStepRoundUserDecision(round.ID, &selected, db.RoundSelectionSourceUser, &payload, types.ResponseOriginInteractive); err != nil {
						t.Fatal(err)
					}
				} else {
					additions = findings.Items
				}
				step := newDispatchStep()
				step.headJudged = true
				want := []string{"ci-2", "user-1"}
				var wantWithheld []string
				if gone {
					step.goneChosen = []string{"user-1"}
					want, wantWithheld = []string{"ci-2"}, []string{"user-1"}
				}
				r := resumeDispatchRun(t, step, database, p, run, repo)
				for !r.exec.AwaitingApproval() {
					time.Sleep(5 * time.Millisecond)
				}
				dispositions, err := r.exec.RespondWithOverrides(types.StepCI, types.ActionFix, []string{"ci-2"}, []string{"ci-1"}, nil, additions, "", ResponseOptions{Unattended: true})
				if err != nil {
					t.Fatal(err)
				}
				r.finish()
				if !equalIDLists(*step.chosen, [][]string{{"user-1"}}) {
					t.Fatalf("resolver was shown %v, want the addition", *step.chosen)
				}
				if !equalIDLists(*step.fixed, [][]string{want}) || !slices.Equal(dispositions.Fixed, want) {
					t.Fatalf("fixed %v, reply %+v; want %v", *step.fixed, dispositions, want)
				}
				selected, withheld := decision(t, database, stepResult.ID)
				if !slices.Contains(selected, "user-1") || !slices.Equal(withheld, wantWithheld) {
					t.Fatalf("recorded selection %v, withheld %v; want user-1 recorded and withheld %v", selected, withheld, wantWithheld)
				}
			})
		}
	}
}

func equalIDLists(a, b [][]string) bool {
	return slices.EqualFunc(a, b, func(x, y []string) bool { return slices.Equal(x, y) })
}

func jsonIDs(ids []string) string {
	encoded, _ := json.Marshal(ids)
	return string(encoded)
}
