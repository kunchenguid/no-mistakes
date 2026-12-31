package azuredevops

import (
	"context"
	"fmt"
	"strconv"

	"github.com/kunchenguid/no-mistakes/internal/scm"
)

// GetBoundPRState is GetPRState for the parked-gate observer (issue #1914): it
// refuses a response that does not name the pull request in pr.URL. Azure
// DevOps returns no browsable PR URL, so this rebuilds the URL the adapter
// recorded, after validateListedPR proves that the response belongs to the
// repository the URL is built from.
func (h *Host) GetBoundPRState(ctx context.Context, pr *scm.PR) (scm.PRState, error) {
	got, err := h.showPR(ctx, pr)
	if err != nil {
		return "", err
	}
	if err := h.validateListedPR(*got); err != nil {
		return "", fmt.Errorf("az repos pr show: %w", err)
	}
	if err := scm.CheckHeldPR(pr, strconv.Itoa(got.PullRequestID), h.toPR(got).URL); err != nil {
		return "", fmt.Errorf("az repos pr show: %w", err)
	}
	return normalizePRState(got.Status), nil
}

var _ scm.BoundPRStateReader = (*Host)(nil)
