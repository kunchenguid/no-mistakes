package origin

import (
	"context"
	"fmt"

	"github.com/kunchenguid/no-mistakes/internal/scm"
)

// GetBoundPRState is GetPRState for the parked-gate observer (issue #1914): it
// refuses a response that does not name the pull request in pr.URL, for example
// the same number in a repository registered later.
func (h *Host) GetBoundPRState(ctx context.Context, pr *scm.PR) (scm.PRState, error) {
	view, err := h.viewPR(ctx, pr)
	if err != nil {
		return "", err
	}
	if err := scm.CheckHeldPR(pr, view.number(), view.URL); err != nil {
		return "", fmt.Errorf("origin pr view: %w", err)
	}
	return normalizeOriginPRState(view.Status), nil
}

var _ scm.BoundPRStateReader = (*Host)(nil)
