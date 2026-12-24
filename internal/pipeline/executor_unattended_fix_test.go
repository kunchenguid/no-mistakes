package pipeline

import (
	"context"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/types"
)

type unattendedRecordingStep struct{ seen chan bool }

func (s unattendedRecordingStep) Name() types.StepName { return types.StepCI }

func (s unattendedRecordingStep) Execute(sctx *StepContext) (*StepOutcome, error) {
	if sctx.Fixing {
		s.seen <- sctx.UnattendedFix
	}
	return &StepOutcome{}, nil
}

// Intent (issue #1794): a fix round resumed from a parked gate still knows
// whether a person chose its findings, so an unattended one can drop a check
// that has since become report-only.
func TestExecutor_RecoveredFixRoundCarriesWhoChoseIt(t *testing.T) {
	const findings = `{"findings":[{"id":"ci-1","severity":"error","description":"build","action":"auto-fix","category":"ci-check","check":"build"}]}`
	for _, tc := range []struct {
		origin     types.ResponseOrigin
		unattended bool
	}{
		{types.ResponseOriginAutoYes, true},
		{types.ResponseOriginInteractive, false},
	} {
		t.Run(string(tc.origin), func(t *testing.T) {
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
			if _, err := database.InsertStepRound(stepResult.ID, 1, "initial", &parked, nil, 25); err != nil {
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

			step := unattendedRecordingStep{seen: make(chan bool, 1)}
			exec := NewExecutor(database, p, nil, nil, []Step{step}, nil)
			done := make(chan error, 1)
			go func() { done <- exec.Resume(context.Background(), run, repo, t.TempDir()) }()
			deadline := time.Now().Add(5 * time.Second)
			for {
				if _, err := exec.RespondWithOverrides(types.StepCI, types.ActionFix, []string{"ci-1"}, nil, nil, nil, "", ResponseOptions{Origin: tc.origin}); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("recovered gate never accepted the fix")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if err := waitDone(t, done); err != nil {
				t.Fatalf("resume: %v", err)
			}
			if got := <-step.seen; got != tc.unattended {
				t.Fatalf("UnattendedFix = %v for origin %s, want %v", got, tc.origin, tc.unattended)
			}
		})
	}
}
