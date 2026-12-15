package eval

import (
	"context"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// cancelAsMergedWhileParked records the #1914 outcome: the PR merged outside
// the run while a gate was parked, and the run was cancelled. published names
// whether the run's head is the head it last pushed.
func cancelAsMergedWhileParked(t *testing.T, sourceDB *db.DB, run *db.Run, published bool) {
	t.Helper()
	if published {
		if err := sourceDB.UpdateRunPublication(run.ID, db.PushBinding{HeadSHA: run.HeadSHA, TargetKind: "upstream", TargetFingerprint: "test", Ref: "refs/heads/feature"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := sourceDB.UpdateRunStatus(run.ID, types.RunRunning); err != nil {
		t.Fatal(err)
	}
	if err := sourceDB.CancelParkedRunOnTerminalPR(run.ID, "no-step", "merged", types.RunCancelReasonPRMergedWhileParked, 0, 0, ""); err != nil {
		t.Fatal(err)
	}
}

// TestCaptureWithholdsMergeLabelsForAnUnpublishedHeadCancelledAtAParkedGate:
// the forge merged an older head than the one this run held, so the merge is
// no shipment evidence for its auto-fixes.
func TestCaptureWithholdsMergeLabelsForAnUnpublishedHeadCancelledAtAParkedGate(t *testing.T) {
	ctx := context.Background()
	p, sourceDB, run, _, reviewRound := setupCapturedRun(t, ctx)
	defer sourceDB.Close()
	if err := sourceDB.SetStepRoundSelection(reviewRound.ID, strPtr(`["real-bug"]`), db.RoundSelectionSourceAutoFix); err != nil {
		t.Fatal(err)
	}
	cancelAsMergedWhileParked(t, sourceDB, run, false)
	got, err := sourceDB.GetRun(run.ID)
	if err != nil || got.PRState == nil || *got.PRState != "merged" {
		t.Fatalf("observed pr_state must stay recorded: %v, %v", got.PRState, err)
	}
	assertCaptureUnlabeled(t, ctx, p, sourceDB, run.ID)
}

func TestCaptureKeepsHumanLabelsForAnUnpublishedHeadCancelledAtAParkedGate(t *testing.T) {
	ctx := context.Background()
	p, sourceDB, run, _, reviewRound := setupCapturedRun(t, ctx)
	defer sourceDB.Close()
	if err := sourceDB.SetStepRoundSelection(reviewRound.ID, strPtr(`["real-bug"]`), db.RoundSelectionSourceUser); err != nil {
		t.Fatal(err)
	}
	cancelAsMergedWhileParked(t, sourceDB, run, false)
	gold := captureOne(t, ctx, p, sourceDB, run.ID)
	if gold.Kind != GoldTruePositive || gold.ID != "real-bug" {
		t.Fatalf("human-selected gold = %#v, want a true positive", gold)
	}
}

func TestCaptureKeepsMergeLabelsWhenTheCancelledRunHeadWasPublished(t *testing.T) {
	ctx := context.Background()
	p, sourceDB, run, _, reviewRound := setupCapturedRun(t, ctx)
	defer sourceDB.Close()
	if err := sourceDB.SetStepRoundSelection(reviewRound.ID, strPtr(`["real-bug"]`), db.RoundSelectionSourceAutoFix); err != nil {
		t.Fatal(err)
	}
	cancelAsMergedWhileParked(t, sourceDB, run, true)
	gold := captureOne(t, ctx, p, sourceDB, run.ID)
	if gold.Kind != GoldTruePositive || gold.Source != goldSourceAutoFixMerged {
		t.Fatalf("published-head gold = %#v, want recorded-auto-fix-merged true-positive", gold)
	}
}
