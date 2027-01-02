package steps

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/branchsync"
	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/integration"
)

func TestRebaseStep_UnknownPublicationPreservesHead(t *testing.T) {
	for _, destination := range []string{"upstream", "fork", "selected_remote"} {
		for _, fixing := range []bool{false, true} {
			for _, lookupFails := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/fixing=%t/lookup_fails=%t", destination, fixing, lookupFails), func(t *testing.T) {
					f := newMergeFixture(t, false)
					ag := &mockAgent{name: "test"}
					sctx := f.context(t, ag, config.RebaseStrategyRebase)
					sctx.Fixing = fixing
					url := "https://github.com/test/repo/pull/42"
					sctx.Run.PRURL = &url
					pushRemote := f.upstream
					baseRef := "origin/main"
					if destination != "upstream" {
						pushRemote = t.TempDir()
						gitCmd(t, pushRemote, "init", "--bare")
						gitCmd(t, f.dir, "push", "origin", "feature")
						if destination == "fork" {
							sctx.Repo.ForkURL = pushRemote
						} else {
							gitCmd(t, f.dir, "push", pushRemote, "main")
							gitCmd(t, pushRemote, "symbolic-ref", "HEAD", "refs/heads/main")
							gitCmd(t, f.dir, "remote", "add", "customer", pushRemote)
							pin, err := integration.ResolveRequest(integration.WithRemote(sctx.Ctx, "customer"), f.dir)
							if err != nil {
								t.Fatal(err)
							}
							sctx.Run.Integration = pin
							sctx.Repo.Integration = pin
							baseRef = pin.Ref("main")
							gitCmd(t, f.dir, "update-ref", "-d", "refs/remotes/origin/feature")
						}
					}
					if lookupFails {
						gitCmd(t, f.dir, "push", pushRemote, "feature")
						if got := gitCmd(t, pushRemote, "rev-parse", "refs/heads/feature"); got != f.headSHA {
							t.Fatalf("published head = %s, want %s", got, f.headSHA)
						}
						gitCmd(t, f.dir, "update-ref", "-d", "refs/remotes/origin/feature")
						binDir := fakeCLIBinDir(t)
						linkTestBinary(t, binDir, "git")
						t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
						t.Setenv("FAKE_CLI_MODE", "git-branch-query-error")
						t.Setenv("FAKE_CLI_REAL_GIT", testGitExecutable)
					}

					outcome, err := (&RebaseStep{}).Execute(sctx)
					if got := gitCmd(t, f.dir, "rev-parse", baseRef); got != f.mainSHA {
						t.Fatalf("fetched base = %s, want %s", got, f.mainSHA)
					}
					if lookupFails {
						if err == nil || !strings.Contains(err.Error(), "determine publication") {
							t.Errorf("unknown publication must fail before integration: outcome=%+v err=%v", outcome, err)
						}
						assertRestoredToReviewedHead(t, f.dir, f.headSHA)
						if sctx.Run.HeadSHA != f.headSHA || len(ag.calls) != 0 {
							t.Fatalf("unknown publication changed run head or invoked agent: head=%s calls=%d", sctx.Run.HeadSHA, len(ag.calls))
						}
						return
					}
					if err != nil || outcome == nil || outcome.NeedsApproval {
						t.Fatalf("confirmed unpublished catch-up: %+v, %v", outcome, err)
					}
					if got := parents(t, f.dir, "HEAD"); len(got) != 1 || got[0] != f.mainSHA {
						t.Fatalf("unpublished branch must rebase onto moved base: parents=%v", got)
					}
				})
			}
		}
	}
}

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

func TestRebaseStep_PublicationSelectsMergeForCleanCatchUp(t *testing.T) {
	for _, publication := range []string{"remote_branch", "fork_branch", "current_run", "prior_run", "remote_branch_with_pr"} {
		t.Run(publication, func(t *testing.T) {
			t.Parallel()
			f := newMergeFixture(t, false)
			sctx := f.context(t, &mockAgent{name: "test"}, config.RebaseStrategyRebase)
			switch publication {
			case "remote_branch", "remote_branch_with_pr":
				gitCmd(t, f.dir, "push", "origin", "feature")
				if publication == "remote_branch_with_pr" {
					url := "https://github.com/test/repo/pull/42"
					sctx.Run.PRURL = &url
				}
			case "fork_branch":
				fork := t.TempDir()
				gitCmd(t, fork, "init", "--bare")
				gitCmd(t, f.dir, "push", fork, "feature")
				sctx.Repo.ForkURL = fork
			case "current_run", "prior_run":
				if err := sctx.DB.UpdateRunPublication(sctx.Run.ID, db.PushBinding{
					HeadSHA: f.headSHA, TargetKind: "upstream",
					TargetFingerprint: branchsync.TargetFingerprint(f.upstream), Ref: "refs/heads/feature",
				}); err != nil {
					t.Fatal(err)
				}
				if publication == "prior_run" {
					run, err := sctx.DB.InsertRun(sctx.Repo.ID, sctx.Run.Branch, f.headSHA, f.baseSHA)
					if err != nil {
						t.Fatal(err)
					}
					sctx.Run = run
				}
			}
			outcome, err := (&RebaseStep{}).Execute(sctx)
			if err != nil || outcome == nil || outcome.NeedsApproval {
				t.Fatalf("clean catch-up: %+v, %v", outcome, err)
			}
			head := gitCmd(t, f.dir, "rev-parse", "HEAD")
			if got := parents(t, f.dir, head); len(got) != 2 || got[0] != f.headSHA || got[1] != f.mainSHA {
				t.Fatalf("published catch-up parents = %v, want [%s %s]", got, f.headSHA, f.mainSHA)
			}
		})
	}
}

func TestRebaseStep_PriorPushMustMatchCurrentForkAndRef(t *testing.T) {
	for _, test := range []struct {
		name      string
		kind      string
		oldFork   bool
		ref       string
		fixing    bool
		wantMerge bool
	}{
		{name: "current target", kind: "fork", ref: "refs/heads/feature", wantMerge: true},
		{name: "previous fork", kind: "fork", oldFork: true, ref: "refs/heads/feature"},
		{name: "previous fork fixing", kind: "fork", oldFork: true, ref: "refs/heads/feature", fixing: true},
		{name: "different kind", kind: "upstream", ref: "refs/heads/feature"},
		{name: "different ref", kind: "fork", ref: "refs/heads/other"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := newMergeFixture(t, false)
			sctx := f.context(t, &mockAgent{name: "test"}, config.RebaseStrategyRebase)
			sctx.Fixing = test.fixing
			url := "https://github.com/test/repo/pull/42"
			if err := sctx.DB.UpdateRunPRURL(sctx.Run.ID, url); err != nil {
				t.Fatal(err)
			}
			currentFork := t.TempDir()
			gitCmd(t, currentFork, "init", "--bare")
			sctx.Repo.ForkURL = currentFork
			savedTarget := currentFork
			if test.oldFork {
				savedTarget = t.TempDir()
				gitCmd(t, savedTarget, "init", "--bare")
				gitCmd(t, f.dir, "push", savedTarget, "feature")
				gitCmd(t, f.dir, "fetch", savedTarget, "refs/heads/feature:refs/remotes/no-mistakes-push/feature")
			}
			if err := sctx.DB.UpdateRunPublication(sctx.Run.ID, db.PushBinding{
				HeadSHA: f.headSHA, TargetKind: test.kind,
				TargetFingerprint: branchsync.TargetFingerprint(savedTarget), Ref: test.ref,
			}); err != nil {
				t.Fatal(err)
			}
			run, err := sctx.DB.InsertRun(sctx.Repo.ID, sctx.Run.Branch, f.headSHA, f.baseSHA)
			if err != nil {
				t.Fatal(err)
			}
			run.PRURL = &url
			sctx.Run = run

			outcome, err := (&RebaseStep{}).Execute(sctx)
			if err != nil || outcome == nil || outcome.NeedsApproval {
				t.Fatalf("clean catch-up: %+v, %v", outcome, err)
			}
			got := parents(t, f.dir, "HEAD")
			if test.wantMerge {
				if len(got) != 2 || got[0] != f.headSHA || got[1] != f.mainSHA {
					t.Fatalf("matching publication must preserve both parents: got %v", got)
				}
			} else if len(got) != 1 || got[0] != f.mainSHA {
				t.Fatalf("unpublished branch must rebase onto the moved base: got parents %v", got)
			}
		})
	}
}
