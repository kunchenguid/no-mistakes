//go:build !windows

package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/custody"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/scm"
	"github.com/kunchenguid/no-mistakes/internal/testgit"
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

func TestExecutor_ParkedGateSettlesWriteAfterItsOwnDeadline(t *testing.T) {
	database, p, run, _ := setupTest(t)
	dir := t.TempDir()
	initGitRepo(t, dir)
	head, err := git.HeadSHA(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunHeadSHA(run.ID, head); err != nil {
		t.Fatal(err)
	}
	landed, release := holdRecoveryRefWrite(t, dir, custody.RecoveryRef(run.ID))
	defer release()
	executor := NewExecutor(database, p, nil, nil, nil, nil)
	executor.workDir = dir
	executor.waiting = true
	executor.waitingStep = types.StepReview
	result := make(chan *parkedPRTerminal, 1)
	go func() {
		result <- executor.checkParkedGatePR(context.Background(), deadlinePRObserver{}, findingsParkStep{name: types.StepReview}, &StepContext{Run: run})
	}()
	select {
	case <-landed:
	case terminal := <-result:
		t.Fatalf("check ended before publishing the ref: %v", terminal)
	case <-time.After(15 * time.Second):
		t.Fatal("recovery write did not reach the committed hook")
	}
	select {
	case terminal := <-result:
		if terminal == nil || terminal.verifiedHead != head || executor.waiting {
			t.Fatalf("a published exact ref must settle cancellation after the write deadline: %+v", terminal)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("recovery write did not finish at its own deadline")
	}
}

func TestExecutor_ParkedGateDoesNotRetryARefLockFailure(t *testing.T) {
	database, p, run, _ := setupTest(t)
	dir := t.TempDir()
	initGitRepo(t, dir)
	head, err := git.HeadSHA(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	ref := custody.RecoveryRef(run.ID)
	lock := filepath.Join(dir, ".git", filepath.FromSlash(ref)+".lock")
	if err := os.MkdirAll(filepath.Dir(lock), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	realGit, err := testgit.RealGit()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	writes := filepath.Join(bin, "writes")
	t.Setenv("NM_TEST_REAL_GIT", realGit)
	t.Setenv("NM_TEST_REF_LOCK", lock)
	t.Setenv("NM_TEST_REF_WRITES", writes)
	script := "#!/bin/sh\ncase \" $* \" in *' update-ref '*)\n printf x >> \"$NM_TEST_REF_WRITES\"\n \"$NM_TEST_REAL_GIT\" \"$@\"\n result=$?\n rm -f \"$NM_TEST_REF_LOCK\"\n exit $result\n ;; esac\nexec \"$NM_TEST_REAL_GIT\" \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	executor := NewExecutor(database, p, nil, nil, nil, nil)
	executor.workDir = dir
	executor.waiting = true
	claimed, err := executor.claimGateForTerminalPR(context.Background(), func(context.Context) error { return nil }, func() error {
		return executor.pinParkedRunHead(context.Background(), run, head)
	})
	if err == nil || claimed || !executor.waiting {
		t.Fatalf("a failed write must leave the gate parked: claimed=%v, error=%v", claimed, err)
	}
	attempts, err := os.ReadFile(writes)
	if err != nil || string(attempts) != "x" {
		t.Fatalf("write attempts = %q, error = %v; want one", attempts, err)
	}
	if _, exists, err := git.ExactRefTarget(context.Background(), dir, ref); err != nil || exists {
		t.Fatalf("failed write left a recovery ref: exists=%v, error=%v", exists, err)
	}
}

// TestExecutor_PublishedPinReportedAsFailedDoesNotStrandALaterRepair: Git
// publishes the recovery ref, but the write and the check after it both report
// a failure. The gate stays parked, and the operator's next repair must be
// preservable.
func TestExecutor_PublishedPinReportedAsFailedDoesNotStrandALaterRepair(t *testing.T) {
	database, p, run, _ := setupTest(t)
	dir := t.TempDir()
	initGitRepo(t, dir)
	ctx := context.Background()
	head, err := git.HeadSHA(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	prURL := "https://github.com/test/repo/pull/42"
	run.PRURL, run.LastPushedSHA = &prURL, &run.BaseSHA
	if err := database.UpdateRunPRURL(run.ID, prURL); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunPublication(run.ID, db.PushBinding{HeadSHA: *run.LastPushedSHA, TargetKind: "upstream", TargetFingerprint: "test", Ref: "refs/heads/feature"}); err != nil {
		t.Fatal(err)
	}
	realGit, err := testgit.RealGit()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	failing := filepath.Join(bin, "failing")
	// Every Git command fails from the published write until the marker goes.
	script := "#!/bin/sh\n[ -e '" + failing + "' ] && exit 128\ncase \" $* \" in *' update-ref '*)\n [ -e '" + failing + ".done' ] && exec '" + realGit + "' \"$@\"\n '" + realGit + "' \"$@\"\n : > '" + failing + "'\n : > '" + failing + ".done'\n exit 128\n ;; esac\nexec '" + realGit + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	executor := NewExecutor(database, p, nil, nil, nil, nil)
	executor.workDir = dir
	executor.waiting = true
	claimed, err := executor.claimGateForTerminalPR(ctx, func(context.Context) error { return nil }, func() error {
		return executor.pinParkedRunHead(ctx, run, head)
	})
	if err == nil || claimed || !executor.waiting {
		t.Fatalf("an unverified write must leave the gate parked: claimed=%v, error=%v", claimed, err)
	}
	parkForFix(t, database, executor, run)
	if err := executor.Respond(types.StepReview, types.ActionFix, []string{"review-1"}); err == nil || !strings.Contains(err.Error(), "recovery ref") || !executor.waiting {
		t.Fatalf("Respond() = %v, waiting = %v; a fix must not start while the recovery ref cannot be read", err, executor.waiting)
	}
	if err := os.Remove(failing); err != nil {
		t.Fatal(err)
	}
	if anchored, exists, err := git.DirectRefTarget(ctx, dir, custody.RecoveryRef(run.ID)); err != nil || !exists || anchored != head {
		t.Fatalf("the fixture must have published the ref: %q, exists=%v, err=%v", anchored, exists, err)
	}
	if err := executor.Respond(types.StepReview, types.ActionFix, []string{"review-1"}); err != nil {
		t.Fatalf("the gate must accept the fix after Git works again: %v", err)
	}
	if _, _, err := executor.waitForApprovalOrReconcile(ctx, findingsParkStep{name: types.StepReview}, &StepContext{Run: run}, "", false); err != nil {
		t.Fatal(err)
	}
	execGit(t, dir, "commit", "--amend", "-m", "later repair")
	later, err := git.HeadSHA(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !executor.preserveUnpublishedTerminalHead(ctx, run, later) {
		t.Fatalf("the published ref at %s strands the later repair %s", head, later)
	}
}

// TestExecutor_AdvancingThePinNeverLeavesTheRunWithoutAnAnchor: the run head
// moved past the pinned commit, and Git rejects every ref write after the first
// two. The pin must move in one step, so a failure can never leave neither
// commit anchored.
func TestExecutor_AdvancingThePinNeverLeavesTheRunWithoutAnAnchor(t *testing.T) {
	database, p, run, _ := setupTest(t)
	dir := t.TempDir()
	initGitRepo(t, dir)
	ctx := context.Background()
	pinned, err := git.HeadSHA(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := custody.PreserveRecoveryHead(ctx, dir, run.ID, pinned); err != nil {
		t.Fatal(err)
	}
	execGit(t, dir, "commit", "--allow-empty", "-m", "later repair")
	later, err := git.HeadSHA(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	realGit, err := testgit.RealGit()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	writes := filepath.Join(bin, "writes")
	script := "#!/bin/sh\ncase \" $* \" in *' update-ref '*)\n printf x >> '" + writes + "'\n [ \"$(cat '" + writes + "')\" = xxx ] && exit 128\n ;; esac\nexec '" + realGit + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	executor := NewExecutor(database, p, nil, nil, nil, nil)
	executor.workDir = dir
	prURL := "https://github.com/test/repo/pull/42"
	run.PRURL, run.LastPushedSHA = &prURL, &run.BaseSHA
	preserved := executor.preserveUnpublishedTerminalHead(ctx, run, later)
	anchored, exists, err := git.DirectRefTarget(ctx, dir, custody.RecoveryRef(run.ID))
	if err != nil || !exists || !preserved || anchored != later {
		t.Fatalf("recovery ref = %q, exists=%v, preserved=%v, err=%v; want %s", anchored, exists, preserved, err, later)
	}
}

func TestExecutor_RecoveryRefDeleteTimeoutKeepsCustody(t *testing.T) {
	database, p, run, _ := setupTest(t)
	dir := t.TempDir()
	initGitRepo(t, dir)
	ctx := context.Background()
	head, err := git.HeadSHA(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	prURL := "https://github.com/test/repo/pull/42"
	run.PRURL = &prURL
	if err := database.UpdateRunPRURL(run.ID, prURL); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunPublication(run.ID, db.PushBinding{HeadSHA: head, TargetKind: "upstream", TargetFingerprint: "test", Ref: "refs/heads/feature"}); err != nil {
		t.Fatal(err)
	}
	if err := custody.PreserveRecoveryHead(ctx, dir, run.ID, head); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_COUNT", "0")
	landed := filepath.Join(t.TempDir(), "delete-landed")
	ref := custody.RecoveryRef(run.ID)
	hook := "#!/bin/sh\n[ \"$1\" = committed ] || exit 0\n" +
		"while read old new ref; do\n" +
		" [ \"$ref\" = '" + ref + "' ] && [ \"$new\" = '" + strings.Repeat("0", len(head)) + "' ] || continue\n" +
		" : > '" + landed + "'\n exec sleep 30\ndone\n"
	if err := os.WriteFile(filepath.Join(dir, ".git", "hooks", "reference-transaction"), []byte(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	executor := NewExecutor(database, p, nil, nil, nil, nil)
	executor.workDir = dir
	parkForFix(t, database, executor, run)
	done := make(chan error, 1)
	go func() { done <- executor.Respond(types.StepReview, types.ActionFix, []string{"review-1"}) }()
	deadline := time.Now().Add(terminalHeadTimeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(landed); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(landed); err != nil {
		t.Fatalf("delete did not reach the post-commit hook: %v", err)
	}
	select {
	case err := <-done:
		if err == nil || !executor.waiting {
			t.Fatalf("timed-out deletion must refuse the response: err=%v waiting=%v", err, executor.waiting)
		}
	case <-time.After(2 * terminalHeadTimeout):
		t.Fatal("response did not finish after the deletion timed out")
	}
	if anchored, exists, err := git.DirectRefTarget(ctx, dir, ref); err != nil || !exists || anchored != head {
		t.Fatalf("refused response lost custody: head=%q exists=%v err=%v", anchored, exists, err)
	}
	select {
	case response := <-executor.approvalCh:
		t.Fatalf("refused response was dispatched: %+v", response)
	default:
	}
}
