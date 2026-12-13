package db

import (
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/types"
)

func TestInsertReviewStepRoundPersistsNonAuthoritativeCandidate(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/tmp/review-round", "https://example.com/repo.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "head", "base")
	step, _ := d.InsertStepResult(run.ID, types.StepReview)
	const reviewedHead = "1111111111111111111111111111111111111111"
	if _, err := d.InsertReviewStepRound(step.ID, 1, "initial", nil, nil, reviewedHead, 10); err != nil {
		t.Fatal(err)
	}
	rounds, err := d.GetRoundsByStep(step.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rounds) != 1 || rounds[0].ReviewedHeadSHA == nil || *rounds[0].ReviewedHeadSHA != reviewedHead {
		t.Fatalf("reviewed candidate round = %#v", rounds)
	}
	gotRun, _ := d.GetRun(run.ID)
	if gotRun.ReviewApprovedHeadSHA != nil {
		t.Fatalf("round candidate granted approval authority: %#v", gotRun.ReviewApprovedHeadSHA)
	}
}

func TestReviewRoundPersistsExactReplayProvenance(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/tmp/review-provenance", "https://example.com/repo.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "reviewed", "base")
	step, _ := d.InsertStepResult(run.ID, types.StepReview)
	_, err := d.InsertReviewStepRoundWithProvenance(step.ID, 1, "auto_fix", nil, nil, "reviewed", "starting", "trusted", []byte("agent: claude\n"), []byte("ignore_patterns: ['vendor']\n"), 10)
	if err != nil {
		t.Fatal(err)
	}
	rounds, err := d.GetRoundsByStep(step.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := rounds[0]
	if got.StartingHeadSHA == nil || *got.StartingHeadSHA != "starting" || got.TrustedConfigSHA == nil || *got.TrustedConfigSHA != "trusted" || string(got.GlobalConfigYAML) != "agent: claude\n" || string(got.RepoConfigYAML) != "ignore_patterns: ['vendor']\n" {
		t.Fatalf("review provenance = %#v", got)
	}
}

func TestStepRoundInsertAndGet(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	step, _ := d.InsertStepResult(run.ID, types.StepReview)

	findings := `{"findings":[{"id":"review-1","severity":"warning","description":"unused var"}],"summary":"1 issue"}`
	r, err := d.InsertStepRound(step.ID, 1, "initial", &findings, nil, 1200)
	if err != nil {
		t.Fatalf("insert round: %v", err)
	}
	if r.ID == "" {
		t.Fatal("expected non-empty ID")
	}
	if r.StepResultID != step.ID {
		t.Errorf("step_result_id = %q, want %q", r.StepResultID, step.ID)
	}
	if r.Round != 1 {
		t.Errorf("round = %d, want 1", r.Round)
	}
	if r.Trigger != "initial" {
		t.Errorf("trigger = %q, want %q", r.Trigger, "initial")
	}
	if r.FindingsJSON == nil || *r.FindingsJSON != findings {
		t.Errorf("findings = %v, want %q", r.FindingsJSON, findings)
	}
	if r.DurationMS != 1200 {
		t.Errorf("duration_ms = %d, want 1200", r.DurationMS)
	}
	if r.CreatedAt == 0 {
		t.Error("expected non-zero created_at")
	}
	if r.SelectedFindingIDs != nil {
		t.Errorf("expected nil selected_finding_ids on fresh insert, got %v", r.SelectedFindingIDs)
	}
	if r.SelectionSource != nil {
		t.Errorf("expected nil selection_source on fresh insert, got %v", r.SelectionSource)
	}
	if r.FixSummary != nil {
		t.Errorf("expected nil fix_summary on non-fix round, got %v", r.FixSummary)
	}
}

func TestStepRoundNullFindings(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	step, _ := d.InsertStepResult(run.ID, types.StepTest)

	r, err := d.InsertStepRound(step.ID, 1, "initial", nil, nil, 500)
	if err != nil {
		t.Fatalf("insert round: %v", err)
	}
	if r.FindingsJSON != nil {
		t.Errorf("findings = %v, want nil", r.FindingsJSON)
	}
}

func TestGetRoundsByStep(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	step, _ := d.InsertStepResult(run.ID, types.StepLint)

	findings1 := `{"findings":[{"id":"lint-1","severity":"error","description":"missing check"}],"summary":"1 error"}`
	d.InsertStepRound(step.ID, 1, "initial", &findings1, nil, 800)
	fixSummary := "fix missing check"
	d.InsertStepRound(step.ID, 2, "auto_fix", nil, &fixSummary, 600)

	rounds, err := d.GetRoundsByStep(step.ID)
	if err != nil {
		t.Fatalf("get rounds: %v", err)
	}
	if len(rounds) != 2 {
		t.Fatalf("got %d rounds, want 2", len(rounds))
	}
	if rounds[0].Round != 1 {
		t.Errorf("first round = %d, want 1", rounds[0].Round)
	}
	if rounds[0].Trigger != "initial" {
		t.Errorf("first trigger = %q, want initial", rounds[0].Trigger)
	}
	if rounds[0].FindingsJSON == nil {
		t.Fatal("expected non-nil findings on round 1")
	}
	if rounds[0].FixSummary != nil {
		t.Errorf("expected nil fix_summary on initial round, got %v", rounds[0].FixSummary)
	}
	if rounds[1].Round != 2 {
		t.Errorf("second round = %d, want 2", rounds[1].Round)
	}
	if rounds[1].Trigger != "auto_fix" {
		t.Errorf("second trigger = %q, want auto_fix", rounds[1].Trigger)
	}
	if rounds[1].FindingsJSON != nil {
		t.Errorf("expected nil findings on round 2, got %v", rounds[1].FindingsJSON)
	}
	if rounds[1].FixSummary == nil || *rounds[1].FixSummary != fixSummary {
		t.Errorf("second fix_summary = %v, want %q", rounds[1].FixSummary, fixSummary)
	}
}

func TestGetRoundsByStepEmpty(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	step, _ := d.InsertStepResult(run.ID, types.StepPush)

	rounds, err := d.GetRoundsByStep(step.ID)
	if err != nil {
		t.Fatalf("get rounds: %v", err)
	}
	if len(rounds) != 0 {
		t.Errorf("got %d rounds, want 0", len(rounds))
	}
}

func TestStepFixSummaries(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	step, _ := d.InsertStepResult(run.ID, types.StepReview)

	findings := `{"findings":[{"id":"review-1","severity":"warning","description":"x"}],"summary":"1"}`
	d.InsertStepRound(step.ID, 1, "initial", &findings, nil, 100)
	s1 := "handle nil pointer in executor"
	d.InsertStepRound(step.ID, 2, "auto_fix", nil, &s1, 100)
	// Legacy fix round without a recorded summary still counts as a fix.
	d.InsertStepRound(step.ID, 3, "user_fix", nil, nil, 100)
	s2 := "tighten log path validation"
	d.InsertStepRound(step.ID, 4, "auto_fix", nil, &s2, 100)

	got, err := d.StepFixSummaries(step.ID)
	if err != nil {
		t.Fatalf("step fix summaries: %v", err)
	}
	want := []string{s1, "", s2}
	if len(got) != len(want) {
		t.Fatalf("got %d summaries %v, want %d %v", len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("summary[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestStepRoundStats(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	step, _ := d.InsertStepResult(run.ID, types.StepLint)

	findings := `{"findings":[{"id":"lint-1","action":"auto-fix","description":"missing check"}]}`
	round1, _ := d.InsertStepRound(step.ID, 1, "initial", &findings, nil, 800)
	selected := `["lint-1"]`
	if err := d.SetStepRoundSelection(round1.ID, &selected, RoundSelectionSourceAutoFix); err != nil {
		t.Fatalf("set selection: %v", err)
	}
	fixSummary := "fix missing check"
	d.InsertStepRound(step.ID, 2, "auto_fix", nil, &fixSummary, 600)

	stats, err := d.StepRoundStats(step.ID)
	if err != nil {
		t.Fatalf("step round stats: %v", err)
	}
	if stats.TotalRounds != 2 {
		t.Fatalf("total rounds = %d, want 2", stats.TotalRounds)
	}
	if stats.FixRounds != 1 {
		t.Fatalf("fix rounds = %d, want 1", stats.FixRounds)
	}
	if stats.AutoFixRounds != 1 {
		t.Fatalf("auto-fix rounds = %d, want 1", stats.AutoFixRounds)
	}
	if stats.LatestRound != 2 || stats.LatestTrigger != "auto_fix" {
		t.Fatalf("latest = round %d trigger %q, want round 2 auto_fix", stats.LatestRound, stats.LatestTrigger)
	}
	if !stats.SelectedForFix || !stats.AutoSelectedForFix {
		t.Fatalf("selection flags = selected %v auto %v, want both true", stats.SelectedForFix, stats.AutoSelectedForFix)
	}
}

func TestStepRoundStats_DeclinedSelectionIsNotPendingFix(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")

	t.Run("declined empty selection", func(t *testing.T) {
		run, _ := d.InsertRun(repo.ID, "declined", "abc", "def")
		step, _ := d.InsertStepResult(run.ID, types.StepReview)
		round, _ := d.InsertStepRound(step.ID, 1, "initial", nil, nil, 100)
		if err := d.SetStepRoundDeclined(round.ID); err != nil {
			t.Fatalf("set declined: %v", err)
		}

		stats, err := d.StepRoundStats(step.ID)
		if err != nil {
			t.Fatalf("step round stats: %v", err)
		}
		if stats.SelectedForFix || stats.AutoSelectedForFix || stats.PendingFixSource != "" {
			t.Fatalf("fix state = selected %v auto %v source %q, want no pending fix", stats.SelectedForFix, stats.AutoSelectedForFix, stats.PendingFixSource)
		}
	})

	t.Run("real selection", func(t *testing.T) {
		run, _ := d.InsertRun(repo.ID, "selected", "abc", "def")
		step, _ := d.InsertStepResult(run.ID, types.StepReview)
		round, _ := d.InsertStepRound(step.ID, 1, "initial", nil, nil, 100)
		selected := `["review-1"]`
		if err := d.SetStepRoundSelection(round.ID, &selected, RoundSelectionSourceUser); err != nil {
			t.Fatalf("set selection: %v", err)
		}

		stats, err := d.StepRoundStats(step.ID)
		if err != nil {
			t.Fatalf("step round stats: %v", err)
		}
		if !stats.SelectedForFix || stats.AutoSelectedForFix || stats.PendingFixSource != RoundSelectionSourceUser {
			t.Fatalf("fix state = selected %v auto %v source %q, want pending user fix", stats.SelectedForFix, stats.AutoSelectedForFix, stats.PendingFixSource)
		}
	})
}

func TestStepFixSummariesNoFixRounds(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	step, _ := d.InsertStepResult(run.ID, types.StepLint)
	d.InsertStepRound(step.ID, 1, "initial", nil, nil, 100)

	got, err := d.StepFixSummaries(step.ID)
	if err != nil {
		t.Fatalf("step fix summaries: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("got %v, want no summaries", got)
	}
}

func TestStepRoundCascadeDelete(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	step, _ := d.InsertStepResult(run.ID, types.StepReview)
	d.InsertStepRound(step.ID, 1, "initial", nil, nil, 100)

	if err := d.DeleteRepo(repo.ID); err != nil {
		t.Fatalf("delete repo: %v", err)
	}
	rounds, err := d.GetRoundsByStep(step.ID)
	if err != nil {
		t.Fatalf("get rounds after cascade: %v", err)
	}
	if len(rounds) != 0 {
		t.Errorf("got %d rounds after cascade delete, want 0", len(rounds))
	}
}

func TestSetStepRoundUserDecision(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	step, _ := d.InsertStepResult(run.ID, types.StepReview)

	findings := `{"findings":[{"id":"review-1","severity":"warning","description":"x"},{"id":"review-2","severity":"error","description":"y"}],"summary":"2"}`
	r, err := d.InsertStepRound(step.ID, 1, "initial", &findings, nil, 50)
	if err != nil {
		t.Fatalf("insert round: %v", err)
	}

	selected := `["review-1"]`
	userFindings := `{"findings":[{"id":"user-1","source":"user","description":"missing check"}]}`
	if err := d.SetStepRoundUserDecision(r.ID, &selected, RoundSelectionSourceUser, &userFindings); err != nil {
		t.Fatalf("set user decision: %v", err)
	}

	rounds, err := d.GetRoundsByStep(step.ID)
	if err != nil {
		t.Fatalf("get rounds: %v", err)
	}
	if len(rounds) != 1 {
		t.Fatalf("expected 1 round, got %d", len(rounds))
	}
	if rounds[0].SelectedFindingIDs == nil || *rounds[0].SelectedFindingIDs != selected {
		t.Errorf("selected_finding_ids = %v, want %q", rounds[0].SelectedFindingIDs, selected)
	}
	if rounds[0].SelectionSource == nil || *rounds[0].SelectionSource != RoundSelectionSourceUser {
		t.Errorf("selection_source = %v, want %q", rounds[0].SelectionSource, RoundSelectionSourceUser)
	}
	if rounds[0].UserFindingsJSON == nil || *rounds[0].UserFindingsJSON != userFindings {
		t.Errorf("user_findings_json = %v, want %q", rounds[0].UserFindingsJSON, userFindings)
	}

	if err := d.SetStepRoundUserDecision(r.ID, nil, RoundSelectionSourceUser, nil); err != nil {
		t.Fatalf("clear user decision: %v", err)
	}
	rounds, err = d.GetRoundsByStep(step.ID)
	if err != nil {
		t.Fatalf("get rounds: %v", err)
	}
	if rounds[0].SelectedFindingIDs != nil {
		t.Errorf("expected nil after clear, got %v", rounds[0].SelectedFindingIDs)
	}
	if rounds[0].SelectionSource != nil {
		t.Errorf("expected nil selection_source after clear, got %v", rounds[0].SelectionSource)
	}
	if rounds[0].UserFindingsJSON != nil {
		t.Errorf("expected nil user_findings_json after clear, got %v", rounds[0].UserFindingsJSON)
	}
}
