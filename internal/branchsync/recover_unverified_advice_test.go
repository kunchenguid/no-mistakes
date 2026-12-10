package branchsync

import (
	"os/exec"
	"strings"
	"testing"
)

// runAdvertisedCommand runs a next_action command literally, as an agent that
// follows branch_sync.next_action.command would.
func runAdvertisedCommand(t *testing.T, dir, command string) {
	t.Helper()
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("advertised command %q failed: %v\n%s", command, err, out)
	}
}

// TestUnverifiedHeadBehindTheCallerAdvertisesTheFastForwardFirst is the first
// shape of issue #1848: a failed run's recorded head carries fix commits on top
// of the submitted head, the head was never verified, and the operator's clean
// checkout still sits at the submitted head. Recovery can verify that head only
// with the branch exactly on it, so inspection must name the fast-forward from
// the gate first instead of advertising a `sync --recover` that refuses.
func TestUnverifiedHeadBehindTheCallerAdvertisesTheFastForwardFirst(t *testing.T) {
	t.Parallel()

	f, _ := newStrandedTestFixFixture(t, strandedTestFixOptions{operatorAtSubmittedHead: true})
	mustRun(t, f.local, "remote", "add", "no-mistakes", f.gate)
	if f.run.TerminalHeadVerifiedAt != nil {
		t.Fatal("fixture terminal head is already verified")
	}
	if got := mustRun(t, f.local, "rev-parse", "HEAD"); got != f.submitted {
		t.Fatalf("fixture operator HEAD = %s, want the submitted head %s", got, f.submitted)
	}

	advised := f.service.InspectCached(f.ctx)
	want := NextAction{Code: "fast_forward_to_recorded_head", Command: "git fetch no-mistakes " + f.preserved + " && git merge --ff-only " + f.preserved}
	if advised.State != StatePipelineOwned || advised.Safety != "blocked_recover_unverified_head" || advised.NextAction == nil || *advised.NextAction != want {
		t.Fatalf("inspection = %s / %s / %#v, want the fast-forward prerequisite %#v", advised.State, advised.Safety, advised.NextAction, want)
	}
	if !strings.Contains(advised.Error, "no-mistakes axi sync --recover") {
		t.Fatalf("inspection does not name the recovery that follows the fast-forward: %q", advised.Error)
	}
	refused := assertUnverifiedRecoveryRefusalNoMutation(t, f)
	if refused.Safety != advised.Safety || refused.Error != advised.Error || refused.NextAction == nil || *refused.NextAction != want {
		t.Fatalf("recovery refusal %s / %q / %#v disagrees with inspection %s / %q / %#v", refused.Safety, refused.Error, refused.NextAction, advised.Safety, advised.Error, advised.NextAction)
	}
	if got := mustRun(t, f.local, "rev-parse", "HEAD"); got != f.submitted {
		t.Fatalf("refusal moved HEAD to %s", got)
	}

	runAdvertisedCommand(t, f.local, advised.NextAction.Command)
	if got := mustRun(t, f.local, "rev-parse", "HEAD"); got != f.preserved {
		t.Fatalf("advertised fast-forward left HEAD at %s, want the recorded head %s", got, f.preserved)
	}

	next := f.service.InspectCached(f.ctx)
	if next.Safety != "blocked_pipeline_owned_recoverable" || next.NextAction == nil || next.NextAction.Command != "no-mistakes axi sync --recover" {
		t.Fatalf("inspection after the fast-forward = %s / %#v, want the recover_custody offer", next.Safety, next.NextAction)
	}
	state := f.service.Recover(f.ctx, false)
	if !state.Recovered || state.State != StateCustodyReturned || state.Safety != "custody_returned" {
		t.Fatalf("recovery after the advertised fast-forward = %#v", state)
	}
	if got := mustRun(t, f.local, "rev-parse", "HEAD"); got != f.preserved {
		t.Fatalf("recovery moved HEAD to %s", got)
	}
	if got := mustRun(t, f.gate, "rev-parse", "refs/heads/feature/recover"); got != f.submitted {
		t.Fatalf("recovery moved the gate branch to %s", got)
	}
}

// TestUnverifiedHeadPrunedFromTheGateAdvertisesNoFastForward pins the other
// half of the prerequisite: a recorded head the gate cannot supply is never
// advertised as a fetch, and recovery is not advertised either.
func TestUnverifiedHeadPrunedFromTheGateAdvertisesNoFastForward(t *testing.T) {
	t.Parallel()

	f, _ := newStrandedTestFixFixture(t, strandedTestFixOptions{operatorAtSubmittedHead: true})
	mustRun(t, f.gate, "prune", "--expire=now")
	if objectExists(f.ctx, f.gate, f.preserved) {
		t.Fatal("fixture gate still holds the recorded head after pruning")
	}
	advised := f.service.InspectCached(f.ctx)
	if advised.NextAction != nil && (advised.NextAction.Code == "fast_forward_to_recorded_head" || advised.NextAction.Code == "recover_custody") {
		t.Fatalf("inspection advertised %#v for a recorded head the gate no longer holds", advised.NextAction)
	}
	refused := assertUnverifiedRecoveryRefusalNoMutation(t, f)
	if refused.Safety != "blocked_recover_unverified_head" || refused.NextAction != nil {
		t.Fatalf("recovery refusal = %s / %#v", refused.Safety, refused.NextAction)
	}
}

// TestUnverifiedHeadAtARebasedEqualTreeCallerIsAnExplicitUnsupportedRecovery
// is the second shape of issue #1848: the operator's clean branch holds a
// rebase of the recorded head with an identical final tree, but neither head
// descends from the other. No fast-forward can put the branch on the recorded
// head, and no proof accepts the rebase, so inspection and recovery must agree
// on one blocked result that names why, rather than advertising a recovery
// that refuses.
func TestUnverifiedHeadAtARebasedEqualTreeCallerIsAnExplicitUnsupportedRecovery(t *testing.T) {
	t.Parallel()

	f, _ := newStrandedTestFixFixture(t, strandedTestFixOptions{operatorAtSubmittedHead: true})
	mustRun(t, f.local, "remote", "add", "no-mistakes", f.gate)
	mustRun(t, f.local, "checkout", "main")
	mustRun(t, f.local, "commit", "--allow-empty", "-m", "upstream advance")
	mustRun(t, f.local, "checkout", "feature/recover")
	mustRun(t, f.local, "fetch", "--no-tags", "no-mistakes", f.preserved)
	mustRun(t, f.local, "reset", "--hard", f.preserved)
	mustRun(t, f.local, "rebase", "main")
	rebased := mustRun(t, f.local, "rev-parse", "HEAD")
	if mustRun(t, f.local, "rev-parse", rebased+"^{tree}") != mustRun(t, f.local, "rev-parse", f.preserved+"^{tree}") {
		t.Fatal("fixture rebased head does not carry the recorded head's tree")
	}
	if isAncestor(f.ctx, f.local, rebased, f.preserved) || isAncestor(f.ctx, f.local, f.preserved, rebased) {
		t.Fatal("fixture rebased head is related to the recorded head by ancestry")
	}

	advised := f.service.InspectCached(f.ctx)
	if advised.State != StatePipelineOwned || advised.Safety != "blocked_recover_unverified_head" || advised.NextAction != nil {
		t.Fatalf("inspection = %s / %s / %#v, want a blocked result with no next action", advised.State, advised.Safety, advised.NextAction)
	}
	assertUnsupportedRecoveryNamesTheHeads(t, f, advised, rebased)
	refused := assertUnverifiedRecoveryRefusalNoMutation(t, f)
	if refused.Safety != advised.Safety || refused.Error != advised.Error || refused.NextAction != nil {
		t.Fatalf("recovery refusal %s / %q / %#v disagrees with inspection %s / %q", refused.Safety, refused.Error, refused.NextAction, advised.Safety, advised.Error)
	}
	kept := f.service.Recover(f.ctx, true)
	if kept.Recovered || kept.Changed || kept.Safety != advised.Safety || kept.Error != advised.Error || kept.NextAction != nil {
		t.Fatalf("keep-local recovery = %#v", kept)
	}
	if got := mustRun(t, f.local, "rev-parse", "HEAD"); got != rebased {
		t.Fatalf("refusal moved HEAD to %s", got)
	}
	if got := mustRun(t, f.gate, "rev-parse", "refs/heads/feature/recover"); got != f.submitted {
		t.Fatalf("refusal moved the gate branch to %s", got)
	}
	if clean, reason := worktreeClean(f.ctx, f.local); !clean {
		t.Fatalf("refusal dirtied the worktree: %s", reason)
	}
}

// TestUnverifiedHeadUnderExtraLocalCommitsIsAnExplicitUnsupportedRecovery
// covers a clean branch holding the operator's own commits on top of the
// submitted head. Only a non-fast-forward move could put it on the recorded
// head, and that move would drop those commits, so the result must be the
// same unsupported refusal with no next action and no hint to move the branch.
func TestUnverifiedHeadUnderExtraLocalCommitsIsAnExplicitUnsupportedRecovery(t *testing.T) {
	t.Parallel()

	f, _ := newStrandedTestFixFixture(t, strandedTestFixOptions{operatorAtSubmittedHead: true})
	mustRun(t, f.local, "remote", "add", "no-mistakes", f.gate)
	mustRun(t, f.local, "commit", "--allow-empty", "-m", "operator work after submitting")
	local := mustRun(t, f.local, "rev-parse", "HEAD")
	if isAncestor(f.ctx, f.gate, local, f.preserved) {
		t.Fatal("fixture local head is an ancestor of the recorded head")
	}

	advised := f.service.InspectCached(f.ctx)
	if advised.State != StatePipelineOwned || advised.Safety != "blocked_recover_unverified_head" || advised.NextAction != nil {
		t.Fatalf("inspection = %s / %s / %#v, want a blocked result with no next action", advised.State, advised.Safety, advised.NextAction)
	}
	assertUnsupportedRecoveryNamesTheHeads(t, f, advised, local)
	refused := assertUnverifiedRecoveryRefusalNoMutation(t, f)
	if refused.Safety != advised.Safety || refused.Error != advised.Error || refused.NextAction != nil {
		t.Fatalf("recovery refusal %s / %q / %#v disagrees with inspection %s / %q", refused.Safety, refused.Error, refused.NextAction, advised.Safety, advised.Error)
	}
	if got := mustRun(t, f.local, "rev-parse", "HEAD"); got != local {
		t.Fatalf("refusal moved HEAD to %s", got)
	}
}

func assertUnsupportedRecoveryNamesTheHeads(t *testing.T, f *recoverFixture, advised State, local string) {
	t.Helper()
	if f.run.ReviewApprovedHeadSHA == nil {
		t.Fatal("fixture run has no reviewed head")
	}
	for _, want := range []string{"unsupported", "not a fast-forward", "no files or refs were changed", f.preserved, *f.run.ReviewApprovedHeadSHA, f.submitted, local} {
		if !strings.Contains(advised.Error, want) {
			t.Fatalf("unsupported guidance %q does not name %q", advised.Error, want)
		}
	}
	for _, unwanted := range []string{"--recover", "exactly at it"} {
		if strings.Contains(advised.Error, unwanted) {
			t.Fatalf("unsupported guidance %q still hints at %q", advised.Error, unwanted)
		}
	}
}
