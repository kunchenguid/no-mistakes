package pipeline

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/ipc"

	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/scm"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// prObserverStep stands in for the CI step's parked-gate PR read and counts
// how often the executor asks.
type prObserverStep struct {
	name  types.StepName
	calls atomic.Int64
	err   error
}

func (s *prObserverStep) Name() types.StepName                       { return s.name }
func (s *prObserverStep) Execute(*StepContext) (*StepOutcome, error) { return &StepOutcome{}, nil }
func (s *prObserverStep) ObserveParkedGatePR(*StepContext) (scm.PRState, error) {
	s.calls.Add(1)
	if s.err != nil {
		return "", s.err
	}
	return scm.PRStateClosed, nil
}

// findingsParkStep parks at an ordinary gate with the given findings.
type findingsParkStep struct {
	name     types.StepName
	findings string
}

func (s findingsParkStep) Name() types.StepName { return s.name }
func (s findingsParkStep) Execute(*StepContext) (*StepOutcome, error) {
	return &StepOutcome{NeedsApproval: true, Findings: s.findings}, nil
}

const ordinaryParkFindings = `{"findings":[{"id":"review-1","severity":"warning","description":"needs a decision","action":"ask-user"}],"summary":"waiting"}`

type deadlinePRObserver struct{ expire bool }

func (o deadlinePRObserver) ObserveParkedGatePR(sctx *StepContext) (scm.PRState, error) {
	if o.expire {
		<-sctx.Ctx.Done()
	}
	return scm.PRStateClosed, nil
}

func TestExecutor_ParkedGatePRCustodySharesObservationDeadline(t *testing.T) {
	for _, expire := range []bool{false, true} {
		name := "within deadline"
		if expire {
			name = "observation exhausted deadline"
		}
		t.Run(name, func(t *testing.T) {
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
			executor := NewExecutor(database, p, nil, nil, nil, nil)
			executor.workDir = dir
			executor.waiting = true
			executor.waitingStep = types.StepReview
			executor.SetGateReconcileTimings(time.Second, time.Second)
			terminal := executor.checkParkedGatePR(context.Background(), deadlinePRObserver{expire: expire},
				findingsParkStep{name: types.StepReview}, &StepContext{Run: run})
			if expire {
				if terminal != nil || !executor.waiting || executor.waitingStep != types.StepReview {
					t.Fatal("an exhausted observation deadline must leave the gate parked")
				}
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				if _, verified := executor.reconcileTerminalRunHeadContext(ctx, run); verified {
					t.Fatal("head verification must honor the custody context cancellation")
				}
			} else if terminal == nil || terminal.verifiedHead != head || executor.waiting {
				t.Fatal("a clean preserved head within the deadline must allow cancellation")
			}
		})
	}
}

// TestExecutor_ParkedGatePRObservationScope pins where the #1914 check does
// not run, so those gates keep today's plain wait: a run with no PR, a PR URL
// this run never published to (an inherited URL), a gate with an open review
// question, and the CI gate, which keeps its own reconciliation unchanged.
func TestExecutor_ParkedGatePRObservationScope(t *testing.T) {
	cases := []struct {
		name     string
		prURL    bool
		pushed   bool
		parked   func(*prObserverStep) []Step
		gateStep types.StepName
	}{
		{name: "no PR URL", pushed: true, gateStep: types.StepReview, parked: func(o *prObserverStep) []Step {
			return []Step{findingsParkStep{name: types.StepReview, findings: ordinaryParkFindings}, o}
		}},
		{name: "inherited PR URL", prURL: true, gateStep: types.StepReview, parked: func(o *prObserverStep) []Step {
			return []Step{findingsParkStep{name: types.StepReview, findings: ordinaryParkFindings}, o}
		}},
		{name: "open review question", prURL: true, pushed: true, gateStep: types.StepReview, parked: func(o *prObserverStep) []Step {
			question := `{"findings":[{"id":"question-q1","severity":"warning","description":"Review question awaiting an answer: keep it?","action":"ask-user","category":"review-question"}],"summary":"one open question"}`
			return []Step{findingsParkStep{name: types.StepReview, findings: question}, o}
		}},
		{name: "self-reconciling CI gate", prURL: true, pushed: true, gateStep: types.StepCI, parked: func(o *prObserverStep) []Step {
			return []Step{o, &reconcilingApprovalStep{name: types.StepCI}}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			database, p, run, repo := setupTest(t)
			if tc.prURL {
				if err := database.UpdateRunPRURL(run.ID, "https://github.com/test/repo/pull/42"); err != nil {
					t.Fatal(err)
				}
			}
			if tc.pushed {
				if err := database.UpdateRunPublication(run.ID, db.PushBinding{HeadSHA: run.HeadSHA, TargetKind: "upstream", TargetFingerprint: "test", Ref: "refs/heads/feature"}); err != nil {
					t.Fatal(err)
				}
			}
			run, err := database.GetRun(run.ID)
			if err != nil {
				t.Fatal(err)
			}
			observerName := types.StepCI
			if tc.gateStep == types.StepCI {
				observerName = types.StepPR
			}
			observer := &prObserverStep{name: observerName}
			exec := NewExecutor(database, p, nil, nil, tc.parked(observer), nil)
			exec.SetGateReconcileTimings(5*time.Millisecond, time.Second)

			done := make(chan error, 1)
			go func() { done <- exec.Execute(context.Background(), run, repo, t.TempDir()) }()
			waitForStepStatus(t, database, run.ID, tc.gateStep, types.StepStatusAwaitingApproval)
			time.Sleep(60 * time.Millisecond)
			if calls := observer.calls.Load(); calls != 0 {
				t.Fatalf("observer called %d times; this gate must keep today's wait", calls)
			}
			if err := exec.Respond(tc.gateStep, types.ActionAbort, nil); err != nil {
				t.Fatal(err)
			}
			<-done
		})
	}
}

// startObservedParkedRun parks an ordinary Review gate on a run that pushed to
// its PR, with observer as the parked-gate PR observer.
func startObservedParkedRun(t *testing.T, observer *prObserverStep, configure func(*Executor)) (*Executor, *eventCollector, *db.DB, *db.Run, chan error) {
	t.Helper()
	database, p, run, repo := setupTest(t)
	if err := database.UpdateRunPRURL(run.ID, "https://github.com/test/repo/pull/42"); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunPublication(run.ID, db.PushBinding{HeadSHA: run.HeadSHA, TargetKind: "upstream", TargetFingerprint: "test", Ref: "refs/heads/feature"}); err != nil {
		t.Fatal(err)
	}
	run, err := database.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	events := &eventCollector{}
	exec := NewExecutor(database, p, nil, nil, []Step{findingsParkStep{name: types.StepReview, findings: ordinaryParkFindings}, observer}, events.handler)
	exec.SetGateReconcileTimings(5*time.Millisecond, 50*time.Millisecond)
	if configure != nil {
		configure(exec)
	}
	done := make(chan error, 1)
	go func() { done <- exec.Execute(context.Background(), run, repo, t.TempDir()) }()
	waitForStepStatus(t, database, run.ID, types.StepReview, types.StepStatusAwaitingApproval)
	return exec, events, database, run, done
}

// TestExecutor_ParkedGateStalledPreparationKeepsTheGateAnswerable: after a
// terminal PR read, work-preservation checks that stall in a call that ignores
// its context must not hold the gate past gate_reconcile_timeout.
func TestExecutor_ParkedGateStalledPreparationKeepsTheGateAnswerable(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	var stalls atomic.Int64
	observer := &prObserverStep{name: types.StepCI}
	exec, _, database, run, done := startObservedParkedRun(t, observer, func(e *Executor) {
		e.parkedPrepareHook = func(context.Context) {
			stalls.Add(1)
			<-release
		}
	})
	deadline := time.Now().Add(5 * time.Second)
	for stalls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if stalls.Load() == 0 {
		t.Fatal("work-preservation checks never started after the terminal PR read")
	}
	nextPolls := observer.calls.Load() + 5
	for observer.calls.Load() < nextPolls && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if observer.calls.Load() < nextPolls {
		t.Fatal("PR observation did not continue while preparation was stalled")
	}
	if got := stalls.Load(); got != 1 {
		t.Fatalf("started %d preservation workers while the first was stalled, want 1", got)
	}
	responded := make(chan error, 1)
	go func() { responded <- exec.Respond(types.StepReview, types.ActionAbort, nil) }()
	select {
	case err := <-responded:
		if err != nil {
			t.Fatalf("Respond() = %v; the gate must stay answerable", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("operator response blocked behind stalled work-preservation checks")
	}
	<-done
	got, err := database.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status == types.RunCancelled {
		t.Fatalf("run was cancelled although its work-preservation checks never finished: %v", got.Error)
	}
}

// TestExecutor_ParkedGatePRReadErrorsNeverLogProviderText: a provider error can
// carry a credential-bearing URL; the observer's warning names only the
// operation and an error class.
func TestExecutor_ParkedGatePRReadErrorsNeverLogProviderText(t *testing.T) {
	const secret = "https://user:s3cr3t-token@forge.example/pull/42"
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"raw provider error", errors.New("pr view returned " + secret), "read PR state: provider error"},
		{"named operation", &ParkedPRReadError{Op: "check provider availability", Err: errors.New(secret)}, "check provider availability: provider error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observer := &prObserverStep{name: types.StepCI, err: tc.err}
			exec, events, _, _, done := startObservedParkedRun(t, observer, nil)
			deadline := time.Now().Add(5 * time.Second)
			var logged string
			for time.Now().Before(deadline) && logged == "" {
				for _, ev := range events.all() {
					if ev.Type == ipc.EventLogChunk && ev.Content != nil && strings.Contains(*ev.Content, "could not check the PR") {
						logged = *ev.Content
					}
				}
				time.Sleep(5 * time.Millisecond)
			}
			if err := exec.Respond(types.StepReview, types.ActionAbort, nil); err != nil {
				t.Fatal(err)
			}
			<-done
			if !strings.Contains(logged, tc.want) {
				t.Fatalf("warning = %q, want it to contain %q", logged, tc.want)
			}
			for _, ev := range events.all() {
				if ev.Content != nil && strings.Contains(*ev.Content, "s3cr3t") {
					t.Fatalf("provider text reached the event stream: %q", *ev.Content)
				}
			}
		})
	}
}

func TestExecutor_ParkedGateKeepsPendingCherryPickSequencer(t *testing.T) {
	database, p, run, _ := setupTest(t)
	dir := t.TempDir()
	initGitRepo(t, dir)
	base, err := git.HeadSHA(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	execGit(t, dir, "checkout", "-b", "picks")
	writeTestFile(t, dir, "README.md", "first pick\n")
	execGit(t, dir, "commit", "-am", "first pick")
	first, err := git.HeadSHA(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dir, "second.txt", "remaining pick\n")
	execGit(t, dir, "add", "second.txt")
	execGit(t, dir, "commit", "-m", "remaining pick")
	second, err := git.HeadSHA(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	execGit(t, dir, "checkout", "-b", "target", base)
	writeTestFile(t, dir, "README.md", "target edit\n")
	execGit(t, dir, "commit", "-am", "target edit")
	if _, err := git.Run(context.Background(), dir, "cherry-pick", first, second); err == nil {
		t.Fatal("the first cherry-pick must conflict")
	}
	writeTestFile(t, dir, "README.md", "resolved first pick\n")
	execGit(t, dir, "add", "README.md")
	execGit(t, dir, "commit", "-m", "resolved first pick")
	if status, err := git.Run(context.Background(), dir, "status", "--porcelain"); err != nil || status != "" {
		t.Fatalf("the resolved pick must leave a clean checkout: status=%q, error=%v", status, err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "CHERRY_PICK_HEAD")); !os.IsNotExist(err) {
		t.Fatalf("the manual commit must clear CHERRY_PICK_HEAD: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "sequencer", "todo")); err != nil {
		t.Fatalf("the remaining pick must still be queued: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "second.txt")); !os.IsNotExist(err) {
		t.Fatalf("the second pick must not have run yet: %v", err)
	}
	head, err := git.HeadSHA(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunHeadSHA(run.ID, head); err != nil {
		t.Fatal(err)
	}
	executor := NewExecutor(database, p, nil, nil, nil, nil)
	executor.workDir = dir
	executor.waiting = true
	executor.waitingStep = types.StepReview
	var logs []string
	sctx := &StepContext{Run: run, Log: func(message string) { logs = append(logs, message) }}
	terminal := executor.checkParkedGatePR(context.Background(), deadlinePRObserver{}, findingsParkStep{name: types.StepReview}, sctx)
	if terminal != nil || !executor.waiting || !strings.Contains(strings.Join(logs, "\n"), "sequencer") {
		t.Fatalf("a pending sequence must keep the gate parked: terminal=%v, waiting=%v, logs=%v", terminal, executor.waiting, logs)
	}
	execGit(t, dir, "cherry-pick", "--continue")
	if content, err := os.ReadFile(filepath.Join(dir, "second.txt")); err != nil || string(content) != "remaining pick\n" {
		t.Fatalf("the pending pick must remain executable: content=%q, error=%v", content, err)
	}
	if terminal := executor.checkParkedGatePR(context.Background(), deadlinePRObserver{}, findingsParkStep{name: types.StepReview}, sctx); terminal == nil || executor.waiting {
		t.Fatal("the completed sequence must allow ordinary cancellation")
	}
}
