package pipeline

import (
	"slices"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/types"
)

// CopilotRequestCapFindingPrefix prefixes the ID of the cap finding, the only
// Copilot request gate where Fix authorizes one more request.
const CopilotRequestCapFindingPrefix = "ci-copilot-request-cap-"

// HasCopilotRequestCapDecision reports whether the gate carries the cap finding.
func HasCopilotRequestCapDecision(raw string) bool {
	findings, err := types.ParseFindingsJSON(raw)
	return err == nil && slices.ContainsFunc(findings.Items, func(item types.Finding) bool {
		return item.Category == types.FindingCategoryCICopilotRequest && strings.HasPrefix(item.ID, CopilotRequestCapFindingPrefix)
	})
}

// HasCopilotRequestDecision identifies CI gates that require a person to
// authorize an extra external request or proceed without a fresh review.
func HasCopilotRequestDecision(raw string) bool {
	findings, err := types.ParseFindingsJSON(raw)
	return err == nil && slices.ContainsFunc(findings.Items, func(item types.Finding) bool {
		return item.Category == types.FindingCategoryCICopilotRequest
	})
}
