package pipeline

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/scm"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// prObserverStep stands in for the CI step's parked-gate PR read.
type prObserverStep struct {
	name        types.StepName
	observation atomic.Pointer[ParkedPRObservation]
	calls       atomic.Int64
	readErr     error
}

func (s *prObserverStep) Name() types.StepName { return s.name }
func (s *prObserverStep) Execute(*StepContext) (*StepOutcome, error) {
	return &StepOutcome{}, nil
}
func (s *prObserverStep) ObserveParkedGatePR(*StepContext) (ParkedPRObservation, error) {
	s.calls.Add(1)
	if got := s.observation.Load(); got != nil {
		return *got, nil
	}
	if s.readErr != nil {
		return ParkedPRObservation{}, s.readErr
	}
	return ParkedPRObservation{}, errors.New("provider unavailable")
}

// parkOnlyStep parks at an ordinary gate and reconciles nothing itself.
type parkOnlyStep struct{ name types.StepName }

func (s parkOnlyStep) Name() types.StepName { return s.name }
func (s parkOnlyStep) Execute(*StepContext) (*StepOutcome, error) {
	return &StepOutcome{
		NeedsApproval: true,
		Findings:      `{"findings":[{"id":"review-1","severity":"warning","description":"needs a decision","action":"ask-user"}],"summary":"waiting"}`,
	}, nil
}

// TestExecutor_RecoveredNonCIGateEndsWhenThePRMergedElsewhere covers the
// daemon-restart half of issue #1914: a Review gate restored from the database
// whose PR merged at a head the run never validated must end cancelled, with
// the PR state recorded, instead of resuming its park forever.
func TestExecutor_RecoveredNonCIGateEndsWhenThePRMergedElsewhere(t *testing.T) {
	database, p, run, repo := setupTest(t)
	dir := t.TempDir()
	initGitRepo(t, dir)
	execGit(t, dir, "commit", "--allow-empty", "-m", "unpublished CI repair")
	head, err := git.HeadSHA(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunHeadSHA(run.ID, head); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunStatus(run.ID, types.RunRunning); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunPRURL(run.ID, "https://gitlab.com/test/repo/-/merge_requests/42"); err != nil {
		t.Fatal(err)
	}
	recordParkedPRRound(t, database, run.ID)
	review, err := database.InsertStepResult(run.ID, types.StepReview)
	if err != nil {
		t.Fatal(err)
	}
	ci, err := database.InsertStepResult(run.ID, types.StepCI)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.StartStep(review.ID); err != nil {
		t.Fatal(err)
	}
	findings := `{"findings":[{"id":"review-1","severity":"warning","description":"needs a decision","action":"ask-user"}],"summary":"waiting"}`
	if err := database.SetStepFindings(review.ID, findings); err != nil {
		t.Fatal(err)
	}
	if _, err := database.InsertReviewStepRound(review.ID, 1, "initial", &findings, nil, run.HeadSHA, 10); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateStepStatusWithDuration(review.ID, types.StepStatusAwaitingApproval, 10); err != nil {
		t.Fatal(err)
	}
	if err := database.SetRunAwaitingAgent(run.ID); err != nil {
		t.Fatal(err)
	}
	run, err = database.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}

	observer := &prObserverStep{name: types.StepCI}
	observer.observation.Store(&ParkedPRObservation{State: scm.PRStateMerged})
	exec := NewExecutor(database, p, nil, nil, []Step{parkOnlyStep{name: types.StepReview}, newPassStep(types.StepPR), observer}, nil)
	exec.SetGateReconcileTimings(10*time.Millisecond, time.Second)

	done := make(chan error, 1)
	go func() { done <- exec.Resume(context.Background(), run, repo, dir) }()
	select {
	case err := <-done:
		if err == nil || err.Error() != types.RunCancelReasonPRMergedUnvalidated {
			t.Fatalf("Resume() error = %v, want %q", err, types.RunCancelReasonPRMergedUnvalidated)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("recovered review gate did not end after its PR merged")
	}

	got, err := database.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != types.RunCancelled || got.Error == nil || *got.Error != types.RunCancelReasonPRMergedUnvalidated || got.PRState == nil || *got.PRState != "merged" || got.AwaitingAgentSince != nil {
		t.Fatalf("recovered run = status %s error %v pr_state %v awaiting %v", got.Status, got.Error, got.PRState, got.AwaitingAgentSince)
	}
	if got.TerminalHeadVerifiedAt == nil || got.HeadSHA != head {
		t.Fatalf("recovered terminal custody = %+v", got)
	}
	if anchor, err := git.Run(context.Background(), dir, "rev-parse", "refs/no-mistakes/recover/"+run.ID); err != nil || anchor != head {
		t.Fatalf("recovered repair anchor = %q, %v, want %s", anchor, err, head)
	}
	for _, id := range []string{review.ID, ci.ID} {
		step, err := database.GetStepResult(id)
		if err != nil {
			t.Fatal(err)
		}
		if step.Status != types.StepStatusSkipped {
			t.Fatalf("step %s = %s, want skipped", step.StepName, step.Status)
		}
	}
}

// TestExecutor_ParkedGatePRObservationScope pins where the new check does not
// apply: a run with no PR yet, and a step that reconciles its own gate (CI),
// never consult the observer.
func TestExecutor_ParkedGatePRObservationScope(t *testing.T) {
	t.Run("no PR URL", func(t *testing.T) {
		database, p, run, repo := setupTest(t)
		observer := &prObserverStep{name: types.StepCI}
		observer.observation.Store(&ParkedPRObservation{State: scm.PRStateClosed})
		exec := NewExecutor(database, p, nil, nil, []Step{parkOnlyStep{name: types.StepReview}, observer}, nil)
		exec.SetGateReconcileTimings(5*time.Millisecond, time.Second)

		done := make(chan error, 1)
		go func() { done <- exec.Execute(context.Background(), run, repo, t.TempDir()) }()
		waitForStepStatus(t, database, run.ID, types.StepReview, types.StepStatusAwaitingApproval)
		time.Sleep(50 * time.Millisecond)
		if calls := observer.calls.Load(); calls != 0 {
			t.Fatalf("observer called %d times for a run with no PR", calls)
		}
		if err := exec.Respond(types.StepReview, types.ActionAbort, nil); err != nil {
			t.Fatal(err)
		}
		<-done
	})
	t.Run("self-reconciling CI gate", func(t *testing.T) {
		database, p, run, repo := setupTest(t)
		if err := database.UpdateRunPRURL(run.ID, "https://github.com/test/repo/pull/42"); err != nil {
			t.Fatal(err)
		}
		run, _ = database.GetRun(run.ID)
		observer := &prObserverStep{name: types.StepPR}
		observer.observation.Store(&ParkedPRObservation{State: scm.PRStateClosed})
		ci := &reconcilingApprovalStep{name: types.StepCI}
		exec := NewExecutor(database, p, nil, nil, []Step{observer, ci}, nil)
		exec.SetGateReconcileTimings(5*time.Millisecond, time.Second)

		done := make(chan error, 1)
		go func() { done <- exec.Execute(context.Background(), run, repo, t.TempDir()) }()
		waitForStepStatus(t, database, run.ID, types.StepCI, types.StepStatusAwaitingApproval)
		time.Sleep(50 * time.Millisecond)
		if calls := observer.calls.Load(); calls != 0 {
			t.Fatalf("observer called %d times for a CI gate that reconciles itself", calls)
		}
		if ci.calls.Load() == 0 {
			t.Fatal("CI gate never reconciled")
		}
		if err := exec.Respond(types.StepCI, types.ActionAbort, nil); err != nil {
			t.Fatal(err)
		}
		<-done
	})
}

func TestExecutor_ParkedMergeRequiresPublishedClosingReferences(t *testing.T) {
	database, p, run, _ := setupTest(t)
	if err := database.UpdateRunClosingIssueRefs(run.ID, []string{"1914"}); err != nil {
		t.Fatal(err)
	}
	observer := &prObserverStep{name: types.StepCI}
	observer.observation.Store(&ParkedPRObservation{State: scm.PRStateMerged, MergedAtRunHead: true})
	executor := NewExecutor(database, p, nil, nil, []Step{observer}, nil)
	dir := t.TempDir()
	initGitRepo(t, dir)
	bindParkedTestHead(t, executor, run, dir)
	sctx := &StepContext{Ctx: context.Background(), Run: run, WorkDir: dir}
	if observation, err := executor.observeParkedGatePR(context.Background(), observer, sctx); err == nil {
		t.Fatalf("unpublished --closes may not complete: %+v", observation)
	}
	pr, err := database.InsertStepResult(run.ID, types.StepPR)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateStepStatus(pr.ID, types.StepStatusCompleted); err != nil {
		t.Fatal(err)
	}
	if observation, err := executor.observeParkedGatePR(context.Background(), observer, sctx); err != nil || !observation.MergedAtRunHead {
		t.Fatalf("published --closes blocked merge: %+v, %v", observation, err)
	}
}

type fatalPRObserver struct{ parkOnlyStep }

func (fatalPRObserver) ObserveParkedGatePR(*StepContext) (ParkedPRObservation, error) {
	return ParkedPRObservation{}, fmt.Errorf("%w: malformed provider response", ErrFatalGateReconciliation)
}

func TestExecutor_ParkedPRFatalReadFailsTheGate(t *testing.T) {
	database, p, run, repo := setupTest(t)
	if err := database.UpdateRunPRURL(run.ID, "https://github.com/test/repo/pull/42"); err != nil {
		t.Fatal(err)
	}
	run, err := database.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	executor := NewExecutor(database, p, nil, nil, []Step{newPassStep(types.StepPR), fatalPRObserver{parkOnlyStep{name: types.StepReview}}}, nil)
	executor.SetGateReconcileTimings(time.Millisecond, time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	dir := t.TempDir()
	initGitRepo(t, dir)
	bindParkedTestHead(t, executor, run, dir)
	if err := executor.Execute(ctx, run, repo, dir); !errors.Is(err, ErrFatalGateReconciliation) {
		t.Fatalf("fatal read = %v", err)
	}
	persisted, err := database.GetRun(run.ID)
	if err != nil || persisted.Status != types.RunFailed {
		t.Fatalf("fatal read left run %+v, %v", persisted, err)
	}
}

type blockingFatalGateStep struct {
	parkOnlyStep
	started chan struct{}
	release chan struct{}
	fixed   atomic.Bool
}

func (s *blockingFatalGateStep) Execute(sctx *StepContext) (*StepOutcome, error) {
	if sctx.Fixing {
		s.fixed.Store(true)
		return &StepOutcome{}, nil
	}
	return s.parkOnlyStep.Execute(sctx)
}

func (s *blockingFatalGateStep) read(sctx *StepContext) error {
	close(s.started)
	select {
	case <-s.release:
	case <-sctx.Ctx.Done():
		return sctx.Ctx.Err()
	}
	return fmt.Errorf("%w: malformed provider response", ErrFatalGateReconciliation)
}

type blockingFatalPRObserver struct{ *blockingFatalGateStep }

func (s blockingFatalPRObserver) ObserveParkedGatePR(sctx *StepContext) (ParkedPRObservation, error) {
	return ParkedPRObservation{}, s.read(sctx)
}

type blockingFatalReconciler struct{ *blockingFatalGateStep }

func (s blockingFatalReconciler) ReconcileApprovalGate(sctx *StepContext) (bool, error) {
	return false, s.read(sctx)
}

func TestExecutor_AcceptedFixWinsFatalGateRead(t *testing.T) {
	for _, observer := range []bool{false, true} {
		t.Run(fmt.Sprintf("observer=%v", observer), func(t *testing.T) {
			database, p, run, repo := setupTest(t)
			if err := database.UpdateRunPRURL(run.ID, "https://github.com/test/repo/pull/42"); err != nil {
				t.Fatal(err)
			}
			run, err := database.GetRun(run.ID)
			if err != nil {
				t.Fatal(err)
			}
			gate := &blockingFatalGateStep{parkOnlyStep: parkOnlyStep{name: types.StepTest}, started: make(chan struct{}), release: make(chan struct{})}
			var step Step = blockingFatalReconciler{gate}
			if observer {
				step = blockingFatalPRObserver{gate}
			}
			executor := NewExecutor(database, p, nil, nil, []Step{newPassStep(types.StepPR), step}, nil)
			executor.SetGateReconcileTimings(time.Millisecond, 5*time.Second)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			dir := t.TempDir()
			initGitRepo(t, dir)
			bindParkedTestHead(t, executor, run, dir)
			done := make(chan error, 1)
			go func() { done <- executor.Execute(ctx, run, repo, dir) }()
			select {
			case <-gate.started:
			case <-time.After(5 * time.Second):
				t.Fatal("provider read did not start")
			}
			if err := executor.Respond(types.StepTest, types.ActionFix, []string{"review-1"}); err != nil {
				t.Fatal(err)
			}
			close(gate.release)
			select {
			case err := <-done:
				if err != nil || !gate.fixed.Load() {
					t.Fatalf("accepted fix discarded: fixed=%v error=%v", gate.fixed.Load(), err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("accepted fix did not finish")
			}
		})
	}
}

func TestExecutor_ParkedTerminalWriteFailureClearsGate(t *testing.T) {
	for _, recovered := range []bool{false, true} {
		t.Run(fmt.Sprintf("recovered=%v", recovered), func(t *testing.T) {
			database, p, run, repo := setupTest(t)
			installRunStatusFailureTrigger(t, p.DB(), string(types.RunCancelled))
			if err := database.UpdateRunPRURL(run.ID, "https://github.com/test/repo/pull/42"); err != nil {
				t.Fatal(err)
			}
			if recovered {
				if err := database.UpdateRunStatus(run.ID, types.RunRunning); err != nil {
					t.Fatal(err)
				}
				recordParkedPRRound(t, database, run.ID)
				review, err := database.InsertStepResult(run.ID, types.StepReview)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := database.InsertStepResult(run.ID, types.StepCI); err != nil {
					t.Fatal(err)
				}
				if err := database.StartStep(review.ID); err != nil {
					t.Fatal(err)
				}
				outcome, _ := (parkOnlyStep{name: types.StepReview}).Execute(nil)
				if _, err := database.InsertReviewStepRound(review.ID, 1, "initial", &outcome.Findings, nil, run.HeadSHA, 12); err != nil {
					t.Fatal(err)
				}
				if err := database.ParkStepForApproval(run.ID, review.ID, types.StepStatusAwaitingApproval, 0, 12, &outcome.Findings); err != nil {
					t.Fatal(err)
				}
			}
			run, err := database.GetRun(run.ID)
			if err != nil {
				t.Fatal(err)
			}
			observer := &prObserverStep{name: types.StepCI}
			observer.observation.Store(&ParkedPRObservation{State: scm.PRStateClosed})
			events := &eventCollector{}
			executionSteps := []Step{newPassStep(types.StepPR), parkOnlyStep{name: types.StepReview}, observer}
			if recovered {
				executionSteps = []Step{parkOnlyStep{name: types.StepReview}, newPassStep(types.StepPR), observer}
			}
			executor := NewExecutor(database, p, nil, nil, executionSteps, events.handler)
			executor.SetGateReconcileTimings(10*time.Millisecond, time.Second)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			workDir := t.TempDir()
			initGitRepo(t, workDir)
			bindParkedTestHead(t, executor, run, workDir)
			if recovered {
				err = executor.Resume(ctx, run, repo, workDir)
			} else {
				err = executor.Execute(ctx, run, repo, workDir)
			}
			if err == nil || !strings.Contains(err.Error(), "injected status write failure") {
				t.Fatalf("terminal write failure = %v", err)
			}
			got, err := database.GetRun(run.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != types.RunFailed || got.AwaitingAgentSince != nil || got.ParkedMS <= 0 {
				t.Fatalf("phantom parked run after write failure: %+v", got)
			}
			steps, err := database.GetStepsByRun(run.ID)
			if err != nil {
				t.Fatal(err)
			}
			if steps[0].Status != types.StepStatusFailed || steps[0].Error == nil {
				t.Fatalf("phantom parked step: %+v", steps[0])
			}
			failedEvent := false
			for _, event := range events.all() {
				if event.Type == ipc.EventStepCompleted && event.StepName != nil && *event.StepName == types.StepReview && event.Status != nil && *event.Status == string(types.StepStatusFailed) {
					failedEvent = true
				}
			}
			if !failedEvent {
				t.Fatal("no failed step event after terminal write rollback")
			}
			if err := executor.Respond(types.StepReview, types.ActionApprove, nil); err == nil {
				t.Fatal("failed gate still accepts responses")
			}
		})
	}
}

func TestExecutor_ParkedPRPreservesDirtyWorktrees(t *testing.T) {
	for _, change := range []string{"staged", "unstaged", "untracked", "ignored-submodule"} {
		for _, result := range []string{"closed", "merged", "fatal"} {
			t.Run(change+"/"+result, func(t *testing.T) {
				database, p, run, _ := setupTest(t)
				dir := t.TempDir()
				initGitRepo(t, dir)
				observer := &prObserverStep{name: types.StepCI}
				observation := ParkedPRObservation{State: scm.PRStateClosed}
				if result == "merged" {
					observation = ParkedPRObservation{State: scm.PRStateMerged, MergedAtRunHead: true}
				}
				if result == "fatal" {
					observer.readErr = fmt.Errorf("%w: malformed response", ErrFatalGateReconciliation)
				} else {
					observer.observation.Store(&observation)
				}
				path := filepath.Join(dir, "README.md")
				if change == "untracked" {
					path = filepath.Join(dir, "test-repair.txt")
				}
				if change == "ignored-submodule" {
					submodule := t.TempDir()
					initGitRepo(t, submodule)
					execGit(t, dir, "-c", "protocol.file.allow=always", "submodule", "add", submodule, "dependency")
					execGit(t, dir, "commit", "-am", "add dependency")
					execGit(t, dir, "config", "submodule.dependency.ignore", "all")
					path = filepath.Join(dir, "dependency", "README.md")
				}
				if err := os.WriteFile(path, []byte("uncommitted repair\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				if change == "staged" {
					execGit(t, dir, "add", "README.md")
				}
				executor := NewExecutor(database, p, nil, nil, []Step{observer}, nil)
				got, err := executor.observeParkedGatePR(context.Background(), observer, &StepContext{Ctx: context.Background(), Run: run, WorkDir: dir})
				if err == nil || errors.Is(err, ErrFatalGateReconciliation) || got.State != "" {
					t.Fatalf("dirty worktree may not settle the gate: %+v, %v", got, err)
				}
				if contents, err := os.ReadFile(path); err != nil || string(contents) != "uncommitted repair\n" {
					t.Fatalf("repair contents = %q, %v", contents, err)
				}
			})
		}
	}
}

func TestExecutor_ParkedPRRespectsReviewQuestions(t *testing.T) {
	for _, findings := range []string{
		fmt.Sprintf(`{"findings":[{"id":"q1","category":%q,"description":"question","action":"ask-user"}]}`, types.FindingCategoryReviewQuestion),
		`{"findings":[{"id":"review-questions-unreadable","description":"history incomplete","action":"ask-user"}]}`,
	} {
		database, p, run, _ := setupTest(t)
		recordParkedPRRound(t, database, run.ID)
		prURL := "https://github.com/test/repo/pull/42"
		run.PRURL = &prURL
		observer := &prObserverStep{name: types.StepCI}
		observer.observation.Store(&ParkedPRObservation{State: scm.PRStateMerged, MergedAtRunHead: true})
		executor := NewExecutor(database, p, nil, nil, []Step{observer}, nil)
		if got := executor.parkedGatePRObserver(parkOnlyStep{name: types.StepReview}, &StepContext{Run: run}, findings); got != nil {
			t.Fatalf("question gate admitted terminal observation: %s", findings)
		}
	}
}

func TestExecutor_ParkedPRWarningOmitsProviderPayload(t *testing.T) {
	database, p, run, _ := setupTest(t)
	recordParkedPRRound(t, database, run.ID)
	prURL := "https://github.com/test/repo/pull/42"
	run.PRURL = &prURL
	observer := &prObserverStep{name: types.StepCI, readErr: errors.New("private MR title and description")}
	executor := NewExecutor(database, p, nil, nil, []Step{observer}, nil)
	executor.waiting = true
	executor.waitingStep = types.StepReview
	logs := make(chan string, 1)
	sctx := &StepContext{Run: run, Log: func(line string) { logs <- line }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, _, err := executor.waitForApprovalOrReconcile(ctx, parkOnlyStep{name: types.StepReview}, sctx, "", true)
		done <- err
	}()
	select {
	case line := <-logs:
		if strings.Contains(line, "private") || !strings.Contains(line, "error type") || !strings.Contains(line, "could not check the PR") {
			t.Fatalf("unsafe or uninformative warning: %q", line)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no warning from completed provider read")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("parked gate did not stop")
	}
}

func recordParkedPRRound(t *testing.T, database *db.DB, runID string) {
	t.Helper()
	pr, err := database.InsertStepResult(runID, types.StepPR)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.InsertStepRound(pr.ID, 1, "initial", nil, nil, 1); err != nil {
		t.Fatal(err)
	}
}

func bindParkedTestHead(t *testing.T, executor *Executor, run *db.Run, dir string) {
	t.Helper()
	head, err := git.HeadSHA(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := executor.db.UpdateRunHeadSHA(run.ID, head); err != nil {
		t.Fatal(err)
	}
	run.HeadSHA = head
	executor.workDir = dir
}

func TestExecutor_ParkedPRRequiresThisRunsBinding(t *testing.T) {
	database, p, run, _ := setupTest(t)
	prURL := "https://github.com/test/repo/pull/42"
	run.PRURL = &prURL
	observer := &prObserverStep{name: types.StepCI}
	executor := NewExecutor(database, p, nil, nil, []Step{observer}, nil)
	sctx := &StepContext{Run: run}
	step := parkOnlyStep{name: types.StepReview}
	if executor.parkedGatePRObserver(step, sctx, "") != nil {
		t.Fatal("an inherited URL admitted a new run")
	}
	recordParkedPRRound(t, database, run.ID)
	if executor.parkedGatePRObserver(step, sctx, "") == nil {
		t.Fatal("this run's completed PR round did not admit its observer")
	}
	if err := database.ResetStepsFrom(run.ID, types.StepReview.Order()); err != nil {
		t.Fatal(err)
	}
	if executor.parkedGatePRObserver(step, sctx, "") == nil {
		t.Fatal("CI restart discarded the run's PR binding")
	}
}

func TestExecutor_ParkedPRCustodyFailurePreservesTheGate(t *testing.T) {
	for _, fatal := range []bool{false, true} {
		t.Run(fmt.Sprintf("fatal=%v", fatal), func(t *testing.T) {
			database, p, run, _ := setupTest(t)
			dir := t.TempDir()
			initGitRepo(t, dir)
			execGit(t, dir, "update-ref", "refs/no-mistakes/recover/"+run.ID, "HEAD")
			execGit(t, dir, "commit", "--allow-empty", "-m", "unpublished repair")
			observer := &prObserverStep{name: types.StepCI}
			if fatal {
				observer.readErr = fmt.Errorf("%w: provider failed", ErrFatalGateReconciliation)
			} else {
				observer.observation.Store(&ParkedPRObservation{State: scm.PRStateClosed})
			}
			executor := NewExecutor(database, p, nil, nil, []Step{observer}, nil)
			bindParkedTestHead(t, executor, run, dir)
			observation, err := executor.observeParkedGatePR(context.Background(), observer, &StepContext{Ctx: context.Background(), Run: run, WorkDir: dir})
			if err == nil || errors.Is(err, ErrFatalGateReconciliation) || observation.State != "" {
				t.Fatalf("failed custody allowed cleanup: %+v, %v", observation, err)
			}
		})
	}
}

func TestExecutor_ParkedPRFatalErrorOmitsProviderPayload(t *testing.T) {
	database, p, run, _ := setupTest(t)
	dir := t.TempDir()
	initGitRepo(t, dir)
	observer := &prObserverStep{name: types.StepCI, readErr: fmt.Errorf("%w: private credential and provider response", ErrFatalGateReconciliation)}
	executor := NewExecutor(database, p, nil, nil, []Step{observer}, nil)
	bindParkedTestHead(t, executor, run, dir)
	_, err := executor.observeParkedGatePR(context.Background(), observer, &StepContext{Ctx: context.Background(), Run: run, WorkDir: dir})
	if !errors.Is(err, ErrFatalGateReconciliation) || strings.Contains(err.Error(), "private") || !strings.Contains(err.Error(), "observe parked PR") {
		t.Fatalf("unsafe fatal error: %v", err)
	}
}

func TestExecutor_ParkedMergeSkipReasonReachesEvents(t *testing.T) {
	database, p, run, repo := setupTest(t)
	dir := t.TempDir()
	initGitRepo(t, dir)
	events := &eventCollector{}
	executor := NewExecutor(database, p, nil, nil, nil, events.handler)
	bindParkedTestHead(t, executor, run, dir)
	if err := database.UpdateRunStatus(run.ID, types.RunRunning); err != nil {
		t.Fatal(err)
	}
	review, err := database.InsertStepResult(run.ID, types.StepReview)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.ParkStepForApproval(run.ID, review.ID, types.StepStatusAwaitingApproval, 0, 1, nil); err != nil {
		t.Fatal(err)
	}
	if err := executor.endRunOnTerminalPR(run, repo, &parkedPRTerminal{step: types.StepReview, stepResultID: review.ID, observation: ParkedPRObservation{State: scm.PRStateMerged, MergedAtRunHead: true}}); err != nil {
		t.Fatal(err)
	}
	event := events.find(ipc.EventStepCompleted, types.StepReview)
	if event == nil || event.SkipReason == nil || *event.SkipReason != types.StepSkipReasonPRMergedWhileParked {
		t.Fatalf("merge skip reason missing from live event: %+v", event)
	}
	step, err := database.GetStepResult(review.ID)
	if err != nil || step.SkipReason == nil || *step.SkipReason != types.StepSkipReasonPRMergedWhileParked {
		t.Fatalf("merge skip reason missing from snapshot: %+v, %v", step, err)
	}
}
