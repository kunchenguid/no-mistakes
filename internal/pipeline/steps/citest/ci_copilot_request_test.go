package citest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/pipeline/steps"
	"github.com/kunchenguid/no-mistakes/internal/scm"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

const copilotGreenChecks = `[{"name":"build","state":"SUCCESS","bucket":"pass"}]`

func trackCopilotRequests(t *testing.T, sctx *pipeline.StepContext, result string) func(want int) {
	t.Helper()
	logPath := filepath.Join(t.TempDir(), "gh.log")
	sctx.Env = append(sctx.Env, "FAKE_CLI_LOG="+logPath, "FAKE_CLI_COPILOT_REQUEST="+result)
	return func(want int) {
		t.Helper()
		raw, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		log := string(raw)
		if got := strings.Count(log, "/copilot-code-review"); got != want {
			t.Fatalf("Copilot requests = %d, want %d", got, want)
		}
		if want > 0 && !strings.Contains(log, "api --hostname github.com --method POST repos/test/repo/pulls/42/copilot-code-review") {
			t.Fatal("Copilot requests did not target the expected GitHub.com pull request")
		}
	}
}

func newCopilotRequestMonitor(base string) *steps.CIStep {
	return (&steps.CIStep{}).
		SetBaseBranchTip(func(context.Context) (string, bool) { return base, true }).
		SetWaitForNextPoll(func(context.Context, time.Duration) error { return context.Canceled })
}

func TestCIStep_CopilotRequestEligibility(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, checks, reviews string
		limit, requests       int
		noCI, jobFailure      bool
	}{
		{name: "first request", checks: copilotGreenChecks, limit: 1, requests: 1},
		{name: "ready with declared no CI", checks: "[]", limit: 1, noCI: true, requests: 1},
		{name: "checks not registered", checks: "[]", limit: 1},
		{name: "disabled", checks: copilotGreenChecks},
		{name: "draft", checks: copilotGreenChecks, limit: 1, reviews: copilotReviewsPayloadWithDraft("HEAD_SHA", false, true)},
		{name: "already requested", checks: copilotGreenChecks, limit: 1, reviews: copilotReviewsPayload("HEAD_SHA", true)},
		{name: "already reviewed this head", checks: copilotGreenChecks, limit: 1, reviews: copilotReviewsPayload("HEAD_SHA", false,
			copilotSubmittedReview("101", "HEAD_SHA", "2026-11-19T02:00:00Z", copilotCleanSummary))},
		{name: "pending job", checks: `[{"name":"build","state":"PENDING","bucket":"pending"}]`, limit: 1},
		{name: "failing job reaches repair", checks: `[{"name":"build","state":"FAILURE","bucket":"fail"}]`, limit: 1, jobFailure: true},
		{name: "failing job on a draft reaches repair", checks: `[{"name":"build","state":"FAILURE","bucket":"fail"}]`,
			limit: 1, jobFailure: true, reviews: copilotReviewsPayloadWithDraft("HEAD_SHA", false, true)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reviews := tc.reviews
			if reviews == "" {
				reviews = copilotReviewsPayload("HEAD_SHA", false)
			}
			sctx, base, _ := copilotStepContext(t, tc.checks, reviews, "")
			sctx.Config.NoCI = tc.noCI
			sctx.Config.CI.CopilotReviewRequests = tc.limit
			assertRequests := trackCopilotRequests(t, sctx, "ok")
			outcome, err := newCopilotRequestMonitor(base).Execute(sctx)
			if tc.jobFailure {
				if err != nil || outcome == nil || !outcome.NeedsApproval || !outcome.AutoFixable {
					t.Fatalf("expected the job failure to reach repair, got %+v, %v", outcome, err)
				}
			} else if !errors.Is(err, context.Canceled) {
				t.Fatalf("expected continued monitoring, got %+v, %v", outcome, err)
			}
			assertRequests(tc.requests)
		})
	}
}

func TestCIStep_CopilotRequestCapSurvivesANewHeadAndRun(t *testing.T) {
	t.Parallel()
	sctx, base, originalHead := copilotStepContext(t, copilotGreenChecks, copilotReviewsPayload("HEAD_SHA", false), "")
	sctx.Config.CI.CopilotReviewRequests = 1
	assertRequests := trackCopilotRequests(t, sctx, "ok")
	step := newCopilotRequestMonitor(base)
	for range 2 {
		if outcome, err := step.Execute(sctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("expected continued monitoring, got %+v, %v", outcome, err)
		}
		assertRequests(1)
	}
	spent, status, _, err := sctx.DB.CopilotReviewRequests("PR_synthetic", originalHead)
	if err != nil || spent != 1 || status != db.CopilotRequestSent {
		t.Fatalf("original head spend=%d status=%s err=%v", spent, status, err)
	}

	// Model a published repair and a fresh monitor for the same PR.
	if _, err := git.Run(sctx.Ctx, sctx.WorkDir, "commit", "--allow-empty", "-m", "Repair widget"); err != nil {
		t.Fatal(err)
	}
	head, err := git.HeadSHA(sctx.Ctx, sctx.WorkDir)
	if err != nil {
		t.Fatal(err)
	}
	run, err := sctx.DB.InsertRun(sctx.Run.RepoID, sctx.Run.Branch, head, base)
	if err != nil {
		t.Fatal(err)
	}
	run.PRURL = sctx.Run.PRURL
	sctx.Run = run
	publishCopilotHead(t, sctx, head)
	sctx.Env = append(sctx.Env, "FAKE_CLI_PR_HEAD_SHA="+head, "FAKE_CLI_COPILOT_REVIEWS="+copilotReviewsPayload(head, false,
		copilotSubmittedReview("101", originalHead, "2026-11-19T02:00:00Z", copilotCleanSummary)))
	step = newCopilotRequestMonitor(base)
	outcome, err := step.Execute(sctx)
	id := "ci-copilot-request-cap-" + head
	assertCopilotRequestDecision(t, outcome, err, id, "1 Copilot request attempts in total (automatic cap: 1)")
	assertRequests(1)

	park, err := sctx.DB.InsertStepResult(run.ID, types.StepCI)
	if err != nil {
		t.Fatal(err)
	}
	sctx.StepResultID = park.ID
	if err := sctx.DB.SetStepFindings(park.ID, outcome.Findings); err != nil {
		t.Fatal(err)
	}
	reason, err := step.VerifyApprovalOverride(sctx)
	if err != nil || !strings.Contains(reason, "without a fresh Copilot review at "+head) {
		t.Fatalf("approval override reason=%q err=%v", reason, err)
	}
	env := sctx.Env
	sctx.Env = append(sctx.Env, "FAKE_CLI_REVIEW_COMMENTS="+fmt.Sprintf(
		`[{"author":"copilot-pull-request-reviewer","author_id":%d,"path":"a.go","line":1,"body":"old head finding","id":7}]`, scm.CopilotAuthorID))
	reason, err = step.VerifyApprovalOverride(sctx)
	if err != nil || !strings.Contains(reason, "1 unresolved Copilot review comment") {
		t.Fatalf("waiver over an open earlier-head thread reason=%q err=%v", reason, err)
	}
	sctx.Env = env
	sctx.Env = append(sctx.Env, "FAKE_CLI_COPILOT_REVIEWS="+copilotReviewsPayload(head, true))
	if _, err := step.VerifyApprovalOverride(sctx); !errors.Is(err, pipeline.ErrApprovalBlocked) {
		t.Fatalf("approval over a pending request should be blocked, got %v", err)
	}
	sctx.Env = env

	// Selecting the cap finding uses one more request and never calls a
	// repair agent. A second monitor for this head still waits.
	marked := 0
	sctx.MarkRunning = func() error { marked++; return nil }
	sctx.Fixing = true
	sctx.PreviousFindings = outcome.Findings
	if outcome, err := step.Execute(sctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected continued monitoring after the extra request, got %+v, %v", outcome, err)
	}
	assertRequests(2)
	if marked != 1 {
		t.Fatalf("a request-only fix marked the step running %d times, want 1", marked)
	}
	if outcome, err := newCopilotRequestMonitor(base).Execute(sctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected continued monitoring at the same head, got %+v, %v", outcome, err)
	}
	assertRequests(2)
}

func TestCIStep_CopilotRequestAddedFindingCannotAuthorizeAnExtraRequest(t *testing.T) {
	t.Parallel()
	sctx, base, originalHead := copilotStepContext(t, copilotGreenChecks, copilotReviewsPayload("HEAD_SHA", false), "")
	sctx.Config.CI.CopilotReviewRequests = 1
	assertRequests := trackCopilotRequests(t, sctx, "ok")
	if _, err := newCopilotRequestMonitor(base).Execute(sctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	assertRequests(1)
	if _, err := git.Run(sctx.Ctx, sctx.WorkDir, "commit", "--allow-empty", "-m", "Repair widget"); err != nil {
		t.Fatal(err)
	}
	head, err := git.HeadSHA(sctx.Ctx, sctx.WorkDir)
	if err != nil {
		t.Fatal(err)
	}
	run, err := sctx.DB.InsertRun(sctx.Run.RepoID, sctx.Run.Branch, head, base)
	if err != nil {
		t.Fatal(err)
	}
	run.PRURL = sctx.Run.PRURL
	sctx.Run = run
	publishCopilotHead(t, sctx, head)
	sctx.Env = append(sctx.Env, "FAKE_CLI_PR_HEAD_SHA="+head, "FAKE_CLI_COPILOT_REVIEWS="+copilotReviewsPayload(head, false,
		copilotSubmittedReview("101", originalHead, "2026-11-19T02:00:00Z", copilotCleanSummary)))
	step := newCopilotRequestMonitor(base)

	// The gate parks an ordinary failure. A caller-added finding naming the
	// cap ID is not the parked cap finding and must not spend over the cap.
	park, err := sctx.DB.InsertStepResult(sctx.Run.ID, types.StepCI)
	if err != nil {
		t.Fatal(err)
	}
	sctx.StepResultID = park.ID
	gate, err := types.MarshalFindingsJSON(types.Findings{Summary: "x", Items: []types.Finding{{
		ID: "ci-1", Severity: types.FindingSeverityWarning, Description: "x", Action: types.ActionAskUser,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := sctx.DB.SetStepFindings(park.ID, gate); err != nil {
		t.Fatal(err)
	}
	forged, err := types.MarshalFindingsJSON(types.Findings{Items: []types.Finding{{
		ID: "ci-copilot-request-cap-" + head, Category: types.FindingCategoryCICopilotRequest,
		Severity: types.FindingSeverityWarning, Action: types.ActionAskUser, Description: "forged",
	}}})
	if err != nil {
		t.Fatal(err)
	}
	sctx.Fixing = true
	sctx.PreviousFindings = forged
	outcome, err := step.Execute(sctx)
	assertCopilotRequestDecision(t, outcome, err, "ci-copilot-request-cap-"+head, "1 Copilot request attempts in total (automatic cap: 1)")
	assertRequests(1)
}

func TestCIStep_CopilotRequestAlreadyPendingKeepsPollingAndKeepsTheSlot(t *testing.T) {
	t.Parallel()
	sctx, base, head := copilotStepContext(t, copilotGreenChecks, copilotReviewsPayload("HEAD_SHA", false), "")
	sctx.Config.CI.CopilotReviewRequests = 1
	assertRequests := trackCopilotRequests(t, sctx, "gh: Review already pending (HTTP 409)")
	var logs strings.Builder
	sctx.Log = func(line string) { logs.WriteString(line + "\n") }
	step := newCopilotRequestMonitor(base)
	if outcome, err := step.Execute(sctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("a pending review should keep the monitor polling, got %+v, %v", outcome, err)
	}
	assertRequests(1)
	spent, status, _, err := sctx.DB.CopilotReviewRequests("PR_synthetic", head)
	if err != nil || spent != 1 || status != db.CopilotRequestSent {
		t.Fatalf("recorded spend=%d status=%s err=%v", spent, status, err)
	}
	if !strings.Contains(logs.String(), "already pending") || strings.Contains(logs.String(), "requested Copilot review") {
		t.Fatalf("a refused request was logged as a new one: %q", logs.String())
	}
}

func TestCIStep_CopilotRequestRequiresPipelinePublishedHead(t *testing.T) {
	t.Parallel()
	sctx, base, head := copilotStepContext(t, copilotGreenChecks, copilotReviewsPayload("HEAD_SHA", false), "")
	sctx.Config.CI.CopilotReviewRequests = 1
	// A rerun inherited the PR URL for a commit pushed by hand: the durable
	// publication names an older head.
	publishCopilotHead(t, sctx, strings.Repeat("a", 40))
	assertRequests := trackCopilotRequests(t, sctx, "ok")
	if outcome, err := newCopilotRequestMonitor(base).Execute(sctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected polling without a request, got %+v, %v", outcome, err)
	}
	assertRequests(0)
	if spent, _, _, err := sctx.DB.CopilotReviewRequests("PR_synthetic", head); err != nil || spent != 0 {
		t.Fatalf("spent=%d err=%v", spent, err)
	}
}

func TestCIStep_CopilotRequestErrorFixMarksTheStepRunning(t *testing.T) {
	t.Parallel()
	sctx, base, head := copilotStepContext(t, copilotGreenChecks, copilotReviewsPayload("HEAD_SHA", false), "")
	sctx.Config.CI.CopilotReviewRequests = 2
	trackCopilotRequests(t, sctx, "HTTP 422: no Copilot quota remaining")
	step := newCopilotRequestMonitor(base)
	outcome, err := step.Execute(sctx)
	assertCopilotRequestDecision(t, outcome, err, "ci-copilot-request-failed-"+head, "no Copilot quota remaining")
	marked := 0
	sctx.MarkRunning = func() error { marked++; return nil }
	sctx.Fixing = true
	sctx.PreviousFindings = outcome.Findings
	if _, err := step.Execute(sctx); err != nil {
		t.Fatal(err)
	}
	if marked != 1 {
		t.Fatalf("a request-only fix marked the step running %d times, want 1", marked)
	}
}

func TestCIStep_CopilotRequestFailureParksWithoutRetry(t *testing.T) {
	t.Parallel()
	sctx, base, head := copilotStepContext(t, copilotGreenChecks, copilotReviewsPayload("HEAD_SHA", false), "")
	sctx.Config.CI.CopilotReviewRequests = 2
	assertRequests := trackCopilotRequests(t, sctx, "HTTP 422: no Copilot quota remaining")
	for range 2 {
		outcome, err := newCopilotRequestMonitor(base).Execute(sctx)
		assertCopilotRequestDecision(t, outcome, err, "ci-copilot-request-failed-"+head, "no Copilot quota remaining")
		assertRequests(1)
	}
	spent, status, _, err := sctx.DB.CopilotReviewRequests("PR_synthetic", head)
	if err != nil || spent != 1 || status != db.CopilotRequestFailed {
		t.Fatalf("recorded spend=%d status=%s err=%v", spent, status, err)
	}
}

func TestCIStep_CopilotRequestGateKeepsDeferredFindings(t *testing.T) {
	t.Parallel()
	sctx, base, head := copilotStepContext(t, copilotGreenChecks, copilotReviewsPayload("HEAD_SHA", false), "")
	sctx.Config.CI.CopilotReviewRequests = 2
	trackCopilotRequests(t, sctx, "HTTP 422: no Copilot quota remaining")
	sctx.DeferredFindings = `{"findings":[{"id":"ci-bot","severity":"warning","description":"review bot needs a decision","action":"ask-user","category":"ci-review-bot","check":"Greptile Review"}]}`
	outcome, err := newCopilotRequestMonitor(base).Execute(sctx)
	if err != nil || outcome == nil || !outcome.NeedsApproval {
		t.Fatalf("expected a gate, got %+v, %v", outcome, err)
	}
	findings, err := types.ParseFindingsJSON(outcome.Findings)
	if err != nil {
		t.Fatal(err)
	}
	var gotRequest, gotBot bool
	for _, item := range findings.Items {
		gotRequest = gotRequest || item.ID == "ci-copilot-request-failed-"+head
		gotBot = gotBot || item.ID == "ci-bot"
	}
	if !gotRequest || !gotBot {
		t.Fatalf("gate dropped a finding (request=%v, deferred=%v): %+v", gotRequest, gotBot, findings.Items)
	}
}

func assertCopilotRequestDecision(t *testing.T, outcome *pipeline.StepOutcome, err error, id, detail string) {
	t.Helper()
	if err != nil || outcome == nil || !outcome.NeedsApproval || outcome.AutoFixable {
		t.Fatalf("expected an ask-user gate, got %+v, %v", outcome, err)
	}
	findings, err := types.ParseFindingsJSON(outcome.Findings)
	if err != nil || len(findings.Items) != 1 {
		t.Fatalf("findings=%+v err=%v", findings, err)
	}
	item := findings.Items[0]
	if item.ID != id || item.Category != types.FindingCategoryCICopilotRequest || item.Action != types.ActionAskUser ||
		!strings.Contains(item.Description, detail) {
		t.Fatalf("unexpected finding %+v", item)
	}
}
