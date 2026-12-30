//go:build !windows

package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/custody"
	"github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/scm"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// attemptCtxObserver reports a closed PR and hands the attempt's context to the
// test, so the test can wait for its end instead of sleeping.
type attemptCtxObserver struct{ attempt chan context.Context }

func (o attemptCtxObserver) ObserveParkedGatePR(sctx *StepContext) (scm.PRState, error) {
	o.attempt <- sctx.Ctx
	return scm.PRStateClosed, nil
}

// holdRecoveryRefWrite installs a reference-transaction hook that stops Git
// right after it wrote ref: the ref is on disk, but the update-ref process still
// runs. landed is closed at that point; release lets Git finish.
func holdRecoveryRefWrite(t *testing.T, dir, ref string) (landed <-chan struct{}, release func()) {
	t.Helper()
	// An inherited core.hooksPath would hide this repository's own hook.
	t.Setenv("GIT_CONFIG_COUNT", "0")
	tmp := t.TempDir()
	landedPipe, releasePipe := filepath.Join(tmp, "landed"), filepath.Join(tmp, "release")
	open := func(path string) *os.File {
		if err := syscall.Mkfifo(path, 0o600); err != nil {
			t.Fatal(err)
		}
		// Read-write, so neither side of the pipe blocks in open.
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		return f
	}
	landedFile, releaseFile := open(landedPipe), open(releasePipe)
	hook := "#!/bin/sh\n" +
		"[ \"$1\" = committed ] || exit 0\n" +
		"grep -q ' " + ref + "$' || exit 0\n" +
		"echo landed > '" + landedPipe + "'\n" +
		"read _ < '" + releasePipe + "'\n"
	hooks := filepath.Join(dir, ".git", "hooks")
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hooks, "reference-transaction"), []byte(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	ch := make(chan struct{})
	go func() {
		if _, err := landedFile.Read(make([]byte, 16)); err == nil {
			close(ch)
		}
	}()
	return ch, func() {
		if _, err := releaseFile.WriteString("go\n"); err != nil {
			t.Error(err)
		}
	}
}

// TestExecutor_ParkedGateRecoveryRefLandingAtTheDeadlineIsNotLeftBehind: the
// reconcile deadline passes while the recovery-ref write is landing. A refusal
// that leaves the ref on disk keeps the gate parked with an anchor for the old
// head, and PreserveRecoveryHead then refuses the head of a later repair.
func TestExecutor_ParkedGateRecoveryRefLandingAtTheDeadlineIsNotLeftBehind(t *testing.T) {
	database, p, run, _ := setupTest(t)
	dir := t.TempDir()
	initGitRepo(t, dir)
	first, err := git.HeadSHA(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunHeadSHA(run.ID, first); err != nil {
		t.Fatal(err)
	}
	ref := custody.RecoveryRef(run.ID)
	landed, release := holdRecoveryRefWrite(t, dir, ref)

	executor := NewExecutor(database, p, nil, nil, nil, nil)
	executor.workDir = dir
	executor.waiting = true
	executor.waitingStep = types.StepReview
	executor.SetGateReconcileTimings(time.Minute, time.Minute)
	observer := attemptCtxObserver{attempt: make(chan context.Context, 1)}
	ctx, endAttempt := context.WithCancel(context.Background())
	defer endAttempt()
	result := make(chan *parkedPRTerminal, 1)
	go func() {
		result <- executor.checkParkedGatePR(ctx, observer, findingsParkStep{name: types.StepReview}, &StepContext{Run: run})
	}()

	attemptCtx := <-observer.attempt
	select {
	case <-landed:
	case terminal := <-result:
		t.Fatalf("check ended (%v) before the recovery ref was written", terminal)
	}
	endAttempt()
	<-attemptCtx.Done()
	release()
	terminal := <-result

	anchored, exists, err := git.ExactRefTarget(context.Background(), dir, ref)
	if err != nil {
		t.Fatal(err)
	}
	if terminal != nil {
		if !exists || anchored != first || terminal.verifiedHead != first || executor.waiting {
			t.Fatalf("cancelled with verified head %q and anchor %q, want both %s", terminal.verifiedHead, anchored, first)
		}
		return
	}
	if !executor.waiting {
		t.Fatal("a refused cancel must leave the gate answerable")
	}
	// The gate is still parked, so the operator can ask for one more repair,
	// here one that rewrites the head. Its head must be preservable.
	if err := os.Remove(filepath.Join(dir, ".git", "hooks", "reference-transaction")); err != nil {
		t.Fatal(err)
	}
	execGit(t, dir, "commit", "--amend", "-m", "later repair")
	later, err := git.HeadSHA(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := custody.PreserveRecoveryHead(context.Background(), dir, run.ID, later); err != nil {
		t.Fatalf("the refused cancel left %s at %s, so a later repair cannot be preserved: %v", ref, anchored, err)
	}
}
