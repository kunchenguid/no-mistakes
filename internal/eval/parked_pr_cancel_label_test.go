package eval

import (
	"context"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// cancelAsMergedWhileParked records the #1914 outcome: the PR merged outside
// the run while a gate was parked, and the run was cancelled. published names
// whether the run's head is the head it last pushed.
func cancelAsMergedWhileParked(t *testing.T, p *paths.Paths, sourceDB *db.DB, run *db.Run, published bool) {
	t.Helper()
	if err := sourceDB.UpdateRunPublication(run.ID, db.PushBinding{HeadSHA: run.HeadSHA, TargetKind: "upstream", TargetFingerprint: "test", Ref: "refs/heads/feature"}); err != nil {
		t.Fatal(err)
	}
	head := run.HeadSHA
	if !published {
		repo, err := sourceDB.GetRepo(run.RepoID)
		if err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		mustGit(t, ctx, repo.WorkingPath, "commit", "--allow-empty", "-m", "unpublished repair")
		head = mustGit(t, ctx, repo.WorkingPath, "rev-parse", "HEAD")
		mustGit(t, ctx, repo.WorkingPath, "--git-dir="+p.RepoDir(run.RepoID), "fetch", repo.WorkingPath, "HEAD:refs/no-mistakes/recover/"+run.ID)
		if err := sourceDB.UpdateRunHeadSHA(run.ID, head); err != nil {
			t.Fatal(err)
		}
	}
	if err := sourceDB.UpdateRunStatus(run.ID, types.RunRunning); err != nil {
		t.Fatal(err)
	}
	step, err := sourceDB.InsertStepResult(run.ID, types.StepTest)
	if err != nil {
		t.Fatal(err)
	}
	if err := sourceDB.ParkStepForApproval(run.ID, step.ID, types.StepStatusAwaitingApproval, 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	if err := sourceDB.CancelParkedRunOnTerminalPR(run.ID, step.ID, "merged", types.RunCancelReasonPRMergedWhileParked, 0, 0, head); err != nil {
		t.Fatal(err)
	}
	settled, err := sourceDB.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if settled.Status != types.RunCancelled || settled.PRState == nil || *settled.PRState != "merged" || settled.AwaitingAgentSince != nil || settled.HeadSHA != head {
		t.Fatalf("terminal cancellation did not retain the local head and PR state: %#v", settled)
	}
	if settled.LastPushedSHA == nil || *settled.LastPushedSHA != run.HeadSHA || (settled.HeadSHA == *settled.LastPushedSHA) != published {
		t.Fatalf("publication binding does not reflect the repair transition: %#v", settled)
	}
	parked, err := sourceDB.GetStepResult(step.ID)
	if err != nil {
		t.Fatal(err)
	}
	if parked.Status != types.StepStatusFailed {
		t.Fatalf("parked step status = %s, want failed", parked.Status)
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
	cancelAsMergedWhileParked(t, p, sourceDB, run, false)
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
	cancelAsMergedWhileParked(t, p, sourceDB, run, false)
	gold := captureOne(t, ctx, p, sourceDB, run.ID)
	if gold.Kind != GoldTruePositive || gold.ID != "real-bug" {
		t.Fatalf("human-selected gold = %#v, want a true positive", gold)
	}
}

func TestCaptureWithholdsMergeLabelsWhenTheCancelledRunHeadWasPublished(t *testing.T) {
	ctx := context.Background()
	p, sourceDB, run, _, reviewRound := setupCapturedRun(t, ctx)
	defer sourceDB.Close()
	if err := sourceDB.SetStepRoundSelection(reviewRound.ID, strPtr(`["real-bug"]`), db.RoundSelectionSourceAutoFix); err != nil {
		t.Fatal(err)
	}
	cancelAsMergedWhileParked(t, p, sourceDB, run, true)
	assertCaptureUnlabeled(t, ctx, p, sourceDB, run.ID)
}
