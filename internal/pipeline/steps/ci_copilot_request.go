package steps

import (
	"errors"
	"fmt"
	"slices"

	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/safeurl"
	"github.com/kunchenguid/no-mistakes/internal/scm"
	"github.com/kunchenguid/no-mistakes/internal/scm/github"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

const (
	copilotRequestCapFinding    = "ci-copilot-request-cap-"
	copilotRequestFailedFinding = "ci-copilot-request-failed-"
)

// copilotRequestCheck returns the missing review when every other check is
// green. A synthetic review is not evidence that CI checks have registered.
func copilotRequestCheck(sctx *pipeline.StepContext, checks []scm.Check) scm.Check {
	if sctx.Config == nil || sctx.Config.CI.CopilotReviewRequests <= 0 {
		return scm.Check{}
	}
	var review scm.Check
	registered := false
	for _, check := range checks {
		if check.ExternalReview == "copilot" && check.CopilotRequestPRID != "" && check.HeadSHA == sctx.Run.HeadSHA {
			review = check
			continue
		}
		if check.Bucket != scm.CheckBucketPass && check.Bucket != scm.CheckBucketSkip {
			return scm.Check{}
		}
		registered = registered || check.ExternalReview == ""
	}
	if !registered && !sctx.Config.NoCI {
		return scm.Check{}
	}
	return review
}

// selectedCopilotRequest consumes the operator's selection on re-entry. The
// head in the finding binds that one extra request to the observed commit.
func selectedCopilotRequest(sctx *pipeline.StepContext) bool {
	findings, err := types.ParseFindingsJSON(sctx.PreviousFindings)
	if err != nil {
		return false
	}
	extra := false
	originalCount := len(findings.Items)
	findings.Items = slices.DeleteFunc(findings.Items, func(item Finding) bool {
		if item.Category != types.FindingCategoryCICopilotRequest {
			return false
		}
		extra = extra || (!sctx.AutoFixRound && item.ID == copilotRequestCapFinding+sctx.Run.HeadSHA)
		return true
	})
	if len(findings.Items) != originalCount {
		sctx.PreviousFindings, _ = types.MarshalFindingsJSON(findings)
	}
	return extra
}

func maybeRequestCopilotReview(sctx *pipeline.StepContext, host scm.Host, pr *scm.PR, checks []scm.Check, allowExtra bool) (*pipeline.StepOutcome, error) {
	gh, ok := host.(*github.Host)
	if !ok {
		return nil, nil
	}
	check := copilotRequestCheck(sctx, checks)
	if check.CopilotRequestPRID == "" {
		return nil, nil
	}

	id, head := check.CopilotRequestPRID, check.HeadSHA
	spent, status, detail, err := sctx.DB.CopilotReviewRequests(id, head)
	if err != nil {
		return nil, fmt.Errorf("read Copilot review request budget: %w", err)
	}
	switch status {
	case db.CopilotRequestSent:
		return nil, nil
	case db.CopilotRequestFailed:
		return copilotRequestOutcome(copilotRequestFailedFinding+head, detail), nil
	case db.CopilotRequestReserved:
		return copilotRequestOutcome(copilotRequestFailedFinding+head, "The last Copilot request attempt has no recorded result. Check GitHub for a pending request or review before proceeding."), nil
	}
	limit := sctx.Config.CI.CopilotReviewRequests
	if spent >= limit && !allowExtra {
		findingID := copilotRequestCapFinding + head
		return copilotRequestOutcome(findingID, fmt.Sprintf(
			"No fresh Copilot review for %s. This PR has used %d of %d automatic requests. Approve to proceed without a fresh review, or select %s with the fix action to allow one more request for this head.",
			shortSHA(head), spent, limit, findingID)), nil
	}

	request, err := gh.PrepareCopilotReviewRequest(sctx.Ctx, pr, id)
	if errors.Is(err, scm.ErrHeadChanged) {
		return nil, nil
	}
	if err != nil {
		return copilotRequestOutcome(copilotRequestFailedFinding+head, safeurl.RedactText(err.Error())), nil
	}
	if request == nil {
		return nil, nil
	}
	reserved, err := sctx.DB.ReserveCopilotReviewRequest(id, head, limit, allowExtra)
	if err != nil {
		return nil, fmt.Errorf("reserve Copilot review request: %w", err)
	}
	if !reserved {
		return nil, nil
	}
	status = db.CopilotRequestSent
	if err := request(); err != nil {
		status = db.CopilotRequestFailed
		detail = safeurl.RedactText(err.Error())
		runes := []rune(detail)
		if len(runes) > 1024 {
			detail = string(runes[:1024]) + "…"
		}
	}
	if err := sctx.DB.SetCopilotReviewRequestResult(id, head, status, detail); err != nil {
		return nil, fmt.Errorf("record Copilot review request result: %w", err)
	}
	if status == db.CopilotRequestFailed {
		return copilotRequestOutcome(copilotRequestFailedFinding+head, detail), nil
	}
	sctx.Log(fmt.Sprintf("requested Copilot review for %s after checking head %s", pr.URL, shortSHA(head)))
	return nil, nil
}

func copilotRequestOutcome(id, description string) *pipeline.StepOutcome {
	return ciObservationOutcome(Findings{
		Summary: "Copilot review request needs a decision",
		Items: []Finding{{
			ID: id, Category: types.FindingCategoryCICopilotRequest,
			Severity: types.FindingSeverityWarning, Action: types.ActionAskUser,
			Description: description,
		}},
	})
}

// copilotApprovalWaiver requires the actual parked finding for this live
// head. It never waives a submitted or pending review or any other requirement.
func copilotApprovalWaiver(sctx *pipeline.StepContext, checks []scm.Check) (string, error) {
	if sctx.StepResultID == "" {
		return "", nil
	}
	check := copilotRequestCheck(sctx, checks)
	if check.CopilotRequestPRID == "" {
		return "", nil
	}
	step, err := sctx.DB.GetStepResult(sctx.StepResultID)
	if err != nil {
		return "", err
	}
	if step == nil || step.FindingsJSON == nil {
		return "", nil
	}
	findings, err := types.ParseFindingsJSON(*step.FindingsJSON)
	if err != nil {
		return "", err
	}
	for _, item := range findings.Items {
		if item.Category == types.FindingCategoryCICopilotRequest &&
			(item.ID == copilotRequestCapFinding+check.HeadSHA || item.ID == copilotRequestFailedFinding+check.HeadSHA) {
			return "proceeding without a fresh Copilot review at " + check.HeadSHA, nil
		}
	}
	return "", nil
}
