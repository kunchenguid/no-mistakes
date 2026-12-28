package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	toon "github.com/toon-format/toon-go"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/skill"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

func findingsJSON(t *testing.T, items []types.Finding, summary string) string {
	t.Helper()
	raw, err := types.MarshalFindingsJSON(types.Findings{Items: items, Summary: summary})
	if err != nil {
		t.Fatalf("marshal findings: %v", err)
	}
	return raw
}

func strptr(s string) *string { return &s }

func TestRunViewFromDBAwaitingStep(t *testing.T) {
	run := &db.Run{ID: "r1", Branch: "feature/x", HeadSHA: "abcdef1234567890", Status: types.RunRunning}
	steps := []*db.StepResult{
		{StepName: types.StepReview, Status: types.StepStatusCompleted},
		{StepName: types.StepTest, Status: types.StepStatusAwaitingApproval, FindingsJSON: strptr(`{"findings":[],"summary":"x"}`)},
	}
	rv := runViewFromDB(run, steps, nil)
	gate, ok := rv.awaitingStep()
	if !ok {
		t.Fatal("expected an awaiting step")
	}
	if gate.Name != string(types.StepTest) {
		t.Errorf("gate.Name = %q, want test", gate.Name)
	}
}

// TestRunViewFromDBCarriesCIOverrideReason pins that a completed run whose step
// recorded an approval override reads as passed-with-override on the DB-backed
// status path, matching the live IPC path. Regression: runViewFromDB used to
// drop step OverrideReason, so axi status reported a plain pass for an override.
func TestRunViewFromDBCarriesCIOverrideReason(t *testing.T) {
	run := &db.Run{ID: "r1", Branch: "feature/x", HeadSHA: "abcdef1234567890", Status: types.RunCompleted}
	steps := []*db.StepResult{
		{StepName: types.StepReview, Status: types.StepStatusCompleted},
		{StepName: types.StepTest, Status: types.StepStatusCompleted, OverrideReason: strptr("configured test command failed")},
		{StepName: types.StepCI, Status: types.StepStatusCompleted, OverrideReason: strptr("live checks still failing: required-check")},
	}
	rv := runViewFromDB(run, steps, nil)
	if rv.CIOverrideReason != "live checks still failing: required-check" {
		t.Errorf("CIOverrideReason = %q, want the step's override reason", rv.CIOverrideReason)
	}
	if got := outcomeForRun(rv); got != "passed-with-override" {
		t.Errorf("outcomeForRun = %q, want passed-with-override", got)
	}
}

func TestFindingsTally(t *testing.T) {
	rv := runView{Steps: []stepView{
		{FindingsJSON: findingsJSON(t, []types.Finding{
			{ID: "a", Action: types.ActionAskUser, Description: "x"},
			{ID: "b", Action: types.ActionAutoFix, Description: "y"},
			{ID: "c", Action: types.ActionNoOp, Description: "z"},
			{ID: "d", Action: types.ActionAskUser, Description: "w"},
		}, "s")},
	}}
	if got := rv.findingsTally(); got != "2 awaiting, 1 auto-fix, 1 info" {
		t.Errorf("findingsTally = %q", got)
	}

	empty := runView{Steps: []stepView{{}}}
	if got := empty.findingsTally(); got != "none" {
		t.Errorf("empty findingsTally = %q, want none", got)
	}
}

func TestTruncateDisclosesTotal(t *testing.T) {
	short := truncate("hello", 100)
	if short != "hello" {
		t.Errorf("short truncate changed value: %q", short)
	}
	long := truncate(strings.Repeat("x", 50), 10)
	if !strings.Contains(long, "truncated, 50 chars total") {
		t.Errorf("truncate did not disclose total: %q", long)
	}
	if !strings.HasPrefix(long, strings.Repeat("x", 10)) {
		t.Errorf("truncate did not keep the prefix: %q", long)
	}
}

func TestWriteRunObjectShape(t *testing.T) {
	rv := runView{
		ID:      "run-1",
		Branch:  "feature/x",
		Status:  string(types.RunRunning),
		HeadSHA: "abcdef1234567890",
		Steps: []stepView{
			{Name: "review", Status: "completed", DurationMS: 1200, FindingsJSON: findingsJSON(t, []types.Finding{{ID: "r1", Action: types.ActionNoOp, Description: "ok"}}, "s")},
			{Name: "test", Status: "awaiting_approval"},
		},
	}
	out := axiDoc(runObjectField(rv))

	for _, want := range []string{
		"run:\n",
		"  id: run-1\n",
		"  branch: feature/x\n",
		"  status: running\n",
		"  head: abcdef12\n",
		"  findings: 1 info\n",
		"  steps[2]{step,status,findings,duration_ms}:\n",
		"    review,completed,1,1200\n",
		"    test,awaiting_approval,0,0\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("run object missing %q in:\n%s", want, out)
		}
	}
}

func TestRunObjectRendersCombinedHousekeepingAttribution(t *testing.T) {
	rv := runView{
		ID:      "run-1",
		Branch:  "feature/x",
		Status:  string(types.RunRunning),
		HeadSHA: "abcdef1234567890",
		Steps: []stepView{{
			Name:       string(types.StepDocument),
			Status:     string(types.StepStatusCompleted),
			DurationMS: 173_000,
			WorkScope:  ipc.WorkScopeDocumentLintHousekeeping,
		}},
	}

	out := axiDoc(runObjectField(rv))
	for _, want := range []string{
		"shared_work[1]{attributed_to,scope,duration_ms}:\n",
		"document,document+lint housekeeping,173000\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("combined housekeeping attribution missing %q in:\n%s", want, out)
		}
	}
}

func TestRunObjectRendersAwaitingAgent(t *testing.T) {
	// Pin the clock so the parked duration is deterministic.
	restore := nowUnix
	nowUnix = func() int64 { return 1_000_000 }
	defer func() { nowUnix = restore }()

	parkedSince := int64(1_000_000 - 150) // 2m30s ago
	rv := runView{
		ID:                 "run-1",
		Branch:             "feature/x",
		Status:             string(types.RunRunning),
		HeadSHA:            "abcdef1234567890",
		AwaitingAgentSince: &parkedSince,
		Steps: []stepView{
			{Name: "review", Status: "awaiting_approval"},
		},
	}
	out := axiDoc(runObjectField(rv))
	if !strings.Contains(out, "awaiting_agent: parked 2m30s\n") {
		t.Errorf("run object missing parked signal in:\n%s", out)
	}
	// The signal sits right after status so one read distinguishes parked.
	if !strings.Contains(out, "status: running\n  awaiting_agent: parked 2m30s\n") {
		t.Errorf("awaiting_agent should follow status in:\n%s", out)
	}

	// A run that is not parked omits the signal entirely.
	rv.AwaitingAgentSince = nil
	if out := axiDoc(runObjectField(rv)); strings.Contains(out, "awaiting_agent") {
		t.Errorf("non-parked run should not render awaiting_agent in:\n%s", out)
	}

	// A terminal run never renders as parked even if a stale marker survives.
	rv.AwaitingAgentSince = &parkedSince
	rv.Status = string(types.RunCompleted)
	if out := axiDoc(runObjectField(rv)); strings.Contains(out, "awaiting_agent") {
		t.Errorf("terminal run should not render awaiting_agent in:\n%s", out)
	}
}

func TestRunObjectRendersActiveStepDiagnostics(t *testing.T) {
	restore := nowUnix
	nowUnix = func() int64 { return 1_000_000 }
	defer func() { nowUnix = restore }()

	started := int64(1_000_000 - 20*60)
	roundStarted := int64(1_000_000 - 30)
	last := int64(1_000_000 - 11*60)
	pid := 4242
	rv := runView{
		ID:      "run-1",
		Branch:  "feature/x",
		Status:  string(types.RunRunning),
		HeadSHA: "abcdef1234567890",
		Steps: []stepView{
			{
				Name:              "review",
				Status:            string(types.StepStatusFixing),
				StartedAt:         &started,
				RoundStartedAt:    &roundStarted,
				LastActivityAt:    &last,
				LastActivity:      "codex started pid=4242",
				AgentPID:          &pid,
				AutoFixRoundCount: 1,
				AutoFixLimit:      3,
				PendingFixSource:  db.RoundSelectionSourceAutoFix,
				QuietWarning:      10 * time.Minute,
			},
		},
	}
	out := axiDoc(runObjectField(rv))

	for _, want := range []string{
		"active_steps[1]{step,status,active_for,round_active_for,last_activity,agent_pid,round}:\n",
		"review,stalled,20m0s,30s",
		"quiet 11m0s ago: codex started pid=4242",
		`,"4242",auto-fix 1/3`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("active diagnostics missing %q in:\n%s", want, out)
		}
	}
}

func TestRunObjectKeepsWorkingActiveStepStatus(t *testing.T) {
	restore := nowUnix
	nowUnix = func() int64 { return 1_000_000 }
	defer func() { nowUnix = restore }()

	started := int64(1_000_000 - 20*60)
	last := int64(1_000_000 - 30)
	rv := runView{
		ID:      "run-1",
		Branch:  "feature/x",
		Status:  string(types.RunRunning),
		HeadSHA: "abcdef1234567890",
		Steps: []stepView{{
			Name:           "review",
			Status:         string(types.StepStatusRunning),
			StartedAt:      &started,
			LastActivityAt: &last,
			QuietWarning:   10 * time.Minute,
		}},
	}
	out := axiDoc(runObjectField(rv))
	if !strings.Contains(out, "review,running,20m0s") {
		t.Fatalf("fresh active step should retain its working status:\n%s", out)
	}
	if strings.Contains(out, "review,stalled,") {
		t.Fatalf("fresh active step must not be labeled stalled:\n%s", out)
	}
}

func TestActiveRowsUseOneClockAtQuietBoundary(t *testing.T) {
	restore := nowUnix
	defer func() { nowUnix = restore }()
	last, now := int64(1000), int64(1599)
	nowUnix = func() int64 {
		defer func() { now++ }()
		return now
	}
	rv := runView{Steps: []stepView{{
		Name: "review", Status: "fixing", LastActivityAt: &last, QuietWarning: 10 * time.Minute,
	}}}
	row := rv.activeRows()[0]
	if row.Status != "fixing" || row.LastActivity != "9m59s ago" {
		t.Fatalf("before threshold: got %#v", row)
	}
	row = rv.activeRows()[0]
	if row.Status != "stalled" || row.LastActivity != "quiet 10m0s ago" {
		t.Fatalf("at threshold: got %#v", row)
	}
}

func TestActiveRowsRespectCIReadiness(t *testing.T) {
	last := time.Now().Add(-time.Hour).Unix()
	rv := runView{CIReady: true, Steps: []stepView{{
		Name: "ci", Status: "running", LastActivityAt: &last, QuietWarning: 10 * time.Minute,
	}}}
	if row := rv.activeRows()[0]; row.Status != "running" || strings.HasPrefix(row.LastActivity, "quiet ") {
		t.Fatalf("ready CI should not be flagged as stalled: %#v", row)
	}
	rv.CIReady = false
	if row := rv.activeRows()[0]; row.Status != "stalled" || !strings.HasPrefix(row.LastActivity, "quiet ") {
		t.Fatalf("non-ready CI should use normal stall presentation: %#v", row)
	}
}

func TestRunObjectRendersLegacyActiveStepWithoutRoundClock(t *testing.T) {
	restore := nowUnix
	nowUnix = func() int64 { return 1_000_000 }
	defer func() { nowUnix = restore }()

	started := int64(1_000_000 - 2*60)
	rv := runView{
		ID:      "legacy-run",
		Branch:  "feature/legacy",
		Status:  string(types.RunRunning),
		HeadSHA: "abcdef1234567890",
		Steps: []stepView{{
			Name:      "review",
			Status:    string(types.StepStatusRunning),
			StartedAt: &started,
		}},
	}

	out := axiDoc(runObjectField(rv))
	if !strings.Contains(out, `review,running,2m0s,"",unknown,"",starting`) {
		t.Fatalf("legacy active step should retain its step clock and leave the unavailable round clock blank:\n%s", out)
	}
}

func TestStatusRendersCurrentAutoFixAttemptWithPersistedLimit(t *testing.T) {
	database := openTestDB(t)
	repo, err := database.InsertRepo(t.TempDir(), "origin", "main")
	if err != nil {
		t.Fatalf("insert repo: %v", err)
	}
	run, err := database.InsertRun(repo.ID, "feature/current", "abcdef1234567890", "base")
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}
	if err := database.UpdateRunStatus(run.ID, types.RunRunning); err != nil {
		t.Fatalf("mark run running: %v", err)
	}
	step, err := database.InsertStepResult(run.ID, types.StepReview)
	if err != nil {
		t.Fatalf("insert step: %v", err)
	}
	if err := database.UpdateStepStatus(step.ID, types.StepStatusFixing); err != nil {
		t.Fatalf("mark step fixing: %v", err)
	}
	if err := database.SetStepAutoFixLimit(step.ID, 2); err != nil {
		t.Fatalf("set auto-fix limit: %v", err)
	}
	findings := findingsJSON(t, []types.Finding{{ID: "review-1", Action: types.ActionAutoFix, Description: "x"}}, "one")
	round, err := database.InsertStepRound(step.ID, 1, "initial", &findings, nil, 10)
	if err != nil {
		t.Fatalf("insert round: %v", err)
	}
	selected := `["review-1"]`
	if err := database.SetStepRoundSelection(round.ID, &selected, db.RoundSelectionSourceAutoFix); err != nil {
		t.Fatalf("set selected findings: %v", err)
	}

	steps, err := database.GetStepsByRun(run.ID)
	if err != nil {
		t.Fatalf("load steps: %v", err)
	}
	rv := runViewFromDB(run, steps, database)
	reviewLimit := 9
	annotateRunView(&axiEnv{
		d: database,
		p: paths.WithRoot(t.TempDir()),
		cfg: &config.GlobalConfig{
			AutoFix: config.AutoFixRaw{Review: &reviewLimit},
		},
	}, &rv)
	out := axiDoc(runObjectField(rv))
	if !strings.Contains(out, `review,fixing`) || !strings.Contains(out, `auto-fix 1/2`) {
		t.Fatalf("status should render the in-flight first auto-fix attempt with persisted limit, got:\n%s", out)
	}
	if strings.Contains(out, `auto-fix 1/9`) {
		t.Fatalf("status should not use the current global config limit, got:\n%s", out)
	}
}

// An operator-started fix is stored with an auto_fix trigger, but the executor
// spends the automatic budget only on rounds selected by auto-fix (issue #1907).
func TestStatusAutoFixAttemptSkipsAnOperatorStartedFixRound(t *testing.T) {
	selected := `["test-2"]`
	tests := []struct {
		name           string
		operatorSelect func(database *db.DB, roundID string) error
	}{
		{
			name: "operator declined every finding",
			operatorSelect: func(database *db.DB, roundID string) error {
				return database.SetStepRoundDeclined(roundID)
			},
		},
		{
			name: "operator selected findings",
			operatorSelect: func(database *db.DB, roundID string) error {
				return database.SetStepRoundSelection(roundID, &selected, db.RoundSelectionSourceUser)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			database := openTestDB(t)
			repo, err := database.InsertRepo(t.TempDir(), "origin", "main")
			if err != nil {
				t.Fatalf("insert repo: %v", err)
			}
			run, err := database.InsertRun(repo.ID, "feature/operator-fix", "abcdef1234567890", "base")
			if err != nil {
				t.Fatalf("insert run: %v", err)
			}
			step, err := database.InsertStepResult(run.ID, types.StepTest)
			if err != nil {
				t.Fatalf("insert step: %v", err)
			}
			if err := database.UpdateStepStatus(step.ID, types.StepStatusFixing); err != nil {
				t.Fatalf("mark step fixing: %v", err)
			}
			if err := database.SetStepAutoFixLimit(step.ID, 3); err != nil {
				t.Fatalf("set auto-fix limit: %v", err)
			}
			for i, trigger := range []string{"initial", "auto_fix", "auto_fix", "auto_fix"} {
				round, err := database.InsertStepRound(step.ID, i+1, trigger, nil, nil, 10)
				if err != nil {
					t.Fatalf("insert round %d: %v", i+1, err)
				}
				if i == 1 {
					err = tt.operatorSelect(database, round.ID)
				} else {
					err = database.SetStepRoundSelection(round.ID, &selected, db.RoundSelectionSourceAutoFix)
				}
				if err != nil {
					t.Fatalf("select round %d: %v", i+1, err)
				}
			}

			steps, err := database.GetStepsByRun(run.ID)
			if err != nil {
				t.Fatalf("load steps: %v", err)
			}
			rv := runViewFromDB(run, steps, database)
			annotateRunView(&axiEnv{d: database, p: paths.WithRoot(t.TempDir()), cfg: &config.GlobalConfig{}}, &rv)
			out := axiDoc(runObjectField(rv))
			if !strings.Contains(out, `test,fixing`) || !strings.Contains(out, `auto-fix 3/3`) {
				t.Fatalf("status should render the third automatic attempt as auto-fix 3/3, got:\n%s", out)
			}
		})
	}
}

func TestFormatParkedFor(t *testing.T) {
	restore := nowUnix
	nowUnix = func() int64 { return 1_000_000 }
	defer func() { nowUnix = restore }()

	tests := []struct {
		name    string
		agoSecs int64
		want    string
	}{
		{"fresh seconds", 4, "parked 4s"},
		{"minutes and seconds", 150, "parked 2m30s"},
		{"hours and minutes", 3*3600 + 12*60, "parked 3h12m"},
		{"days and hours", 2*86400 + 5*3600, "parked 2d5h"},
		{"clock skew clamps to zero", -10, "parked 0s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatParkedFor(1_000_000 - tt.agoSecs); got != tt.want {
				t.Errorf("formatParkedFor = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestGateHelpForUnvalidatedTestWorkDoesNotOfferSkip(t *testing.T) {
	gate := stepView{
		Name:   "test",
		Status: "awaiting_approval",
		FindingsJSON: findingsJSON(t, []types.Finding{
			{ID: types.FindingIDTestAgentTimeout, Severity: "warning", Action: types.ActionAskUser, Description: "budget cut"},
			{ID: types.FindingIDTestAgentUnvalidatedWork, Severity: "error", Action: types.ActionAskUser, Description: "uncommitted changes to fix.txt"},
		}, "Test agent exceeded its invocation budget"),
	}
	out := axiDoc(gateFields(gate)...)
	if strings.Contains(out, "--action skip") || strings.Contains(out, "--action approve") {
		t.Fatalf("gate help offers a response that would publish unvalidated work:\n%s", out)
	}
	if !strings.Contains(out, "Do not skip this step") || !strings.Contains(out, "--action fix") || !strings.Contains(out, "`no-mistakes axi abort`") {
		t.Fatalf("gate help missing the skip warning, the fix path, or the real abort command:\n%s", out)
	}
}

func TestGateHelpForProtectedPathRefusalWithExhaustedReviewBudget(t *testing.T) {
	protected, err := types.ParseFindingsJSON(pipeline.ProtectedPathOutcome(&pipeline.ProtectedPathError{Path: "package.lock", Rule: "*.lock"}).Findings)
	if err != nil {
		t.Fatal(err)
	}
	protectedOnly := stepView{Name: "review", Status: "fix_review", FindingsJSON: findingsJSON(t, protected.Items, protected.Summary)}
	if out := axiDoc(gateFields(protectedOnly)...); !strings.Contains(out, "--action fix") {
		t.Fatalf("protected-path refusal with budget left lost its fix retry:\n%s", out)
	}

	exhausted := append(protected.Items, types.Finding{ID: "review-fix-rounds-exhausted", Severity: "warning", Action: types.ActionAskUser, Description: "Review used 1/1 fix rounds"})
	gate := stepView{Name: "review", Status: "fix_review", FindingsJSON: findingsJSON(t, exhausted, protected.Summary)}
	for _, runID := range []string{"", "run-7"} {
		out := axiDoc(gateFieldsForRun(gate, runID)...)
		if strings.Contains(out, "--action fix") || strings.Contains(out, "--action approve") {
			t.Fatalf("gate help offers a response the executor refuses (fix: budget exhausted, approve: protected path):\n%s", out)
		}
		for _, want := range []string{"--action skip", "`no-mistakes axi abort" + runFlag(runID) + "`", "Approve is rejected", "fix-round budget is exhausted"} {
			if !strings.Contains(out, want) {
				t.Fatalf("gate help missing %q:\n%s", want, out)
			}
		}
	}
}

func TestWriteGateShape(t *testing.T) {
	gate := stepView{
		Name:   "review",
		Status: "awaiting_approval",
		FindingsJSON: findingsJSON(t, []types.Finding{
			{ID: "review-1", Severity: "warning", File: "main.go", Line: 4, Action: types.ActionAskUser, Description: "calls os.Exit, leaks fd"},
		}, "1 blocking issue"),
	}
	out := axiDoc(gateFields(gate)...)

	for _, want := range []string{
		"gate:\n",
		"  step: review\n",
		"  status: awaiting_approval\n",
		"  summary: 1 blocking issue\n",
		"  findings[1]{id,severity,file,action,description}:\n",
		`    review-1,warning,main.go,ask-user,"calls os.Exit, leaks fd"`,
		"no-mistakes axi respond --action approve",
		"to have the pipeline fix the selected findings (do not edit files yourself)",
		// Review gate carries the auto-fix-disabled note and the keep-driving
		// reminder so an agent reads them at the point of use.
		"Review auto-fix is disabled by default",
		"auto_fix.review > 0",
		"the run never advances past a gate on its own",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("gate missing %q in:\n%s", want, out)
		}
	}
}

func TestRenderDriveResult_ProtectedPathGateHelp(t *testing.T) {
	refusal := pipeline.ProtectedPathOutcome(&pipeline.ProtectedPathError{Path: "package.lock", Rule: "*.lock"})
	for _, status := range []types.StepStatus{types.StepStatusAwaitingApproval, types.StepStatusFixReview} {
		for _, tc := range []struct {
			name     string
			findings string
			want     []string
			absent   []string
		}{
			{
				name:     "protected",
				findings: refusal.Findings,
				want: []string{
					"explicit operator response", "Approve is rejected",
					"operator inspect and resolve", "repository's authorized workflow",
					"no-mistakes axi respond --action fix`", "retry the refused step",
					"including its commit and publication",
				},
				absent: []string{"--action approve", "do not edit files yourself"},
			},
			{
				name:     "ordinary",
				findings: findingsJSON(t, []types.Finding{{ID: "doc-1", Action: types.ActionAskUser, Description: "clarify documentation"}}, "Documentation decision"),
				want:     []string{"no-mistakes axi respond --action approve", "--action fix --findings <ids>", "do not edit files yourself"},
				absent:   []string{"protected-path", "Approve is rejected"},
			},
		} {
			t.Run(string(status)+"/"+tc.name, func(t *testing.T) {
				var buf bytes.Buffer
				cmd := &cobra.Command{}
				cmd.SetOut(&buf)
				if err := renderDriveResult(cmd, &ipc.RunInfo{
					ID: "run-1", Status: types.RunRunning,
					Steps: []ipc.StepResultInfo{{StepName: types.StepDocument, Status: status, FindingsJSON: &tc.findings}},
				}, false); err != nil {
					t.Fatal(err)
				}
				var doc struct {
					Help []string `toon:"help"`
				}
				if err := toon.Unmarshal(buf.Bytes(), &doc); err != nil {
					t.Fatalf("decode emitted gate help: %v\n%s", err, buf.String())
				}
				help := strings.Join(doc.Help, "\n")
				for _, want := range append(tc.want, "--action skip", "axi logs --step document --full", preserveGateFixCommitsGuidance) {
					if !strings.Contains(help, want) {
						t.Errorf("gate help missing %q:\n%s", want, help)
					}
				}
				for _, absent := range tc.absent {
					if strings.Contains(help, absent) {
						t.Errorf("gate help includes inappropriate guidance %q:\n%s", absent, help)
					}
				}
			})
		}
	}
}

func TestGateSummaryUsesBoundedDisclosure(t *testing.T) {
	summary := strings.Repeat("s", maxGateSummary+25)
	gate := stepView{
		Name:         "test",
		Status:       "awaiting_approval",
		FindingsJSON: findingsJSON(t, nil, summary),
	}
	out := axiDoc(gateFields(gate)...)

	if strings.Contains(out, summary) {
		t.Fatalf("gate status should not render the complete oversized summary:\n%s", out)
	}
	if !strings.Contains(out, strings.Repeat("s", maxGateSummary)) ||
		!strings.Contains(out, fmt.Sprintf("truncated, %d chars total", len(summary))) {
		t.Fatalf("gate status should disclose summary truncation:\n%s", out)
	}
	if !strings.Contains(out, "no-mistakes axi logs --step test --full") {
		t.Fatalf("truncated gate should point to the complete step log:\n%s", out)
	}
}

func TestEscapeUnsupportedTOONControlsPreservesSupportedBytesAndUnicode(t *testing.T) {
	input := "π\tline\r\n😀\x00\x07\x1f\x7f"
	want := "π\tline\r\n😀\\x00\\x07\\x1F\x7f"
	if got := escapeUnsupportedTOONControls(input); got != want {
		t.Fatalf("escaped control bytes = %q, want %q", got, want)
	}
}

func TestAxiDocEncodingFailureIsNeverSilent(t *testing.T) {
	out := axiDoc(toon.Field{Key: "unsupported", Value: make(chan int)})
	if strings.TrimSpace(out) == "" {
		t.Fatal("AXI encoding failure returned successful empty output")
	}
	if !strings.Contains(out, "error:") || !strings.Contains(out, "encode AXI output") {
		t.Fatalf("AXI encoding failure should return a structured error, got:\n%s", out)
	}
}

// TestGateNote_ReviewOnly verifies the review-auto-fix-disabled note appears
// only at the review gate, while the keep-driving reminder appears at every
// gate.
func TestGateNote_ReviewOnly(t *testing.T) {
	mk := func(step string) string {
		gate := stepView{
			Name:   step,
			Status: "awaiting_approval",
			FindingsJSON: findingsJSON(t, []types.Finding{
				{ID: step + "-1", Severity: "warning", File: "main.go", Action: types.ActionAutoFix, Description: "x"},
			}, "summary"),
		}
		return axiDoc(gateFields(gate)...)
	}

	review := mk("review")
	if !strings.Contains(review, "Review auto-fix is disabled by default") {
		t.Errorf("review gate missing the auto-fix-disabled note in:\n%s", review)
	}
	if !strings.Contains(review, "auto_fix.review > 0") {
		t.Errorf("review gate missing the auto-fix override note in:\n%s", review)
	}

	lint := mk("lint")
	if strings.Contains(lint, "Review auto-fix is disabled") {
		t.Errorf("non-review gate should not carry the review note in:\n%s", lint)
	}
	if !strings.Contains(lint, "the run never advances past a gate on its own") {
		t.Errorf("every gate should carry the keep-driving reminder in:\n%s", lint)
	}
}

func TestParseAddFinding(t *testing.T) {
	f, err := parseAddFinding(`{"description":"add a nil check","action":"auto-fix","file":"x.go"}`)
	if err != nil {
		t.Fatalf("parseAddFinding: %v", err)
	}
	if f.Description != "add a nil check" || f.Action != types.ActionAutoFix || f.File != "x.go" {
		t.Errorf("parsed finding = %+v", f)
	}

	if _, err := parseAddFinding(`{"action":"auto-fix"}`); err == nil {
		t.Error("expected error for missing description")
	}
	if _, err := parseAddFinding(`not json`); err == nil {
		t.Error("expected error for invalid JSON")
	}
	if _, err := parseAddFinding(`{"description":"add a nil check","driver_instructions":"only touch a.go"}`); err == nil {
		t.Error("expected error for driver_instructions on an added finding")
	}
}

func TestSplitCSV(t *testing.T) {
	got := splitCSV(" a, b ,,c ")
	if len(got) != 3 || got[0] != "a" || got[1] != "b" || got[2] != "c" {
		t.Errorf("splitCSV = %#v", got)
	}
	if splitCSV("") != nil {
		t.Error("empty splitCSV should be nil")
	}
}

func TestOutcomeFor(t *testing.T) {
	cases := map[string]string{
		string(types.RunCompleted): "passed",
		string(types.RunFailed):    "failed",
		string(types.RunCancelled): "cancelled",
	}
	for in, want := range cases {
		if got := outcomeFor(in); got != want {
			t.Errorf("outcomeFor(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestOutcomeForRun pins that a run's outcome word distinguishes a genuinely
// green completion from one where a human approved past a live CI failure
// (rv.CIOverrideReason, see pipeline.ApprovalOverrideVerifier). Without this,
// "outcome=passed" in axi's agent-facing output is ambiguous between the two -
// exactly the ambiguity that let no-mistakes self-report a passing terminal
// outcome while the live PR still showed a failed check.
func TestOutcomeForRun(t *testing.T) {
	cases := []struct {
		name string
		rv   runView
		want string
	}{
		{
			name: "clean pass has no override qualifier",
			rv:   runView{Status: string(types.RunCompleted)},
			want: "passed",
		},
		{
			name: "override qualifies an otherwise-clean pass",
			rv:   runView{Status: string(types.RunCompleted), CIOverrideReason: "live checks still failing: required-check"},
			want: "passed-with-override",
		},
		{
			name: "a failed run is unaffected by a stray override reason",
			rv:   runView{Status: string(types.RunFailed), CIOverrideReason: "live checks still failing: required-check"},
			want: "failed",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := outcomeForRun(tc.rv); got != tc.want {
				t.Errorf("outcomeForRun(%+v) = %q, want %q", tc.rv, got, tc.want)
			}
		})
	}
}

func TestTriggerRunDoesNotRerunAfterFailedPush(t *testing.T) {
	if shouldRerunAfterNoActiveRun(errors.New("push failed")) {
		t.Fatal("failed pushes must not fall back to rerun")
	}
	if !shouldRerunAfterNoActiveRun(nil) {
		t.Fatal("successful no-op pushes should fall back to rerun")
	}
}

func TestActiveRunLookupParamsIncludeBranch(t *testing.T) {
	params := activeRunLookupParams("repo-1", "feature/x")
	if params.RepoID != "repo-1" {
		t.Fatalf("RepoID = %q, want repo-1", params.RepoID)
	}
	if params.Branch != "feature/x" {
		t.Fatalf("Branch = %q, want feature/x", params.Branch)
	}
}

func TestActiveRunIDForHeadMatchesSubmittedOrCurrentHead(t *testing.T) {
	submitted := "submitted-head"
	active := &ipc.GetActiveRunResult{Run: &ipc.RunInfo{
		ID:               "run-managed-fix",
		Status:           types.RunRunning,
		HeadSHA:          "pipeline-fix-head",
		SubmittedHeadSHA: &submitted,
	}}

	if got := activeRunIDForHead(active, "new-operator-head"); got != "" {
		t.Fatalf("mismatched active run ID = %q, want empty", got)
	}
	for _, head := range []string{submitted, "pipeline-fix-head"} {
		if got := activeRunIDForHead(active, head); got != "run-managed-fix" {
			t.Fatalf("active run ID for %s = %q, want run-managed-fix", head, got)
		}
	}

	active.Run.Status = types.RunCompleted
	if got := activeRunIDForHead(active, submitted); got != "" {
		t.Fatalf("terminal active run ID = %q, want empty", got)
	}
}

func TestActiveRunInfoForHeadMatchesSubmittedOrCurrentHead(t *testing.T) {
	submitted := "submitted-head"
	run := &ipc.RunInfo{
		ID:               "run-managed-fix",
		Status:           types.RunRunning,
		HeadSHA:          "pipeline-fix-head",
		SubmittedHeadSHA: &submitted,
	}

	if got := activeRunInfoForHead(run, "new-operator-head"); got != nil {
		t.Fatalf("mismatched active run = %#v, want nil", got)
	}
	for _, head := range []string{submitted, "pipeline-fix-head"} {
		if got := activeRunInfoForHead(run, head); got == nil || got.ID != "run-managed-fix" {
			t.Fatalf("active run for %s = %#v, want run-managed-fix", head, got)
		}
	}

	run.Status = types.RunCompleted
	if got := activeRunInfoForHead(run, submitted); got != nil {
		t.Fatalf("terminal active run = %#v, want nil", got)
	}
}

func TestConfigErrorForFreshAxiRunAllowsReattach(t *testing.T) {
	configErr := errors.New("parse global config: bad yaml")
	env := &axiEnv{globalConfigErr: configErr}

	if err := configErrorForFreshAxiRun(env, "run-1"); err != nil {
		t.Fatalf("reattaching to an active run should not require global config: %v", err)
	}
	if err := configErrorForFreshAxiRun(env, ""); !errors.Is(err, configErr) {
		t.Fatalf("fresh run config error = %v, want %v", err, configErr)
	}
}

func TestAxiRunClosesFlagIsRepeatable(t *testing.T) {
	cmd := newAxiRunCmd()
	if err := cmd.ParseFlags([]string{"--closes", "10", "--closes", "owner/repo#2"}); err != nil {
		t.Fatal(err)
	}
	got, err := cmd.Flags().GetStringArray("closes")
	if err != nil {
		t.Fatal(err)
	}
	if refs := strings.Join(got, ","); refs != "10,owner/repo#2" {
		t.Fatalf("--closes values = %q", refs)
	}
}

func TestRerunParamsIncludeSkipSteps(t *testing.T) {
	params := rerunParams("repo-1", "feature/x", []types.StepName{types.StepReview}, "user goal", "develop")
	if params.RepoID != "repo-1" || params.Branch != "feature/x" || params.Intent != "user goal" {
		t.Fatalf("unexpected rerun params: %#v", params)
	}
	if len(params.SkipSteps) != 1 || params.SkipSteps[0] != types.StepReview {
		t.Fatalf("SkipSteps = %#v, want review", params.SkipSteps)
	}
	if params.PRBaseBranch != "develop" {
		t.Fatalf("PRBaseBranch = %q, want develop", params.PRBaseBranch)
	}
}

func TestAxiRunClosesFlagIsValidatedAndCanonicalized(t *testing.T) {
	cmd := newAxiRunCmd()
	if err := cmd.ParseFlags([]string{"--closes", "10", "--closes", "Owner/Repo#2", "--closes", "10"}); err != nil {
		t.Fatal(err)
	}
	got, err := closingIssueRefsFromFlags(cmd)
	if err != nil {
		t.Fatal(err)
	}
	if refs := strings.Join(got, ","); refs != "10,owner/repo#2" {
		t.Fatalf("--closes = %q, want deduplicated canonical refs", refs)
	}

	bad := newAxiRunCmd()
	if err := bad.ParseFlags([]string{"--closes", "#42"}); err != nil {
		t.Fatal(err)
	}
	if _, err := closingIssueRefsFromFlags(bad); err == nil || !strings.Contains(err.Error(), "invalid --closes") {
		t.Fatalf("malformed --closes error = %v", err)
	}
}

// An older daemon would drop closing_issue_refs from the push silently, so a
// run with --closes probes for the capability before anything is pushed.
func TestRequireDaemonHonorsClosingIssueRefs(t *testing.T) {
	if err := requireDaemonHonorsClosingIssueRefs(&scriptedClosingIssueRefsUpdateClient{err: errors.New("method not found")}, nil); err != nil {
		t.Fatalf("no --closes must not probe: %v", err)
	}
	old := &scriptedClosingIssueRefsUpdateClient{err: errors.New("method not found")}
	err := requireDaemonHonorsClosingIssueRefs(old, []string{"42"})
	if err == nil || !strings.Contains(err.Error(), "too old to honor --closes") {
		t.Fatalf("old daemon error = %v", err)
	}
	current := &scriptedClosingIssueRefsUpdateClient{}
	if err := requireDaemonHonorsClosingIssueRefs(current, []string{"42"}); err != nil {
		t.Fatalf("current daemon refused: %v", err)
	}
	if params, ok := current.params.(*ipc.UpdateRunClosingIssueRefsParams); !ok || params.RunID != "" || len(params.ClosingIssueRefs) != 0 {
		t.Fatalf("probe params = %#v, want an empty no-op update", current.params)
	}
}

func TestForwardClosingIssueRefsToActiveRunRequiresUpdateSuccess(t *testing.T) {
	client := &scriptedClosingIssueRefsUpdateClient{err: errors.New("database unavailable")}

	err := forwardClosingIssueRefsToActiveRun(client, "run-1", []string{"42", "owner/repo#9"})
	if err == nil || !strings.Contains(err.Error(), "database unavailable") {
		t.Fatalf("forward error = %v, want daemon update failure", err)
	}
	if client.method != ipc.MethodUpdateRunClosingIssueRefs {
		t.Fatalf("method = %q, want %q", client.method, ipc.MethodUpdateRunClosingIssueRefs)
	}
	params, ok := client.params.(*ipc.UpdateRunClosingIssueRefsParams)
	if !ok {
		t.Fatalf("params type = %T, want *ipc.UpdateRunClosingIssueRefsParams", client.params)
	}
	if params.RunID != "run-1" || strings.Join(params.ClosingIssueRefs, ",") != "42,owner/repo#9" {
		t.Fatalf("params = %#v, want run-1 with both references", params)
	}
}

func TestForwardClosingIssueRefsToActiveRunSkipsEmptyIssue(t *testing.T) {
	client := &scriptedClosingIssueRefsUpdateClient{}

	if err := forwardClosingIssueRefsToActiveRun(client, "run-1", nil); err != nil {
		t.Fatalf("empty issue should not update: %v", err)
	}
	if client.method != "" {
		t.Fatalf("empty issue made IPC call %q", client.method)
	}
}

// A rejection because the PR body was already composed is distinguishable from
// a transport failure, so the caller can say "not applied, edit the PR" instead
// of advising a retry that can never succeed.
func TestForwardClosingIssueRefsToActiveRunReportsPRBodyAlreadyComposed(t *testing.T) {
	client := &scriptedClosingIssueRefsUpdateClient{
		reject: ipc.ClosingIssueRefsRejectedPRBodyComposed,
	}

	err := forwardClosingIssueRefsToActiveRun(client, "run-1", []string{"42"})
	if !errors.Is(err, errClosingIssueRefsPRBodyComposed) {
		t.Fatalf("forward error = %v, want errClosingIssueRefsPRBodyComposed", err)
	}
	if !strings.Contains(err.Error(), "could not be applied") {
		t.Fatalf("error %q should state the link was not applied", err.Error())
	}
}

// A rejection with no recognized reason must stay an error rather than passing
// as success, so an unknown refusal never reports a link that was not added.
func TestForwardClosingIssueRefsToActiveRunRejectsUnknownReason(t *testing.T) {
	client := &scriptedClosingIssueRefsUpdateClient{reject: "some_future_reason"}

	err := forwardClosingIssueRefsToActiveRun(client, "run-1", []string{"42"})
	if err == nil {
		t.Fatal("unknown rejection reason reported success")
	}
	if errors.Is(err, errClosingIssueRefsPRBodyComposed) {
		t.Fatalf("unknown reason misreported as the composed-body case: %v", err)
	}
}

type scriptedClosingIssueRefsUpdateClient struct {
	method string
	params interface{}
	err    error
	// reject, when set, makes the daemon refuse the update with this reason.
	reject string
}

func (s *scriptedClosingIssueRefsUpdateClient) Call(method string, params interface{}, result interface{}) error {
	s.method = method
	s.params = params
	if s.err != nil {
		return s.err
	}
	if out, ok := result.(*ipc.UpdateRunClosingIssueRefsResult); ok {
		if s.reject != "" {
			out.OK = false
			out.Reason = s.reject
			return nil
		}
		out.OK = true
	}
	return nil
}

func TestPreflightGuardReportsWorkingTreeCheckError(t *testing.T) {
	t.Chdir(t.TempDir())

	guard := preflightGuard(context.Background(), &axiEnv{repo: &db.Repo{DefaultBranch: "main"}}, "feature/x")
	if guard == nil {
		t.Fatal("expected guard for failed working tree check")
	}

	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	if err := guard(cmd); err == nil {
		t.Fatal("expected structured preflight error")
	}
	if !strings.Contains(out.String(), "inspect working tree") {
		t.Fatalf("expected working tree check error, got:\n%s", out.String())
	}
}

func TestPreflightGuardDirtyTreeNamesUntrackedFiles(t *testing.T) {
	dir := t.TempDir()
	run(t, dir, "git", "init")
	run(t, dir, "git", "config", "user.email", "test@test.com")
	run(t, dir, "git", "config", "user.name", "Test")
	run(t, dir, "git", "commit", "--allow-empty", "-m", "initial")
	run(t, dir, "git", "checkout", "-b", "feature/x")
	if err := os.MkdirAll(filepath.Join(dir, "docs", "plans"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "docs", "plans", "spec.md"), []byte("spec\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "info", "exclude"), []byte("scratch/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "scratch"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scratch", "notes.md"), []byte("scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	chdir(t, dir)
	guard := preflightGuard(context.Background(), &axiEnv{repo: &db.Repo{DefaultBranch: "main"}}, "feature/x")
	if guard == nil {
		t.Fatal("expected guard for uncommitted changes")
	}
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	if err := guard(cmd); err == nil {
		t.Fatal("expected structured preflight error")
	}
	got := out.String()
	for _, want := range []string{
		"uncommitted changes in the working tree",
		"Untracked files (not in git yet): docs/plans/spec.md",
		"git add <path>",
		"`.git/info/exclude`",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected hint %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "git add -A") {
		t.Fatalf("hint must never recommend `git add -A`, got:\n%s", got)
	}
	if strings.Contains(got, "scratch") {
		t.Fatalf("hint must not name ignored files, got:\n%s", got)
	}
}

func TestPreflightGuardDirtyTreeTrackedOnlyHasNoUntrackedList(t *testing.T) {
	dir := t.TempDir()
	run(t, dir, "git", "init")
	run(t, dir, "git", "config", "user.email", "test@test.com")
	run(t, dir, "git", "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, dir, "git", "add", ".")
	run(t, dir, "git", "commit", "-m", "initial")
	run(t, dir, "git", "checkout", "-b", "feature/x")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	chdir(t, dir)
	guard := preflightGuard(context.Background(), &axiEnv{repo: &db.Repo{DefaultBranch: "main"}}, "feature/x")
	if guard == nil {
		t.Fatal("expected guard for uncommitted changes")
	}

	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	if err := guard(cmd); err == nil {
		t.Fatal("expected structured preflight error")
	}
	got := out.String()
	if !strings.Contains(got, "uncommitted changes in the working tree") {
		t.Fatalf("expected dirty-tree error, got:\n%s", got)
	}
	for _, forbidden := range []string{"Untracked files", "git add -A"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("tracked-only hint must not contain %q, got:\n%s", forbidden, got)
		}
	}
}

func TestUntrackedHintBoundsLongLists(t *testing.T) {
	paths := []string{"a.txt", "b.txt", "c.txt", "d.txt", "e.txt", "f.txt", "g.txt"}
	hint := untrackedHint(paths)
	if !strings.Contains(hint, "e.txt") || !strings.Contains(hint, "(+2 more)") {
		t.Fatalf("expected first five paths and (+2 more), got:\n%s", hint)
	}
	if strings.Contains(hint, "f.txt") {
		t.Fatalf("hint must not list the sixth path, got:\n%s", hint)
	}
}

func TestStatusEmptyHelpIncludesRequiredIntent(t *testing.T) {
	out := axiDoc(
		toon.Field{Key: "runs", Value: "0 runs yet in this repository"},
		toon.Field{Key: "help", Value: []string{startRunHelp()}},
	)
	if !strings.Contains(out, "--intent") {
		t.Fatalf("empty status help must include required --intent, got:\n%s", out)
	}
}

func TestLogsNoRunHelpIncludesRequiredIntent(t *testing.T) {
	help := strings.Join(noRunLogsHelp(), "\n")
	if !strings.Contains(help, "--intent") {
		t.Fatalf("no-run logs help must include required --intent, got %q", help)
	}
}

func TestAxiHomeStartsCurrentBranchWhenOtherBranchIsActive(t *testing.T) {
	repoDir := t.TempDir()
	nmHome := t.TempDir()
	t.Setenv("NM_HOME", nmHome)
	run(t, repoDir, "git", "init")
	run(t, repoDir, "git", "config", "user.email", "test@test.com")
	run(t, repoDir, "git", "config", "user.name", "Test")
	run(t, repoDir, "git", "commit", "--allow-empty", "-m", "initial")
	run(t, repoDir, "git", "checkout", "-b", "feature/current")
	rawRoot, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		rawRoot = repoDir
	}
	chdir(t, rawRoot)

	p := paths.WithRoot(nmHome)
	if err := p.EnsureDirs(); err != nil {
		t.Fatalf("ensure dirs: %v", err)
	}
	database, err := db.Open(p.DB())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()
	repo, err := database.InsertRepoWithID("repo-1", rawRoot, "origin", "main")
	if err != nil {
		t.Fatalf("insert repo: %v", err)
	}
	other, err := database.InsertRun(repo.ID, "feature/other", "head-other", "base")
	if err != nil {
		t.Fatalf("insert other run: %v", err)
	}
	if err := database.UpdateRunStatus(other.ID, types.RunRunning); err != nil {
		t.Fatalf("mark other run running: %v", err)
	}
	step, err := database.InsertStepResult(other.ID, types.StepReview)
	if err != nil {
		t.Fatalf("insert other step: %v", err)
	}
	if err := database.UpdateStepStatus(step.ID, types.StepStatusAwaitingApproval); err != nil {
		t.Fatalf("mark other step awaiting: %v", err)
	}
	if err := database.SetStepFindings(step.ID, findingsJSON(t, nil, "other branch gate")); err != nil {
		t.Fatalf("set other step findings: %v", err)
	}

	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	cmd.SetOut(&out)
	if err := runAxiHome(cmd); err != nil {
		t.Fatalf("axi home: %v\n%s", err, out.String())
	}
	got := out.String()
	for _, want := range []string{
		"current_branch: feature/current",
		"other_branch_active_run:",
		"branch: feature/other",
		"no-mistakes axi run --intent",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("axi home missing %q in:\n%s", want, got)
		}
	}
	for _, forbidden := range []string{
		"\nactive_run:",
		"gate:",
		"no-mistakes axi respond --action approve",
		"no-mistakes axi abort",
	} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("axi home should not tell the agent to act on another branch via %q, got:\n%s", forbidden, got)
		}
	}
}

func TestAxiStatusEscapesControlBytesInAwaitingTestGate(t *testing.T) {
	repoDir, p, database, repo := setupAxiQueryRepo(t)
	chdir(t, repoDir)

	dbRun, err := database.InsertRun(repo.ID, "feature/control-byte", "head", "base")
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}
	if err := database.UpdateRunStatus(dbRun.ID, types.RunRunning); err != nil {
		t.Fatalf("mark run running: %v", err)
	}
	step, err := database.InsertStepResult(dbRun.ID, types.StepTest)
	if err != nil {
		t.Fatalf("insert step: %v", err)
	}
	if err := database.UpdateStepStatus(step.ID, types.StepStatusAwaitingApproval); err != nil {
		t.Fatalf("mark step awaiting: %v", err)
	}
	findings := findingsJSON(t, []types.Finding{{
		ID:          "test-1\x1fcontrol",
		Severity:    "error",
		File:        "test\x00.log",
		Description: "bad\x1fvalue",
	}}, "configured test failed: bad\x1fvalue")
	if err := database.SetStepFindings(step.ID, findings); err != nil {
		t.Fatalf("set findings: %v", err)
	}

	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	cmd.SetOut(&out)
	if err := runAxiStatus(cmd, dbRun.ID); err != nil {
		t.Fatalf("axi status: %v\n%s", err, out.String())
	}
	got := out.String()
	for _, want := range []string{"gate:\n", "step: test", "status: awaiting_approval", `bad\\x1Fvalue`, `test-1\\x1Fcontrol`, `test\\x00.log`} {
		if !strings.Contains(got, want) {
			t.Fatalf("axi status missing %q in:\n%s", want, got)
		}
	}
	if strings.ContainsRune(got, '\x1f') || strings.ContainsRune(got, '\x00') {
		t.Fatalf("axi status retained unsupported raw control bytes: %q", got)
	}
	if _, err := os.Stat(filepath.Join(p.LogsDir(), dbRun.ID)); err == nil {
		t.Fatal("status rendering should not rewrite or create durable logs")
	}
}

func TestAxiLogsFullEscapesControlByteOutsideTailWithoutRewritingLog(t *testing.T) {
	repoDir, p, database, repo := setupAxiQueryRepo(t)
	chdir(t, repoDir)

	dbRun, err := database.InsertRun(repo.ID, "feature/control-log", "head", "base")
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}
	if err := database.UpdateRunStatus(dbRun.ID, types.RunRunning); err != nil {
		t.Fatalf("mark run running: %v", err)
	}
	logDir := p.RunLogDir(dbRun.ID)
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatalf("mkdir log dir: %v", err)
	}
	raw := []byte("bad\x1fvalue\n" + strings.Repeat("later passing line\n", logTailLines+5))
	logPath := filepath.Join(logDir, "test.log")
	if err := os.WriteFile(logPath, raw, 0o644); err != nil {
		t.Fatalf("write test log: %v", err)
	}

	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	cmd.SetOut(&out)
	if err := runAxiLogs(cmd, "test", dbRun.ID, true); err != nil {
		t.Fatalf("axi logs --full: %v\n%s", err, out.String())
	}
	got := out.String()
	if !strings.Contains(got, `bad\\x1Fvalue`) || !strings.Contains(got, "lines: 46 total") {
		t.Fatalf("full logs should visibly escape the control byte and retain all lines:\n%s", got)
	}
	if strings.ContainsRune(got, '\x1f') {
		t.Fatalf("full logs retained the raw control byte: %q", got)
	}
	after, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read durable log: %v", err)
	}
	if !bytes.Equal(after, raw) {
		t.Fatal("AXI rendering rewrote durable raw log evidence")
	}
}

func TestAxiStatusIgnoresInvalidGlobalConfig(t *testing.T) {
	repoDir := t.TempDir()
	nmHome := t.TempDir()
	t.Setenv("NM_HOME", nmHome)
	run(t, repoDir, "git", "init")
	run(t, repoDir, "git", "config", "user.email", "test@test.com")
	run(t, repoDir, "git", "config", "user.name", "Test")
	run(t, repoDir, "git", "commit", "--allow-empty", "-m", "initial")
	rawRoot, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		rawRoot = repoDir
	}
	chdir(t, rawRoot)

	p := paths.WithRoot(nmHome)
	if err := p.EnsureDirs(); err != nil {
		t.Fatalf("ensure dirs: %v", err)
	}
	if err := os.WriteFile(p.ConfigFile(), []byte("agent: [\n"), 0o644); err != nil {
		t.Fatalf("write invalid config: %v", err)
	}
	database, err := db.Open(p.DB())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()
	repo, err := database.InsertRepoWithID("repo-1", rawRoot, "origin", "main")
	if err != nil {
		t.Fatalf("insert repo: %v", err)
	}
	dbRun, err := database.InsertRun(repo.ID, "main", "head", "base")
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}
	if err := database.UpdateRunStatus(dbRun.ID, types.RunCompleted); err != nil {
		t.Fatalf("mark run completed: %v", err)
	}
	step, err := database.InsertStepResult(dbRun.ID, types.StepReview)
	if err != nil {
		t.Fatalf("insert step: %v", err)
	}
	if err := database.CompleteStep(step.ID, 0, 10, ""); err != nil {
		t.Fatalf("complete step: %v", err)
	}

	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	cmd.SetOut(&out)
	if err := runAxiStatus(cmd, dbRun.ID); err != nil {
		t.Fatalf("axi status should not fail on invalid global config: %v\n%s", err, out.String())
	}
	got := out.String()
	for _, want := range []string{"run:", `id: "` + dbRun.ID + `"`, "status: completed"} {
		if !strings.Contains(got, want) {
			t.Fatalf("axi status missing %q in:\n%s", want, got)
		}
	}
}

func TestAxiRunReportsInvalidGlobalConfig(t *testing.T) {
	repoDir := t.TempDir()
	nmHome := makeSocketSafeTempDir(t)
	t.Setenv("NM_HOME", nmHome)
	t.Setenv("NM_TEST_DAEMON_START_TIMEOUT", "100ms")
	t.Setenv("NM_TEST_DAEMON_START_POLL_INTERVAL", "10ms")
	run(t, repoDir, "git", "init")
	run(t, repoDir, "git", "config", "user.email", "test@test.com")
	run(t, repoDir, "git", "config", "user.name", "Test")
	run(t, repoDir, "git", "commit", "--allow-empty", "-m", "initial")
	run(t, repoDir, "git", "checkout", "-b", "feature/config")
	rawRoot, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		rawRoot = repoDir
	}
	chdir(t, rawRoot)

	p := paths.WithRoot(nmHome)
	if err := p.EnsureDirs(); err != nil {
		t.Fatalf("ensure dirs: %v", err)
	}
	if err := os.WriteFile(p.ConfigFile(), []byte("agent: [\n"), 0o644); err != nil {
		t.Fatalf("write invalid config: %v", err)
	}
	database, err := db.Open(p.DB())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()
	if _, err := database.InsertRepoWithID("repo-1", rawRoot, "origin", "main"); err != nil {
		t.Fatalf("insert repo: %v", err)
	}

	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	cmd.SetOut(&out)
	if err := runAxiRun(cmd, false, nil, "user goal", ""); err == nil {
		t.Fatalf("axi run should fail on invalid global config:\n%s", out.String())
	}
	got := out.String()
	if !strings.Contains(got, "parse global config") {
		t.Fatalf("axi run should report the config parse error, got:\n%s", got)
	}
	if strings.Contains(got, "start daemon") {
		t.Fatalf("axi run should fail before daemon startup, got:\n%s", got)
	}
}

// TestAxiAbortByRunIDNoOpWhenDaemonStopped covers the abort-by-id path when no
// daemon is running and the durable database proves the requested id is
// unknown. That exact case remains a successful no-op without needing a repo
// or worktree.
func TestAxiAbortByRunIDNoOpWhenDaemonStopped(t *testing.T) {
	nmHome := t.TempDir()
	t.Setenv("NM_HOME", nmHome)

	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	cmd.SetOut(&out)
	if err := runAxiAbortByRunID(cmd, "some-run-id"); err != nil {
		t.Fatalf("abort by id: %v\n%s", err, out.String())
	}
	got := out.String()
	for _, want := range []string{"aborted: false", "run: some-run-id", "daemon not running"} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in abort output, got:\n%s", want, got)
		}
	}
}

func TestResolveRunPrefersCurrentBranchLatestRun(t *testing.T) {
	database := openTestDB(t)
	repo, err := database.InsertRepo(t.TempDir(), "origin", "main")
	if err != nil {
		t.Fatalf("insert repo: %v", err)
	}
	current, err := database.InsertRun(repo.ID, "feature/current", "head-current", "base")
	if err != nil {
		t.Fatalf("insert current run: %v", err)
	}
	if err := database.UpdateRunStatus(current.ID, types.RunCompleted); err != nil {
		t.Fatalf("complete current run: %v", err)
	}
	other, err := database.InsertRun(repo.ID, "feature/other", "head-other", "base")
	if err != nil {
		t.Fatalf("insert other run: %v", err)
	}
	if err := database.UpdateRunStatus(other.ID, types.RunRunning); err != nil {
		t.Fatalf("run other run: %v", err)
	}

	got, _, err := resolveRun(&axiEnv{d: database, repo: repo}, "", "feature/current")
	if err != nil {
		t.Fatalf("resolve run: %v", err)
	}
	if got == nil || got.ID != current.ID {
		t.Fatalf("resolved run = %#v, want current branch run %s", got, current.ID)
	}
}

func setupAxiQueryRepo(t *testing.T) (string, *paths.Paths, *db.DB, *db.Repo) {
	t.Helper()
	repoDir := t.TempDir()
	nmHome := t.TempDir()
	t.Setenv("NM_HOME", nmHome)
	run(t, repoDir, "git", "init")
	run(t, repoDir, "git", "config", "user.email", "test@test.com")
	run(t, repoDir, "git", "config", "user.name", "Test")
	run(t, repoDir, "git", "commit", "--allow-empty", "-m", "initial")
	rawRoot, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		rawRoot = repoDir
	}

	p := paths.WithRoot(nmHome)
	if err := p.EnsureDirs(); err != nil {
		t.Fatalf("ensure dirs: %v", err)
	}
	database, err := db.Open(p.DB())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	repo, err := database.InsertRepoWithID("repo-1", rawRoot, "origin", "main")
	if err != nil {
		t.Fatalf("insert repo: %v", err)
	}
	return rawRoot, p, database, repo
}

func openTestDB(t *testing.T) *db.DB {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "no-mistakes.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	return database
}

func TestSkillExitCodeGuidanceDistinguishesDecisionGates(t *testing.T) {
	md := skill.Markdown()
	if strings.Contains(md, "the run blocked or failed") {
		t.Fatal("skill must not describe decision gates as exit code 1 failures")
	}
	if !strings.Contains(md, "decision gates") {
		t.Fatal("skill should explicitly identify decision gates as normal exit 0 stops")
	}
}

// TestAxiHomeLeadsWithAnsweringWhenTheGateHasAnOpenQuestion pins the home
// view's answering branch, which was unpinned before the rendering it used to
// read was deleted.
//
// The condition now comes from pipeline.HasUnansweredReviewQuestion - the same
// predicate the two auto-resolve carve-outs read - rather than from
// string-splitting the finding's prose, so it is keyed on the review-question
// CATEGORY. A gate parked on ordinary findings must still be told to respond,
// not to answer.
func TestAxiHomeLeadsWithAnsweringWhenTheGateHasAnOpenQuestion(t *testing.T) {
	for _, tc := range []struct {
		name      string
		finding   types.Finding
		wantsHome bool
	}{
		{
			name: "open question",
			finding: types.Finding{
				ID: "question-q1", Severity: types.FindingSeverityWarning, Action: types.ActionAskUser,
				Category:    types.FindingCategoryReviewQuestion,
				Description: "Review question awaiting an answer: keep the legacy route?",
			},
			wantsHome: true,
		},
		{
			// Same ID shape, no category: an ordinary gate, so the home view
			// tells the operator to clear the gate rather than to answer it.
			name: "question-shaped id without the category",
			finding: types.Finding{
				ID: "question-q1", Severity: types.FindingSeverityWarning, Action: types.ActionAskUser,
				Description: "not actually a review question",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repoDir := t.TempDir()
			nmHome := t.TempDir()
			t.Setenv("NM_HOME", nmHome)
			run(t, repoDir, "git", "init")
			run(t, repoDir, "git", "config", "user.email", "test@test.com")
			run(t, repoDir, "git", "config", "user.name", "Test")
			run(t, repoDir, "git", "commit", "--allow-empty", "-m", "initial")
			run(t, repoDir, "git", "checkout", "-b", "feature/current")
			rawRoot, err := filepath.EvalSymlinks(repoDir)
			if err != nil {
				rawRoot = repoDir
			}
			chdir(t, rawRoot)

			p := paths.WithRoot(nmHome)
			if err := p.EnsureDirs(); err != nil {
				t.Fatalf("ensure dirs: %v", err)
			}
			database, err := db.Open(p.DB())
			if err != nil {
				t.Fatalf("open db: %v", err)
			}
			defer database.Close()
			repo, err := database.InsertRepoWithID("repo-1", rawRoot, "origin", "main")
			if err != nil {
				t.Fatalf("insert repo: %v", err)
			}
			active, err := database.InsertRun(repo.ID, "feature/current", "head-1", "base")
			if err != nil {
				t.Fatalf("insert run: %v", err)
			}
			if err := database.UpdateRunStatus(active.ID, types.RunRunning); err != nil {
				t.Fatalf("mark run running: %v", err)
			}
			step, err := database.InsertStepResult(active.ID, types.StepReview)
			if err != nil {
				t.Fatalf("insert step: %v", err)
			}
			if err := database.UpdateStepStatus(step.ID, types.StepStatusAwaitingApproval); err != nil {
				t.Fatalf("mark step awaiting: %v", err)
			}
			if err := database.SetStepFindings(step.ID, findingsJSON(t, []types.Finding{tc.finding}, "1 issue")); err != nil {
				t.Fatalf("set findings: %v", err)
			}

			var out bytes.Buffer
			cmd := &cobra.Command{}
			cmd.SetContext(context.Background())
			cmd.SetOut(&out)
			if err := runAxiHome(cmd); err != nil {
				t.Fatalf("runAxiHome: %v", err)
			}
			// The HOME-level help line, not the gate block's - the gate still
			// offers approve/fix either way, because a human may knowingly
			// approve over an open question.
			const homeAnswerHelp = "for each question in the gate; the reviewer resumes when none are open"
			const homeGateHelp = "to clear the current gate"
			got := out.String()
			if tc.wantsHome {
				if !strings.Contains(got, homeAnswerHelp) {
					t.Fatalf("home help does not lead with answering:\n%s", got)
				}
				if strings.Contains(got, homeGateHelp) {
					t.Fatalf("home help offered a verdict for an open question:\n%s", got)
				}
				return
			}
			if !strings.Contains(got, homeGateHelp) {
				t.Fatalf("ordinary gate lost its home-level verdict help:\n%s", got)
			}
			if strings.Contains(got, homeAnswerHelp) {
				t.Fatalf("a question-shaped ID summoned the answering help:\n%s", got)
			}
		})
	}
}
