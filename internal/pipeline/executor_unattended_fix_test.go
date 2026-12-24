package pipeline

import (
	"context"
	"maps"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

type unattendedRecordingStep struct{ seen chan map[string]bool }

func (s unattendedRecordingStep) Name() types.StepName { return types.StepCI }

func (s unattendedRecordingStep) Execute(sctx *StepContext) (*StepOutcome, error) {
	if sctx.Fixing {
		findings, err := types.ParseFindingsJSON(sctx.PreviousFindings)
		if err != nil {
			return nil, err
		}
		chosen := make(map[string]bool)
		for _, item := range findings.Items {
			chosen[item.ID] = item.PersonChose
		}
		s.seen <- chosen
	}
	return &StepOutcome{}, nil
}

// Intent (issue #1794): a fix round resumed from a parked gate still knows which
// of its findings a person chose, so only the others stay subject to
// ci.report_only_checks. A later response never relabels an earlier choice.
func TestExecutor_RecoveredFixRoundCarriesWhoChoseIt(t *testing.T) {
	const findings = `{"findings":[{"id":"ci-1","severity":"error","description":"build","action":"auto-fix","category":"ci-check","check":"build"},{"id":"ci-2","severity":"error","description":"test","action":"auto-fix","category":"ci-check","check":"test"}]}`
	for _, tc := range []struct {
		name       string
		earlier    string // the selection the parked round already recorded
		unattended bool
		want       map[string]bool
	}{
		{name: "a person answers", want: map[string]bool{"ci-2": true}},
		{name: "nobody answers", unattended: true, want: map[string]bool{"ci-2": false}},
		{
			name:       "a person's earlier choice survives an unattended answer",
			earlier:    `{"findings":[{"id":"ci-1","severity":"error","description":"build","action":"auto-fix","category":"ci-check","check":"build","person_chose":true}]}`,
			unattended: true,
			want:       map[string]bool{"ci-1": true, "ci-2": false},
		},
		{
			name:    "an earlier unattended choice stays unattended when a person answers",
			earlier: `{"findings":[{"id":"ci-1","severity":"error","description":"build","action":"auto-fix","category":"ci-check","check":"build"}]}`,
			want:    map[string]bool{"ci-1": false, "ci-2": true},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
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
			if err := database.SetStepFindings(stepResult.ID, findings); err != nil {
				t.Fatal(err)
			}
			parked := findings
			round, err := database.InsertStepRound(stepResult.ID, 1, "initial", &parked, nil, 25)
			if err != nil {
				t.Fatal(err)
			}
			if tc.earlier != "" {
				selected := `["ci-1"]`
				if err := database.SetStepRoundUserDecision(round.ID, &selected, db.RoundSelectionSourceUser, &tc.earlier); err != nil {
					t.Fatal(err)
				}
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

			step := unattendedRecordingStep{seen: make(chan map[string]bool, 1)}
			exec := NewExecutor(database, p, nil, nil, []Step{step}, nil)
			done := make(chan error, 1)
			go func() { done <- exec.Resume(context.Background(), run, repo, t.TempDir()) }()
			// An earlier selection is already decided, so only an undecided
			// finding can be declined.
			ignore := []string{"ci-1"}
			if tc.earlier != "" {
				ignore = nil
			}
			deadline := time.Now().Add(5 * time.Second)
			for {
				_, err := exec.RespondWithOverrides(types.StepCI, types.ActionFix, []string{"ci-2"}, ignore, nil, nil, "", ResponseOptions{Unattended: tc.unattended})
				if err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("recovered gate never accepted the fix: %v", err)
				}
				time.Sleep(10 * time.Millisecond)
			}
			if err := waitDone(t, done); err != nil {
				t.Fatalf("resume: %v", err)
			}
			if got := <-step.seen; !maps.Equal(got, tc.want) {
				t.Fatalf("person-chosen marks = %v, want %v", got, tc.want)
			}
		})
	}
}

// withholdingStep is a CI step whose first repair withholds some of what the
// executor selected, the way a fresh report-only answer does, and then observes
// another required failure.
type withholdingStep struct {
	database *db.DB
	withheld []string
	fixes    *int
}

func (s withholdingStep) Name() types.StepName { return types.StepCI }

func (s withholdingStep) Execute(sctx *StepContext) (*StepOutcome, error) {
	if sctx.Fixing {
		*s.fixes++
		if *s.fixes == 1 && s.withheld != nil {
			rounds, err := s.database.GetRoundsByStep(sctx.StepResultID)
			if err != nil {
				return nil, err
			}
			if err := s.database.SetStepRoundWithheldFindings(rounds[len(rounds)-1].ID, s.withheld); err != nil {
				return nil, err
			}
		}
	}
	return &StepOutcome{NeedsApproval: true, AutoFixable: true, Findings: `{"findings":[{"id":"ci-1","severity":"error","description":"preview","action":"auto-fix","category":"ci-check","check":"preview"},{"id":"ci-2","severity":"error","description":"build","action":"auto-fix","category":"ci-check","check":"build"}]}`}, nil
}

func reportOnlyBudgetConfig() *config.Config {
	return &config.Config{AutoFix: config.AutoFix{CI: 1}, CI: config.CI{ReportOnlyChecks: []string{"preview"}}}
}

// Intent (issue #1794): a listed optional check spends none of auto_fix.ci. A
// repair that withheld everything it selected leaves the attempt for a later
// required failure; a repair that sent anything to the fixer spent it.
func TestExecutor_WhollyWithheldRepairSpendsNoAttempt(t *testing.T) {
	for _, tc := range []struct {
		name     string
		withheld []string
		fixes    int
	}{
		{name: "the whole selection", withheld: []string{"ci-1", "ci-2"}, fixes: 2},
		{name: "part of the selection", withheld: []string{"ci-1"}, fixes: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, p, run, repo := setupTest(t)
			fixes := 0
			step := withholdingStep{database: database, withheld: tc.withheld, fixes: &fixes}
			exec := NewExecutor(database, p, reportOnlyBudgetConfig(), nil, []Step{step}, nil)
			done := make(chan error, 1)
			go func() { done <- exec.Execute(context.Background(), run, repo, t.TempDir()) }()
			deadline := time.Now().Add(5 * time.Second)
			for {
				if err := exec.Respond(types.StepCI, types.ActionAbort, nil); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the step never parked")
				}
				time.Sleep(10 * time.Millisecond)
			}
			waitDone(t, done)
			if fixes != tc.fixes {
				t.Fatalf("fix rounds = %d, want %d", fixes, tc.fixes)
			}
			results, err := database.GetStepsByRun(run.ID)
			if err != nil {
				t.Fatal(err)
			}
			stats, err := database.StepRoundStats(results[0].ID)
			if err != nil {
				t.Fatal(err)
			}
			if stats.AutoFixRounds != 1 {
				t.Fatalf("attempts counted = %d, want the one that reached the fixer", stats.AutoFixRounds)
			}
			recovered, err := exec.durableExecutionState(results[0].ID)
			if err != nil {
				t.Fatal(err)
			}
			if recovered.autoFixAttempts != 1 {
				t.Fatalf("recovered attempts = %d, want 1", recovered.autoFixAttempts)
			}
		})
	}
}

// Intent (issue #1794): a gate recovered after a daemon stop counts the same
// attempts as the run that parked it.
func TestExecutor_RecoveredGateDoesNotChargeAWithheldRepair(t *testing.T) {
	const findings = `{"findings":[{"id":"ci-1","severity":"error","description":"preview","action":"auto-fix","category":"ci-check","check":"preview"},{"id":"ci-2","severity":"error","description":"build","action":"auto-fix","category":"ci-check","check":"build"}]}`
	for _, tc := range []struct {
		name     string
		withheld []string
		fixes    int
	}{
		{name: "the whole selection", withheld: []string{"ci-1", "ci-2"}, fixes: 2},
		{name: "part of the selection", withheld: []string{"ci-1"}, fixes: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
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
			if err := database.SetStepFindings(stepResult.ID, findings); err != nil {
				t.Fatal(err)
			}
			observed := findings
			selecting, err := database.InsertStepRound(stepResult.ID, 1, "initial", &observed, nil, 25)
			if err != nil {
				t.Fatal(err)
			}
			selected := `["ci-1","ci-2"]`
			if err := database.SetStepRoundSelection(selecting.ID, &selected, db.RoundSelectionSourceAutoFix); err != nil {
				t.Fatal(err)
			}
			if err := database.SetStepRoundWithheldFindings(selecting.ID, tc.withheld); err != nil {
				t.Fatal(err)
			}
			if _, err := database.InsertStepRound(stepResult.ID, 2, "auto_fix", &observed, nil, 25); err != nil {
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

			fixes := 0
			exec := NewExecutor(database, p, reportOnlyBudgetConfig(), nil, []Step{withholdingStep{database: database, fixes: &fixes}}, nil)
			done := make(chan error, 1)
			go func() { done <- exec.Resume(context.Background(), run, repo, t.TempDir()) }()
			respond := func(action types.ApprovalAction, ids []string) {
				deadline := time.Now().Add(5 * time.Second)
				for {
					err := exec.Respond(types.StepCI, action, ids)
					if err == nil {
						return
					}
					if time.Now().After(deadline) {
						t.Fatalf("the gate never accepted %s: %v", action, err)
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			respond(types.ActionFix, []string{"ci-1", "ci-2"})
			respond(types.ActionAbort, nil)
			waitDone(t, done)
			if fixes != tc.fixes {
				t.Fatalf("fix rounds after recovery = %d, want %d", fixes, tc.fixes)
			}
		})
	}
}
