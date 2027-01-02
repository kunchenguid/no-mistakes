package db

import (
	"path/filepath"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/types"
)

func TestAutomaticSkipReasonMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.sqlite")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	repo, _ := d.InsertRepo("/tmp/repo", "origin", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "head", "base")
	step, err := d.InsertStepResult(run.ID, types.StepCI)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.Exec("ALTER TABLE step_results DROP COLUMN skip_reason"); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	legacy, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := legacy.GetStepResult(step.ID)
	if err != nil || got.SkipReason != nil {
		t.Fatalf("legacy read = %+v, %v", got, err)
	}
	_ = legacy.Close()
	d, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.CompleteSkippedStep(step.ID, 0, 12, "ci.log", "provider unavailable"); err != nil {
		t.Fatal(err)
	}
	got, err = d.GetStepResult(step.ID)
	if err != nil || got.Status != types.StepStatusSkipped || got.SkipReason == nil || *got.SkipReason != "provider unavailable" {
		t.Fatalf("migrated skip = %+v, %v", got, err)
	}
	if err := d.CompleteStep(step.ID, 0, 15, "ci.log"); err != nil {
		t.Fatal(err)
	}
	got, err = d.GetStepResult(step.ID)
	if err != nil || got.SkipReason != nil {
		t.Fatalf("completed step retained automatic skip cause: %+v, %v", got, err)
	}
}

func TestGetStepResult_LegacyBabysitStepName(t *testing.T) {
	d := openTestDB(t)
	repo, err := d.InsertRepo("/tmp/repo", "git@github.com:test/repo.git", "main")
	if err != nil {
		t.Fatalf("insert repo: %v", err)
	}
	run, err := d.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}
	_, err = d.sql.Exec(
		`INSERT INTO step_results (id, run_id, step_name, step_order, status) VALUES (?, ?, ?, ?, ?)`,
		"step1", run.ID, "babysit", 7, types.StepStatusPending,
	)
	if err != nil {
		t.Fatalf("insert legacy step result: %v", err)
	}

	step, err := d.GetStepResult("step1")
	if err != nil {
		t.Fatalf("get step result: %v", err)
	}
	if step == nil {
		t.Fatal("expected step result")
	}
	if step.StepName != types.StepCI {
		t.Fatalf("step name = %q, want %q", step.StepName, types.StepCI)
	}
}

func TestStepInsertAndGet(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")

	step, err := d.InsertStepResult(run.ID, types.StepReview)
	if err != nil {
		t.Fatalf("insert step: %v", err)
	}
	if step.ID == "" {
		t.Fatal("expected non-empty ID")
	}
	if step.StepName != types.StepReview {
		t.Errorf("step name = %q, want %q", step.StepName, types.StepReview)
	}
	if step.StepOrder != types.StepReview.Order() {
		t.Errorf("step order = %d, want %d", step.StepOrder, types.StepReview.Order())
	}
	if step.Status != types.StepStatusPending {
		t.Errorf("status = %q, want %q", step.Status, types.StepStatusPending)
	}

	got, err := d.GetStepResult(step.ID)
	if err != nil {
		t.Fatalf("get step: %v", err)
	}
	if got.StepName != types.StepReview {
		t.Errorf("step name = %q, want %q", got.StepName, types.StepReview)
	}
}

func TestStepsByRun(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")

	// insert in reverse order to verify ordering
	d.InsertStepResult(run.ID, types.StepLint)
	d.InsertStepResult(run.ID, types.StepReview)
	d.InsertStepResult(run.ID, types.StepTest)

	steps, err := d.GetStepsByRun(run.ID)
	if err != nil {
		t.Fatalf("get steps: %v", err)
	}
	if len(steps) != 3 {
		t.Fatalf("got %d steps, want 3", len(steps))
	}
	// should be in execution order
	if steps[0].StepName != types.StepReview {
		t.Errorf("first step = %q, want review", steps[0].StepName)
	}
	if steps[1].StepName != types.StepTest {
		t.Errorf("second step = %q, want test", steps[1].StepName)
	}
	if steps[2].StepName != types.StepLint {
		t.Errorf("third step = %q, want lint", steps[2].StepName)
	}
}

func TestStartStep(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	step, _ := d.InsertStepResult(run.ID, types.StepReview)

	if err := d.StartStep(step.ID); err != nil {
		t.Fatalf("start step: %v", err)
	}
	got, _ := d.GetStepResult(step.ID)
	if got.Status != types.StepStatusRunning {
		t.Errorf("status = %q, want %q", got.Status, types.StepStatusRunning)
	}
	if got.StartedAt == nil {
		t.Error("expected non-nil started_at")
	}
	if got.RoundStartedAt == nil {
		t.Error("expected non-nil round_started_at")
	}
	if got.LastActivityAt == nil {
		t.Error("expected non-nil last_activity_at")
	}
	if got.LastActivity == nil || *got.LastActivity != "step started" {
		t.Errorf("last_activity = %v, want step started", got.LastActivity)
	}
}

func TestStartStepFixRoundResetsRoundClockAndUpdatesLimit(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	step, _ := d.InsertStepResult(run.ID, types.StepReview)

	const stepStarted = int64(123)
	const priorAutoFixLimit = 1
	if _, err := d.sql.Exec(`UPDATE step_results SET started_at = ?, round_started_at = ?, auto_fix_limit = ? WHERE id = ?`, stepStarted, stepStarted, priorAutoFixLimit, step.ID); err != nil {
		t.Fatal(err)
	}
	if err := d.SetStepOverrideReason(step.ID, "approved over failure"); err != nil {
		t.Fatal(err)
	}
	if err := d.StartStepFixRound(step.ID, 2); err != nil {
		t.Fatalf("start fix round: %v", err)
	}
	got, err := d.GetStepResult(step.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != types.StepStatusFixing {
		t.Errorf("status = %q, want %q", got.Status, types.StepStatusFixing)
	}
	if got.StartedAt == nil || *got.StartedAt != stepStarted {
		t.Errorf("started_at = %v, want preserved %d", got.StartedAt, stepStarted)
	}
	if got.RoundStartedAt == nil || *got.RoundStartedAt == stepStarted {
		t.Errorf("round_started_at = %v, want reset", got.RoundStartedAt)
	}
	if got.AutoFixLimit == nil || *got.AutoFixLimit != 2 {
		t.Errorf("auto-fix limit = %v, want newly configured 2 instead of prior %d", got.AutoFixLimit, priorAutoFixLimit)
	}
	if got.OverrideReason != nil {
		t.Errorf("override reason = %q, want nil", *got.OverrideReason)
	}
}

func TestStepActivity(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	step, _ := d.InsertStepResult(run.ID, types.StepReview)

	if err := d.StartStep(step.ID); err != nil {
		t.Fatalf("start step: %v", err)
	}
	pid := 12345
	if _, err := d.SetStepAgentActivity(step.ID, "codex started pid=12345", &pid); err != nil {
		t.Fatalf("set agent activity: %v", err)
	}
	got, _ := d.GetStepResult(step.ID)
	if got.AgentPID == nil || *got.AgentPID != pid {
		t.Fatalf("agent_pid = %v, want %d", got.AgentPID, pid)
	}
	if got.LastActivity == nil || *got.LastActivity != "codex started pid=12345" {
		t.Fatalf("last_activity = %v, want codex start", got.LastActivity)
	}

	if _, err := d.TouchStepActivity(step.ID, "log: still working"); err != nil {
		t.Fatalf("touch activity: %v", err)
	}
	got, _ = d.GetStepResult(step.ID)
	if got.AgentPID == nil || *got.AgentPID != pid {
		t.Fatalf("touch should preserve agent_pid, got %v", got.AgentPID)
	}
	if got.LastActivity == nil || *got.LastActivity != "log: still working" {
		t.Fatalf("last_activity = %v, want log activity", got.LastActivity)
	}

	if _, err := d.SetStepAgentActivity(step.ID, "codex exited pid=12345 status=success", nil); err != nil {
		t.Fatalf("clear agent activity: %v", err)
	}
	got, _ = d.GetStepResult(step.ID)
	if got.AgentPID != nil {
		t.Fatalf("agent_pid = %v, want nil after exit", *got.AgentPID)
	}
}

func TestCompleteStep(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	step, _ := d.InsertStepResult(run.ID, types.StepReview)

	if err := d.CompleteStep(step.ID, 0, 1500, "/logs/run-1/review.log"); err != nil {
		t.Fatalf("complete step: %v", err)
	}
	got, _ := d.GetStepResult(step.ID)
	if got.Status != types.StepStatusCompleted {
		t.Errorf("status = %q, want %q", got.Status, types.StepStatusCompleted)
	}
	if got.ExitCode == nil || *got.ExitCode != 0 {
		t.Errorf("exit code = %v, want 0", got.ExitCode)
	}
	if got.DurationMS == nil || *got.DurationMS != 1500 {
		t.Errorf("duration = %v, want 1500", got.DurationMS)
	}
	if got.LogPath == nil || *got.LogPath != "/logs/run-1/review.log" {
		t.Errorf("log path = %v, want /logs/run-1/review.log", got.LogPath)
	}
	if got.CompletedAt == nil {
		t.Error("expected non-nil completed_at")
	}
}

func TestCompleteStepWithStatus(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	step, _ := d.InsertStepResult(run.ID, types.StepReview)

	if err := d.SetStepOverrideReason(step.ID, "approved over failure"); err != nil {
		t.Fatal(err)
	}
	if err := d.CompleteStepWithStatus(step.ID, types.StepStatusSkipped, 0, 1500, "/logs/run-1/review.log"); err != nil {
		t.Fatalf("complete step with status: %v", err)
	}
	got, _ := d.GetStepResult(step.ID)
	if got.Status != types.StepStatusSkipped {
		t.Errorf("status = %q, want %q", got.Status, types.StepStatusSkipped)
	}
	if got.ExitCode == nil || *got.ExitCode != 0 {
		t.Errorf("exit code = %v, want 0", got.ExitCode)
	}
	if got.DurationMS == nil || *got.DurationMS != 1500 {
		t.Errorf("duration = %v, want 1500", got.DurationMS)
	}
	if got.LogPath == nil || *got.LogPath != "/logs/run-1/review.log" {
		t.Errorf("log path = %v, want /logs/run-1/review.log", got.LogPath)
	}
	if got.CompletedAt == nil {
		t.Error("expected non-nil completed_at")
	}
	if got.OverrideReason != nil {
		t.Errorf("override reason = %q, want nil", *got.OverrideReason)
	}
}

func TestResetStepsFromPreservesSkippedSteps(t *testing.T) {
	d := openTestDB(t)
	repo, err := d.InsertRepo("/tmp/gate", "https://example.com/repo.git", "main")
	if err != nil {
		t.Fatal(err)
	}
	run, err := d.InsertRun(repo.ID, "main", "abc123", "def456")
	if err != nil {
		t.Fatal(err)
	}
	review, err := d.InsertStepResult(run.ID, types.StepReview)
	if err != nil {
		t.Fatal(err)
	}
	push, err := d.InsertStepResult(run.ID, types.StepPush)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.CompleteStepWithStatus(review.ID, types.StepStatusCompleted, 0, 10, ""); err != nil {
		t.Fatal(err)
	}
	if err := d.SetStepOverrideReason(review.ID, "approved over failure"); err != nil {
		t.Fatal(err)
	}
	if err := d.CompleteStepWithStatus(push.ID, types.StepStatusSkipped, 0, 0, ""); err != nil {
		t.Fatal(err)
	}

	if err := d.ResetStepsFrom(run.ID, types.StepReview.Order()); err != nil {
		t.Fatal(err)
	}

	gotReview, err := d.GetStepResult(review.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotReview.Status != types.StepStatusPending {
		t.Fatalf("review status = %s, want %s", gotReview.Status, types.StepStatusPending)
	}
	if gotReview.OverrideReason != nil {
		t.Fatalf("review override reason = %q, want nil", *gotReview.OverrideReason)
	}
	gotPush, err := d.GetStepResult(push.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotPush.Status != types.StepStatusSkipped {
		t.Fatalf("push status = %s, want %s", gotPush.Status, types.StepStatusSkipped)
	}
}

func TestUpdateStepStatusWithDuration(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	step, _ := d.InsertStepResult(run.ID, types.StepTest)

	if err := d.UpdateStepStatusWithDuration(step.ID, types.StepStatusAwaitingApproval, 1200); err != nil {
		t.Fatalf("update step status with duration: %v", err)
	}

	got, _ := d.GetStepResult(step.ID)
	if got.Status != types.StepStatusAwaitingApproval {
		t.Errorf("status = %q, want %q", got.Status, types.StepStatusAwaitingApproval)
	}
	if got.DurationMS == nil || *got.DurationMS != 1200 {
		t.Fatalf("duration_ms = %v, want 1200", got.DurationMS)
	}
}

func TestParkStepForApproval_FindingsFailureRollsBackGate(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/tmp/findings-atomic", "https://example.com/repo.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "head", "base")
	step, _ := d.InsertStepResult(run.ID, types.StepReview)
	if _, err := d.sql.Exec(`
		CREATE TRIGGER fail_findings_update
		BEFORE UPDATE OF findings_json ON step_results
		BEGIN
			SELECT RAISE(FAIL, 'findings write failed');
		END
	`); err != nil {
		t.Fatal(err)
	}
	findings := `{"items":[{"id":"review-1"}]}`

	if err := d.ParkStepForApproval(run.ID, step.ID, types.StepStatusAwaitingApproval, 7, 100, &findings); err == nil {
		t.Fatal("expected findings persistence failure")
	}
	gotStep, err := d.GetStepResult(step.ID)
	if err != nil {
		t.Fatal(err)
	}
	gotRun, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotStep.Status != types.StepStatusPending || gotStep.FindingsJSON != nil {
		t.Fatalf("step was partially parked: %#v", gotStep)
	}
	if gotRun.AwaitingAgentSince != nil {
		t.Fatal("run was marked awaiting agent after findings persistence failed")
	}
}

func TestCompleteReviewStepIsAtomic(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/tmp/review-atomic", "https://example.com/repo.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "head", "base")
	step, _ := d.InsertStepResult(run.ID, types.StepReview)
	if err := d.StartStep(step.ID); err != nil {
		t.Fatal(err)
	}

	if err := d.CompleteReviewStep(step.ID, "missing-run", "approved", 0, 10, "review.log"); err == nil {
		t.Fatal("expected missing run to roll back review completion")
	}
	gotStep, _ := d.GetStepResult(step.ID)
	if gotStep.Status != types.StepStatusRunning || gotStep.CompletedAt != nil {
		t.Fatalf("failed transaction partially completed review: %#v", gotStep)
	}
	gotRun, _ := d.GetRun(run.ID)
	if gotRun.ReviewApprovedHeadSHA != nil {
		t.Fatalf("failed transaction created review authority: %#v", gotRun.ReviewApprovedHeadSHA)
	}

	if err := d.CompleteReviewStep(step.ID, run.ID, "approved", 0, 10, "review.log"); err != nil {
		t.Fatal(err)
	}
	gotStep, _ = d.GetStepResult(step.ID)
	gotRun, _ = d.GetRun(run.ID)
	if gotStep.Status != types.StepStatusCompleted || gotRun.ReviewApprovedHeadSHA == nil || *gotRun.ReviewApprovedHeadSHA != "approved" {
		t.Fatalf("atomic review completion = step %#v run %#v", gotStep, gotRun)
	}
}

func TestFailStep(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	step, _ := d.InsertStepResult(run.ID, types.StepReview)

	if err := d.FailStep(step.ID, "agent crashed", 1500); err != nil {
		t.Fatalf("fail step: %v", err)
	}
	got, _ := d.GetStepResult(step.ID)
	if got.Status != types.StepStatusFailed {
		t.Errorf("status = %q, want %q", got.Status, types.StepStatusFailed)
	}
	if got.Error == nil || *got.Error != "agent crashed" {
		t.Errorf("error = %v, want %q", got.Error, "agent crashed")
	}
	if got.DurationMS == nil || *got.DurationMS != 1500 {
		t.Errorf("duration_ms = %v, want 1500", got.DurationMS)
	}
}

func TestSetStepFindings(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	step, _ := d.InsertStepResult(run.ID, types.StepReview)

	findings := `[{"severity":"warning","message":"unused variable"}]`
	if err := d.SetStepFindings(step.ID, findings); err != nil {
		t.Fatalf("set findings: %v", err)
	}
	got, _ := d.GetStepResult(step.ID)
	if got.FindingsJSON == nil || *got.FindingsJSON != findings {
		t.Errorf("findings = %v, want %q", got.FindingsJSON, findings)
	}
}

func TestClearStepFindings(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	step, _ := d.InsertStepResult(run.ID, types.StepReview)

	findings := `[{"severity":"warning","message":"unused variable"}]`
	if err := d.SetStepFindings(step.ID, findings); err != nil {
		t.Fatalf("set findings: %v", err)
	}
	if err := d.ClearStepFindings(step.ID); err != nil {
		t.Fatalf("clear findings: %v", err)
	}

	got, _ := d.GetStepResult(step.ID)
	if got.FindingsJSON != nil {
		t.Errorf("findings = %v, want nil", got.FindingsJSON)
	}
}

func TestUpdateStepStatus(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	step, _ := d.InsertStepResult(run.ID, types.StepReview)

	if err := d.UpdateStepStatus(step.ID, types.StepStatusAwaitingApproval); err != nil {
		t.Fatalf("update status: %v", err)
	}
	got, _ := d.GetStepResult(step.ID)
	if got.Status != types.StepStatusAwaitingApproval {
		t.Errorf("status = %q, want %q", got.Status, types.StepStatusAwaitingApproval)
	}
}

// A custom gate shares its anchor's step_order, so a run holds duplicate sort
// keys for the first time. Executor.recoveredGate matches these rows to the
// executor's step list POSITIONALLY, and SQLite does not define the order of
// rows with equal keys, so without a tie-break every parked run in a
// gates-configured repository could become unrecoverable. Step ids are
// monotonic ULIDs, so id order is insertion - that is, execution - order.
func TestGetStepsByRun_OrdersEqualStepOrderRowsDeterministically(t *testing.T) {
	d := openTestDB(t)
	repo, err := d.InsertRepo("/tmp/repo", "git@github.com:test/repo.git", "main")
	if err != nil {
		t.Fatalf("insert repo: %v", err)
	}
	run, err := d.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}

	gate := types.CustomGateStepName(types.StepReview, "arch-fitness")
	if gate.Order() != types.StepReview.Order() {
		t.Fatalf("gate order = %d, want the anchor's %d", gate.Order(), types.StepReview.Order())
	}
	// Insert the gate row FIRST, with the LATER id. Physical (rowid) order and
	// id order therefore disagree, so a query relying on SQLite's undefined tie
	// order returns the gate ahead of the anchor it actually ran after.
	for _, row := range []struct {
		id   string
		name types.StepName
	}{
		{"01000000000000000000000002", gate},
		{"01000000000000000000000001", types.StepReview},
	} {
		if _, err := d.sql.Exec(
			`INSERT INTO step_results (id, run_id, step_name, step_order, status) VALUES (?, ?, ?, ?, ?)`,
			row.id, run.ID, row.name, row.name.Order(), types.StepStatusPending,
		); err != nil {
			t.Fatalf("insert step result %s: %v", row.name, err)
		}
	}

	steps, err := d.GetStepsByRun(run.ID)
	if err != nil {
		t.Fatalf("get steps by run: %v", err)
	}
	got := make([]types.StepName, 0, len(steps))
	for _, s := range steps {
		got = append(got, s.StepName)
	}
	want := []types.StepName{types.StepReview, gate}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("step order = %v, want %v", got, want)
	}
}

// The production insertion path must produce the same answer: a gate comes
// back immediately after the anchor it runs after.
func TestGetStepsByRun_PlacesAGateAfterItsAnchor(t *testing.T) {
	d := openTestDB(t)
	repo, err := d.InsertRepo("/tmp/repo", "git@github.com:test/repo.git", "main")
	if err != nil {
		t.Fatalf("insert repo: %v", err)
	}
	run, err := d.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}

	sequence := []types.StepName{
		types.StepReview,
		types.CustomGateStepName(types.StepReview, "arch-fitness"),
		types.CustomGateStepName(types.StepReview, "budget"),
		types.StepTest,
	}
	for _, name := range sequence {
		if _, err := d.InsertStepResult(run.ID, name); err != nil {
			t.Fatalf("insert step result %s: %v", name, err)
		}
	}

	steps, err := d.GetStepsByRun(run.ID)
	if err != nil {
		t.Fatalf("get steps by run: %v", err)
	}
	if len(steps) != len(sequence) {
		t.Fatalf("step count = %d, want %d", len(steps), len(sequence))
	}
	for i, want := range sequence {
		if steps[i].StepName != want {
			t.Fatalf("step %d = %q, want %q", i, steps[i].StepName, want)
		}
	}
}

func TestGetStepsByRun_ReadOnlyToleratesPreActivityColumns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.sqlite")
	d, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	repo, err := d.InsertRepo("/tmp/repo", "git@github.com:test/repo.git", "main")
	if err != nil {
		t.Fatalf("insert repo: %v", err)
	}
	run, err := d.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}
	if _, err := d.InsertStepResult(run.ID, types.StepReview); err != nil {
		t.Fatalf("insert step: %v", err)
	}
	for _, column := range []string{"last_activity_at", "last_activity", "agent_pid", "auto_fix_limit"} {
		if _, err := d.sql.Exec(`ALTER TABLE step_results DROP COLUMN ` + column); err != nil {
			t.Fatalf("drop %s: %v", column, err)
		}
	}
	d.Close()

	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatalf("open read-only: %v", err)
	}
	defer ro.Close()
	steps, err := ro.GetStepsByRun(run.ID)
	if err != nil {
		t.Fatalf("get steps by run: %v", err)
	}
	if len(steps) != 1 || steps[0].StepName != types.StepReview {
		t.Fatalf("steps = %+v, want the review step", steps)
	}
	if steps[0].LastActivityAt != nil || steps[0].AgentPID != nil || steps[0].AutoFixLimit != nil {
		t.Fatalf("missing columns must read as NULL: %+v", steps[0])
	}
}
