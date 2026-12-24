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

// ResolveDispatch withholds from a repair nobody chose the listed checks that
// the provider no longer requires, or whose selected job has been replaced.
// Only GitHub says whether a check is required, so the list reads nothing and
// changes nothing elsewhere.
func (s *CIStep) ResolveDispatch(sctx *pipeline.StepContext, selectedFindingsJSON string) (pipeline.Withheld, error) {
	reportOnly := reportOnlyChecks(sctx)
	if len(reportOnly) == 0 || resolvedProvider(sctx) != scm.ProviderGitHub {
		return pipeline.Withheld{}, nil
	}
	selected, err := types.ParseFindingsJSON(selectedFindingsJSON)
	if err != nil {
		return pipeline.Withheld{}, fmt.Errorf("parse selected CI findings: %w", err)
	}
	listed := slices.DeleteFunc(selected.Items, func(finding Finding) bool {
		return !isCheckFinding(finding) || !slices.Contains(reportOnly, finding.Check)
	})
	if len(listed) == 0 {
		return pipeline.Withheld{}, nil
	}
	checks, moved, err := readRunHeadChecks(sctx.Ctx, sctx)
	if err != nil {
		return pipeline.Withheld{}, err
	}
	var withheld pipeline.Withheld
	for _, finding := range listed {
		target := scm.CheckTarget{Name: finding.Check, ProviderID: finding.CheckID}
		switch {
		case moved:
			finding.Description += " (not re-read before this repair: the PR head moved)"
		case targetIsReportOnly(checks, target, reportOnly):
			finding = reportOnlyFinding(finding)
		case slices.ContainsFunc(checks, func(check scm.Check) bool { return check.Name == target.Name }) &&
			!slices.ContainsFunc(checks, func(check scm.Check) bool { return checkMatchesTarget(check, target) }):
			// A replaced job has a new identity, which the next observation
			// classifies by itself.
			withheld.IDs = append(withheld.IDs, finding.ID)
			continue
		default:
			continue
		}
		withheld.IDs = append(withheld.IDs, finding.ID)
		withheld.Pending = append(withheld.Pending, finding)
	}
	return withheld, nil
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
	case types.FindingCategoryCICheck, types.FindingCategoryCIReportOnly, types.FindingCategoryCITransient, types.FindingCategoryCITransientReportOnly:
		return finding.Check != ""
	}
	return false
}
