package branchsync

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/custody"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

const (
	recoverBranchRef   = "refs/heads/feature/recover"
	recoverTrackingRef = "refs/remotes/origin/feature/recover"
)

// publishedRewriteOverSubmittedLane recreates issue #1915: the run ended
// before its first push, custody returned with --keep-local so the gate lane
// went back to the submitted head, and the branch was then rebased onto a
// newer main and published.
func publishedRewriteOverSubmittedLane(t *testing.T, f *recoverFixture, publish bool) string {
	t.Helper()
	if state := f.service.Recover(f.ctx, true); !state.Recovered {
		t.Fatalf("return custody: %#v", state)
	}
	if got := mustRun(t, f.gate, "rev-parse", recoverBranchRef); got != f.submitted {
		t.Fatalf("gate lane = %s, want submitted head %s", got, f.submitted)
	}
	mustRun(t, f.local, "checkout", "main")
	mustWrite(t, filepath.Join(f.local, "upstream.txt"), "newer main\n")
	mustRun(t, f.local, "add", "upstream.txt")
	mustRun(t, f.local, "commit", "-m", "advance main")
	mustRun(t, f.local, "checkout", "feature/recover")
	mustRun(t, f.local, "rebase", "main")
	mustWrite(t, filepath.Join(f.local, "fix.txt"), "incorporated fix\n")
	mustRun(t, f.local, "add", "fix.txt")
	mustRun(t, f.local, "commit", "-m", "incorporate reviewed changes")
	mustRun(t, f.local, "remote", "add", "origin", f.remote)
	if publish {
		mustRun(t, f.local, "push", "origin", "HEAD:"+recoverBranchRef)
	}
	return mustRun(t, f.local, "rev-parse", "HEAD")
}

func moveLaneToIndependentWork(t *testing.T, f *recoverFixture) {
	t.Helper()
	tree := mustRun(t, f.gate, "rev-parse", f.base+"^{tree}")
	foreign := mustRun(t, f.gate, "-c", "user.name=Other", "-c", "user.email=other@example.com", "commit-tree", tree, "-p", f.base, "-m", "independent lane work")
	mustRun(t, f.gate, "update-ref", recoverBranchRef, foreign)
}

func requireAdoptOffered(t *testing.T, state State) {
	t.Helper()
	if state.State != StateCustodyReturned || state.NextAction == nil || state.NextAction.Code != "adopt_published" {
		t.Fatalf("status = %#v, want an adopt_published offer", state)
	}
}

// requireTrackingRefAtHead proves a misleading ref is really in place, so a
// fresh-run recommendation cannot come from the ref simply being absent.
func requireTrackingRefAtHead(t *testing.T, f *recoverFixture) {
	t.Helper()
	if got, head := mustRun(t, f.local, "rev-parse", recoverTrackingRef), mustRun(t, f.local, "rev-parse", "HEAD"); got != head {
		t.Fatalf("tracking ref = %s, want local head %s", got, head)
	}
}

func TestAdoptPublishedOverSubmittedLanePreservesBothHeads(t *testing.T) {
	t.Parallel()
	f := newRecoverFixture(t, types.RunCancelled)
	rewritten := publishedRewriteOverSubmittedLane(t, f, true)
	requireAdoptOffered(t, f.service.Refresh(f.ctx))

	state := f.service.AdoptPublished(f.ctx)
	if !state.Changed || state.Safety != "gate_ready" || state.NextAction == nil || state.NextAction.Code != "run_pipeline" {
		t.Fatalf("adoption = %#v", state)
	}
	for ref, want := range map[string]string{
		recoverBranchRef:                  rewritten,
		custody.RecoveryRef(f.run.ID):     f.preserved,
		custody.RecoveryGateRef(f.run.ID): f.submitted,
	} {
		if got := mustRun(t, f.gate, "rev-parse", ref); got != want {
			t.Errorf("gate %s = %s, want %s", ref, got, want)
		}
	}
	if got := mustRun(t, f.local, "rev-parse", "HEAD"); got != rewritten {
		t.Errorf("adoption moved the worktree to %s", got)
	}
	if again := f.service.AdoptPublished(f.ctx); again.Changed || again.Safety != "blocked_adopt_published_not_applicable" || !strings.Contains(again.Error, "already holds") {
		t.Errorf("repeated adoption = %#v", again)
	}
	if got := mustRun(t, f.remote, "rev-parse", recoverBranchRef); got != rewritten {
		t.Errorf("adoption moved the remote to %s", got)
	}
}

// A lane that does not exist cannot reject the next submission, so status names
// the fresh run that creates it instead of an adoption or a manual dead end.
func TestCustodyReturnedWithoutAGateLaneOffersAFreshRun(t *testing.T) {
	t.Parallel()
	f := newRecoverFixture(t, types.RunCancelled)
	publishedRewriteOverSubmittedLane(t, f, true)
	mustRun(t, f.gate, "update-ref", "-d", recoverBranchRef)
	status := f.service.Refresh(f.ctx)
	if status.Safety != "custody_returned" || status.Error != "" || status.NextAction == nil || status.NextAction.Code != "run_pipeline" {
		t.Fatalf("status = %#v", status)
	}
	if state := f.service.AdoptPublished(f.ctx); state.Changed || state.Safety != "blocked_adopt_published_not_applicable" {
		t.Fatalf("adoption = %#v", state)
	}
	mustRun(t, f.local, "push", f.gate, "HEAD:"+recoverBranchRef)
	if got := mustRun(t, f.gate, "rev-parse", custody.RecoveryRef(f.run.ID)); got != f.preserved {
		t.Fatalf("recovered head anchor = %s, want %s", got, f.preserved)
	}
}

// A plain push fast-forwards a lane the local head descends from, so ordinary
// commits after a keep-local return need a fresh run, not lane adoption.
func TestCustodyReturnedWithAFastForwardableLaneOffersAFreshRun(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name               string
		commitBeforeReturn bool
	}{
		{"lane at the submitted head", false},
		{"lane at a later kept head", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newRecoverFixture(t, types.RunCancelled)
			commit := func(content string) string {
				mustWrite(t, filepath.Join(f.local, "local.txt"), content)
				mustRun(t, f.local, "add", "local.txt")
				mustRun(t, f.local, "commit", "-m", "local work")
				return mustRun(t, f.local, "rev-parse", "HEAD")
			}
			kept := f.submitted
			if tt.commitBeforeReturn {
				kept = commit("before return\n")
			}
			if state := f.service.Recover(f.ctx, true); !state.Recovered {
				t.Fatalf("return custody: %#v", state)
			}
			if got := mustRun(t, f.gate, "rev-parse", recoverBranchRef); got != kept {
				t.Fatalf("gate lane = %s, want kept head %s", got, kept)
			}
			head := commit("after return\n")

			status := f.service.Refresh(f.ctx)
			if status.Relation != RelationDiverged || status.Safety != "custody_returned" || status.Error != "" ||
				status.NextAction == nil || status.NextAction.Code != "run_pipeline" {
				t.Fatalf("status = %#v", status)
			}
			mustRun(t, f.local, "push", f.gate, "HEAD:"+recoverBranchRef)
			for ref, want := range map[string]string{
				recoverBranchRef:              head,
				custody.RecoveryRef(f.run.ID): f.preserved,
			} {
				if got := mustRun(t, f.gate, "rev-parse", ref); got != want {
					t.Errorf("gate %s = %s, want %s", ref, got, want)
				}
			}
		})
	}
}

// The printed inspection command must run even when the worktree has never
// seen the lane head.
func TestUnrecordedLaneInspectionCommandRuns(t *testing.T) {
	t.Parallel()
	f := newRecoverFixture(t, types.RunCancelled)
	publishedRewriteOverSubmittedLane(t, f, true)
	moveLaneToIndependentWork(t, f)
	mustRun(t, f.local, "remote", "add", "no-mistakes", f.gate)
	status := f.service.Refresh(f.ctx)
	quoted := strings.Split(status.Note, "`")
	if len(quoted) != 3 {
		t.Fatalf("status = %#v, want a note quoting one command", status)
	}
	var out string
	for _, command := range strings.Split(quoted[1], " && ") {
		out = mustRun(t, f.local, strings.Fields(command)[1:]...)
	}
	if !strings.Contains(out, "independent lane work") {
		t.Fatalf("inspection output:\n%s", out)
	}
}

// Every gate state adoption refuses must also be one status does not
// recommend adoption for, and the refusal must leave every gate ref alone.
func TestStatusNeverOffersAnAdoptionTheGateLaneRulesOut(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, refusal, note string
		mutate              func(*testing.T, *recoverFixture)
	}{
		{"conflicting submitted-head anchor", "blocked_adopt_published_preserve_failed", "recover-gate/", func(t *testing.T, f *recoverFixture) {
			mustRun(t, f.gate, "update-ref", custody.RecoveryGateRef(f.run.ID), f.base)
		}},
		{"symbolic submitted-head anchor", "blocked_adopt_published_preserve_failed", "recover-gate/", func(t *testing.T, f *recoverFixture) {
			mustRun(t, f.gate, "symbolic-ref", custody.RecoveryGateRef(f.run.ID), recoverBranchRef)
		}},
		{"conflicting recovered-head anchor", "blocked_adopt_published_preserve_failed", "recover/", func(t *testing.T, f *recoverFixture) {
			mustRun(t, f.gate, "update-ref", custody.RecoveryRef(f.run.ID), f.base)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newRecoverFixture(t, types.RunCancelled)
			publishedRewriteOverSubmittedLane(t, f, true)
			tt.mutate(t, f)
			before := mustRun(t, f.gate, "for-each-ref")

			for i := 0; i < 2; i++ {
				status := f.service.Refresh(f.ctx)
				if status.Safety != SafetyGateLaneNotAdoptable || status.NextAction == nil ||
					status.NextAction.Code != "inspect_and_reconcile_manually" || !strings.Contains(status.Error, tt.note) {
					t.Fatalf("status = %#v", status)
				}
				if state := f.service.AdoptPublished(f.ctx); state.Changed || state.Safety != tt.refusal {
					t.Fatalf("adoption = %#v, want %s", state, tt.refusal)
				}
			}
			if after := mustRun(t, f.gate, "for-each-ref"); after != before {
				t.Fatalf("refusal changed gate refs:\n%s\nwant:\n%s", after, before)
			}
		})
	}
}

// Status points an unrecorded lane at a fresh run without touching the gate,
// while adoption itself still refuses it.
func TestStatusOffersAFreshRunForAnUnrecordedLane(t *testing.T) {
	t.Parallel()
	f := newRecoverFixture(t, types.RunCancelled)
	publishedRewriteOverSubmittedLane(t, f, true)
	moveLaneToIndependentWork(t, f)
	lane := mustRun(t, f.gate, "rev-parse", recoverBranchRef)
	before := mustRun(t, f.gate, "for-each-ref")

	status := f.service.Refresh(f.ctx)
	if status.State != StateCustodyReturned || status.Safety != SafetyGateLaneRunReconciles || status.Error != "" ||
		!strings.Contains(status.Note, lane) || status.NextAction == nil || status.NextAction.Code != "run_pipeline" {
		t.Fatalf("status = %#v", status)
	}
	if state := f.service.AdoptPublished(f.ctx); state.Changed || state.Safety != "blocked_adopt_published_gate_changed" || state.Note != "" {
		t.Fatalf("adoption = %#v", state)
	}
	if after := mustRun(t, f.gate, "for-each-ref"); after != before {
		t.Fatalf("gate refs changed:\n%s\nwant:\n%s", after, before)
	}
}

// Adoption can only refuse a head the push target does not have, so status must
// offer it only on local evidence that this target has the exact local head
// (issue #1959). Everything else goes to a fresh run, without touching the gate.
func TestStatusOffersAFreshRunUntilTheRebasedHeadIsKnownPublished(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name      string
		published bool
		mutate    func(*testing.T, *recoverFixture)
	}{
		{"never published", false, func(*testing.T, *recoverFixture) {}},
		{"an older head is published", false, func(t *testing.T, f *recoverFixture) {
			mustRun(t, f.local, "push", "origin", f.submitted+":"+recoverBranchRef)
		}},
		{"published to an unrelated remote", false, func(t *testing.T, f *recoverFixture) {
			foreign := filepath.Join(t.TempDir(), "foreign.git")
			mustRun(t, f.local, "init", "--bare", foreign)
			mustRun(t, f.local, "remote", "add", "foreign", foreign)
			mustRun(t, f.local, "push", "foreign", "HEAD:"+recoverBranchRef)
		}},
		{"published to the push target", true, func(t *testing.T, f *recoverFixture) {
			mustRun(t, f.local, "push", "origin", "HEAD:"+recoverBranchRef)
		}},
		{"published to the push target under another remote name", true, func(t *testing.T, f *recoverFixture) {
			mustRun(t, f.local, "remote", "rename", "origin", "company")
			mustRun(t, f.local, "push", "company", "HEAD:"+recoverBranchRef)
		}},
		{"another branch maps onto the tracking ref", false, func(t *testing.T, f *recoverFixture) {
			mustRun(t, f.local, "config", "--replace-all", "remote.origin.fetch", "+refs/heads/other:"+recoverTrackingRef)
			mustRun(t, f.local, "push", "origin", "HEAD:refs/heads/other")
			mustRun(t, f.local, "fetch", "origin")
			requireTrackingRefAtHead(t, f)
		}},
		{"another branch also maps onto the tracking ref", false, func(t *testing.T, f *recoverFixture) {
			mustRun(t, f.local, "config", "--add", "remote.origin.fetch", "+refs/heads/other:"+recoverTrackingRef)
			mustRun(t, f.local, "push", "origin", "HEAD:refs/heads/other")
			mustRun(t, f.local, "fetch", "origin")
			requireTrackingRefAtHead(t, f)
		}},
		{"an unrelated remote maps onto the tracking ref", false, func(t *testing.T, f *recoverFixture) {
			foreign := filepath.Join(t.TempDir(), "foreign.git")
			mustRun(t, f.local, "init", "--bare", foreign)
			mustRun(t, f.local, "remote", "add", "foreign", foreign)
			mustRun(t, f.local, "config", "--replace-all", "remote.foreign.fetch", "+refs/heads/*:refs/remotes/origin/*")
			mustRun(t, f.local, "push", "foreign", "HEAD:"+recoverBranchRef)
			mustRun(t, f.local, "fetch", "foreign")
			requireTrackingRefAtHead(t, f)
		}},
		{"the branch is not fetched", false, func(t *testing.T, f *recoverFixture) {
			mustRun(t, f.local, "config", "--replace-all", "remote.origin.fetch", "+refs/heads/main:refs/remotes/origin/main")
			mustRun(t, f.local, "update-ref", recoverTrackingRef, "HEAD")
		}},
		{"a negative refspec excludes the branch", false, func(t *testing.T, f *recoverFixture) {
			mustRun(t, f.local, "config", "--add", "remote.origin.fetch", "^refs/heads/feature/*")
			mustRun(t, f.local, "update-ref", recoverTrackingRef, "HEAD")
		}},
		{"a mirror refspec maps the branch onto itself", false, func(t *testing.T, f *recoverFixture) {
			mustRun(t, f.local, "config", "--replace-all", "remote.origin.fetch", "+refs/*:refs/*")
		}},
		{"published through a custom mapping", true, func(t *testing.T, f *recoverFixture) {
			mustRun(t, f.local, "config", "--replace-all", "remote.origin.fetch", "+refs/heads/feature/*:refs/remotes/company/topics/*")
			mustRun(t, f.local, "config", "--add", "remote.origin.fetch", "+refs/heads/other:"+recoverTrackingRef)
			mustRun(t, f.local, "push", "origin", "HEAD:"+recoverBranchRef)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newRecoverFixture(t, types.RunCancelled)
			publishedRewriteOverSubmittedLane(t, f, false)
			tt.mutate(t, f)
			before := mustRun(t, f.gate, "for-each-ref")

			status := f.service.Refresh(f.ctx)
			if tt.published {
				requireAdoptOffered(t, status)
				if state := f.service.AdoptPublished(f.ctx); !state.Changed {
					t.Fatalf("offered adoption refused: %#v", state)
				}
				return
			}
			if status.State != StateCustodyReturned || status.Safety != SafetyGateLaneRunReconciles || status.Error != "" ||
				!strings.Contains(status.Note, f.submitted) || !strings.Contains(status.Note, "--adopt-published") ||
				status.NextAction == nil || status.NextAction.Code != "run_pipeline" {
				t.Fatalf("status = %#v", status)
			}
			if state := f.service.AdoptPublished(f.ctx); state.Changed || state.Safety != "blocked_published_head_mismatch" || state.Note != "" {
				t.Fatalf("adoption = %#v", state)
			}
			if after := mustRun(t, f.gate, "for-each-ref"); after != before {
				t.Fatalf("gate refs changed:\n%s\nwant:\n%s", after, before)
			}
		})
	}
}

func TestAdoptPublishedOverSubmittedLaneKeepsItsGuards(t *testing.T) {
	t.Parallel()
	t.Run("unpublished", func(t *testing.T) {
		t.Parallel()
		f := newRecoverFixture(t, types.RunCancelled)
		publishedRewriteOverSubmittedLane(t, f, false)
		before := mustRun(t, f.gate, "for-each-ref")
		if state := f.service.AdoptPublished(f.ctx); state.Changed || state.Safety != "blocked_published_head_mismatch" {
			t.Fatalf("adoption = %#v", state)
		}
		if after := mustRun(t, f.gate, "for-each-ref"); after != before {
			t.Fatalf("refusal changed gate refs:\n%s", after)
		}
		// Publishing the head is all the refusal asks for.
		mustRun(t, f.local, "push", f.remote, "HEAD:"+recoverBranchRef)
		if state := f.service.AdoptPublished(f.ctx); !state.Changed {
			t.Fatalf("adoption after publishing = %#v", state)
		}
	})
	t.Run("dirty", func(t *testing.T) {
		t.Parallel()
		f := newRecoverFixture(t, types.RunCancelled)
		publishedRewriteOverSubmittedLane(t, f, true)
		mustWrite(t, filepath.Join(f.local, "dirty.txt"), "dirty\n")
		if state := f.service.AdoptPublished(f.ctx); state.Changed || state.Safety != "blocked_adopt_published_dirty" {
			t.Fatalf("adoption = %#v", state)
		}
		if got := mustRun(t, f.gate, "rev-parse", recoverBranchRef); got != f.submitted {
			t.Fatalf("gate lane = %s", got)
		}
	})
	t.Run("lane moves during verification", func(t *testing.T) {
		t.Parallel()
		f := newRecoverFixture(t, types.RunCancelled)
		rewritten := publishedRewriteOverSubmittedLane(t, f, true)
		checks := 0
		f.service.lsRemote = func(context.Context, string, string, string) (string, error) {
			if checks++; checks == 2 {
				mustRun(t, f.gate, "update-ref", recoverBranchRef, f.base)
			}
			return rewritten, nil
		}
		if state := f.service.AdoptPublished(f.ctx); state.Changed || state.Safety == "gate_ready" {
			t.Fatalf("adoption = %#v", state)
		}
		if got := mustRun(t, f.gate, "rev-parse", recoverBranchRef); got != f.base {
			t.Fatalf("adoption overwrote the concurrent lane update with %s", got)
		}
	})
}
