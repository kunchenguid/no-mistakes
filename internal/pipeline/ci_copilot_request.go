package pipeline

import (
	"slices"

	"github.com/kunchenguid/no-mistakes/internal/types"
)

// HasCopilotRequestDecision identifies CI gates that require a person to
// authorize an extra external request or proceed without a fresh review.
func HasCopilotRequestDecision(raw string) bool {
	findings, err := types.ParseFindingsJSON(raw)
	return err == nil && slices.ContainsFunc(findings.Items, func(item types.Finding) bool {
		return item.Category == types.FindingCategoryCICopilotRequest
	})
}
