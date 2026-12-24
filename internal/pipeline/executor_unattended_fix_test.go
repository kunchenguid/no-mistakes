package pipeline

import (
	"context"
	"maps"
	"testing"
	"time"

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
