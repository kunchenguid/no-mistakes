package steps

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/scm"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// ResolveDispatch decides, against one read, which selected checks a repair may
// include. One nobody chose must still be failing on the run's head and must not
// be a listed check the provider no longer requires. A person's, new or recorded,
// only has to be still failing. Only GitHub says whether a check is required, so
// the list reads nothing and changes nothing elsewhere.
func (s *CIStep) ResolveDispatch(sctx *pipeline.StepContext, selectedFindingsJSON, chosenFindingsJSON string) (pipeline.Withheld, error) {
	reportOnly := reportOnlyChecks(sctx)
	if len(reportOnly) == 0 || resolvedProvider(sctx) != scm.ProviderGitHub {
		return pipeline.Withheld{}, nil
	}
	selected, err := types.ParseFindingsJSON(selectedFindingsJSON)
	if err != nil {
		return pipeline.Withheld{}, fmt.Errorf("parse selected CI findings: %w", err)
	}
	judged := slices.DeleteFunc(selected.Items, func(finding Finding) bool {
		return !isCheckFinding(finding) || !isFailingCheckFinding(finding) && !slices.Contains(reportOnly, finding.Check)
	})
	var chosen []Finding
	if chosenFindingsJSON != "" {
		recorded, err := types.ParseFindingsJSON(chosenFindingsJSON)
		if err != nil {
			return pipeline.Withheld{}, fmt.Errorf("parse recorded CI findings: %w", err)
		}
		chosen = slices.DeleteFunc(recorded.Items, func(finding Finding) bool {
			return !isCheckFinding(finding) || !isFailingCheckFinding(finding)
		})
	}
	if len(judged) == 0 && len(chosen) == 0 {
		return pipeline.Withheld{}, nil
	}
	checks, moved, err := readRunHeadChecks(sctx.Ctx, sctx)
	if err != nil {
		return pipeline.Withheld{}, err
	}
	gone := func(finding Finding) bool {
		return isFailingCheckFinding(finding) && !checkTargetStillFailing(checks, findingTarget(finding))
	}
	// One failure that is gone makes the others' evidence stale too.
	stale := moved || slices.ContainsFunc(judged, gone) || slices.ContainsFunc(chosen, gone)
	withheld := pipeline.Withheld{Decided: true}
	for _, finding := range judged {
		target := findingTarget(finding)
		listed := slices.Contains(reportOnly, finding.Check)
		switch {
		case moved && listed:
			finding.Description += " (not re-read before this repair: the PR head moved)"
		case !moved && targetIsReportOnly(checks, target, reportOnly):
			finding = reportOnlyFinding(finding)
		case stale && isFailingCheckFinding(finding),
			listed && slices.ContainsFunc(checks, func(check scm.Check) bool { return check.Name == target.Name }) &&
				!slices.ContainsFunc(checks, func(check scm.Check) bool { return checkMatchesTarget(check, target) }):
			// The next observation classifies what is there then.
			withheld.IDs = append(withheld.IDs, finding.ID)
			continue
		default:
			continue
		}
		withheld.IDs = append(withheld.IDs, finding.ID)
		withheld.Pending = append(withheld.Pending, finding)
	}
	if stale {
		for _, finding := range chosen {
			withheld.IDs = append(withheld.IDs, finding.ID)
		}
	}
	s.observedCompletedAt = terminalFailureCompletionTimes(checks)
	return withheld, nil
}

func findingTarget(finding Finding) scm.CheckTarget {
	return scm.CheckTarget{Name: finding.Check, ProviderID: finding.CheckID}
}

// readRunHeadChecks reads the checks for the commit this run published, the one
// the monitor observes.
func readRunHeadChecks(ctx context.Context, sctx *pipeline.StepContext) ([]scm.Check, bool, error) {
	host, skipReason := buildHost(sctx, scm.ProviderGitHub)
	if host == nil {
		return nil, false, fmt.Errorf("read checks before repair: %s", skipReason)
	}
	if sctx.Run.PRURL == nil {
		return nil, false, fmt.Errorf("read checks before repair: run has no PR URL")
	}
	prURL := strings.TrimSpace(*sctx.Run.PRURL)
	number, err := scm.ExtractPRNumber(prURL)
	if err != nil {
		return nil, false, fmt.Errorf("read checks before repair: %w", err)
	}
	checks, _, moved, err := getCIChecks(ctx, host, &scm.PR{Number: number, URL: prURL, HeadSHA: sctx.Run.HeadSHA})
	if moved && !pluginContractBroken(err) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read checks before repair: %w", err)
	}
	return checks, false, nil
}

func reportOnlyFinding(finding Finding) Finding {
	switch finding.Category {
	case types.FindingCategoryCICheck:
		finding.Category = types.FindingCategoryCIReportOnly
	case types.FindingCategoryCITransient:
		finding.Category = types.FindingCategoryCITransientReportOnly
	case types.FindingCategoryCIReviewBot:
		finding.Category = types.FindingCategoryCIReviewBotReportOnly
	default:
		return finding
	}
	finding.Severity = types.FindingSeverityWarning
	finding.Description += reportOnlyNote
	finding.Action = types.ActionAskUser
	return finding
}

// isCheckFinding reports whether a finding names a check a repair can target.
func isCheckFinding(finding Finding) bool {
	switch finding.Category {
	case types.FindingCategoryCICheck, types.FindingCategoryCIReportOnly, types.FindingCategoryCITransient, types.FindingCategoryCITransientReportOnly,
		types.FindingCategoryCIReviewBot, types.FindingCategoryCIReviewBotReportOnly:
		return finding.Check != ""
	}
	return false
}
