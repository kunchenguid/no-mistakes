package steps

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/branchsync"
	"github.com/kunchenguid/no-mistakes/internal/db"
)

func TestRebaseStep_PublishedConflictCatchUpPreservesHistoryAndPublishes(t *testing.T) {
	t.Parallel()
	f := newMergeFixture(t, true)
	gitCmd(t, f.dir, "push", "origin", f.baseSHA+":refs/heads/feature")
	ag := &mockAgent{name: "test", runFn: func(ctx context.Context, opts agent.RunOpts) (*agent.Result, error) {
		writeFixtureFile(t, f.dir, "shared.txt", "main line\nfeature line\n")
		fixtureGit(t, f.dir, "add", "shared.txt")
		if rebaseInProgress(ctx, f.dir) {
			fixtureGit(t, f.dir, "rebase", "--continue")
		} else {
			fixtureGit(t, f.dir, "commit", "--no-edit")
		}
		return &agent.Result{Output: json.RawMessage(`{"summary":"kept both sides"}`)}, nil
	}}
	sctx := f.context(t, ag, "")
	if err := sctx.DB.UpdateRunPublication(sctx.Run.ID, db.PushBinding{
		HeadSHA: f.baseSHA, TargetKind: "upstream",
		TargetFingerprint: branchsync.TargetFingerprint(f.upstream), Ref: "refs/heads/feature",
	}); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, f.dir, "push", "origin", "feature")

	outcome, err := (&RebaseStep{}).Execute(sctx)
	if err != nil || outcome == nil || !outcome.NeedsApproval {
		t.Fatalf("expected a conflict for approval, got %+v, %v", outcome, err)
	}
	sctx.Fixing = true
	outcome, err = (&RebaseStep{}).Execute(sctx)
	if err != nil || outcome == nil || outcome.NeedsApproval {
		t.Fatalf("resolve base conflict: %+v, %v", outcome, err)
	}
	head := gitCmd(t, f.dir, "rev-parse", "HEAD")
	t.Logf("catch-up history:\n%s", gitCmd(t, f.dir, "log", "--graph", "--oneline", "--all"))
	if got := parents(t, f.dir, head); len(got) != 2 || got[0] != f.headSHA || got[1] != f.mainSHA {
		t.Errorf("catch-up rewrote published history: parents = %v, want [%s %s]", got, f.headSHA, f.mainSHA)
	}
	sctx.Fixing = false
	recordReviewApproval(t, sctx, head)
	if _, err := (&PushStep{}).Execute(sctx); err != nil {
		t.Fatalf("publish resolved catch-up: %v", err)
	}
	if got := gitCmd(t, f.upstream, "rev-parse", "refs/heads/feature"); got != head {
		t.Fatalf("published head = %s, want %s", got, head)
	}
}
