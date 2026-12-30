package pipeline

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/custody"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/scm"
	"github.com/kunchenguid/no-mistakes/internal/types"
	"modernc.org/sqlite"
)

func TestExecutor_TerminalHeadGitBudgetStartsAfterRunRead(t *testing.T) {
	database, p, run, _ := setupTest(t)
	dir := t.TempDir()
	initGitRepo(t, dir)
	published, err := git.HeadSHA(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunHeadSHA(run.ID, published); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunPublication(run.ID, db.PushBinding{HeadSHA: published, TargetKind: "upstream", TargetFingerprint: "test", Ref: "refs/heads/feature"}); err != nil {
		t.Fatal(err)
	}
	execGit(t, dir, "checkout", "--detach")
	writeTestFile(t, dir, "repair.txt", "unpublished repair\n")
	execGit(t, dir, "add", "repair.txt")
	execGit(t, dir, "commit", "-m", "unpublished repair")
	head, err := git.HeadSHA(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	releaseRead := sync.OnceFunc(func() { close(release) })
	var enteredOnce sync.Once
	function := "nm_hold_run_" + run.ID
	if err := sqlite.RegisterScalarFunction(function, 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
		enteredOnce.Do(func() { close(entered) })
		<-release
		return int64(1), nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	database, err = db.Open(p.DB())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	control, err := sql.Open("sqlite", p.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	if _, err := control.Exec(`ALTER TABLE runs RENAME TO recorded_runs`); err != nil {
		t.Fatal(err)
	}
	if _, err := control.Exec(`CREATE VIEW runs AS SELECT * FROM recorded_runs WHERE ` + function + `() = 1`); err != nil {
		t.Fatal(err)
	}
	executor := NewExecutor(database, p, nil, nil, nil, nil)
	executor.workDir = dir
	type result struct {
		head     string
		verified bool
	}
	done := make(chan result, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		observed, verified := executor.reconcileTerminalRunHead(run)
		done <- result{observed, verified}
	}()
	t.Cleanup(func() {
		releaseRead()
		<-finished
	})
	select {
	case <-entered:
	case got := <-done:
		t.Fatalf("verification ended before the controlled database read: %+v", got)
	case <-time.After(10 * time.Second):
		t.Fatal("terminalization did not reach the controlled database read")
	}
	waitCtx, cancel := context.WithTimeout(context.Background(), terminalHeadTimeout)
	<-waitCtx.Done()
	cancel()
	releaseRead()
	select {
	case got := <-done:
		if !got.verified || got.head != head {
			t.Fatalf("database contention consumed the Git budget: %+v, want preserved %s", got, head)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("terminalization did not finish after releasing the database read")
	}
	anchored, exists, err := git.DirectRefTarget(context.Background(), dir, custody.RecoveryRef(run.ID))
	if err != nil || !exists || anchored != head {
		t.Fatalf("unpublished detached repair was not anchored: target=%q, exists=%v, error=%v", anchored, exists, err)
	}
}

func TestExecutor_ParkedCancelSavesReasonBeforeClearingPark(t *testing.T) {
	database, p, run, repo := setupTest(t)
	dir := t.TempDir()
	initGitRepo(t, dir)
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
	step, err := database.InsertStepResult(run.ID, types.StepReview)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.StartStep(step.ID); err != nil {
		t.Fatal(err)
	}
	if err := database.ParkStepForApproval(run.ID, step.ID, types.StepStatusAwaitingApproval, 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	control, err := sql.Open("sqlite", p.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	for _, statement := range []string{
		`CREATE TABLE park_clear_observations (step_status TEXT, step_error TEXT)`,
		`CREATE TRIGGER reject_terminal_cancel BEFORE UPDATE OF status ON runs WHEN NEW.status = 'cancelled' BEGIN SELECT RAISE(FAIL, 'cancel transaction rejected'); END`,
		`CREATE TRIGGER observe_park_clear BEFORE UPDATE OF awaiting_agent_since ON runs WHEN OLD.awaiting_agent_since IS NOT NULL AND NEW.awaiting_agent_since IS NULL BEGIN INSERT INTO park_clear_observations SELECT status, error FROM step_results WHERE id = '` + step.ID + `'; END`,
	} {
		if _, err := control.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	executor := NewExecutor(database, p, nil, nil, nil, nil)
	executor.workDir = dir
	err = executor.cancelParkedRunOnTerminalPR(run, repo, &parkedPRTerminal{step: types.StepReview, state: scm.PRStateClosed, stepResultID: step.ID, verifiedHead: head})
	if err == nil || !strings.Contains(err.Error(), "cancel transaction rejected") {
		t.Fatalf("the cancellation transaction must fail: %v", err)
	}
	var count int
	if err := control.QueryRow(`SELECT COUNT(*) FROM park_clear_observations`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("want one committed park-clear observation: count=%d, error=%v", count, err)
	}
	var status string
	var reason sql.NullString
	if err := control.QueryRow(`SELECT step_status, step_error FROM park_clear_observations`).Scan(&status, &reason); err != nil {
		t.Fatal(err)
	}
	if status != string(types.StepStatusFailed) || !reason.Valid || !strings.HasPrefix(reason.String, "cancel run after its PR was closed:") {
		t.Fatalf("clearing the park must already have a durable failed-step custody reason: status=%q, reason=%+v", status, reason)
	}
	recorded, err := database.GetRun(run.ID)
	if err != nil || recorded.AwaitingAgentSince != nil {
		t.Fatalf("fallback must still clear the park after saving its reason: run=%+v, error=%v", recorded, err)
	}
}
