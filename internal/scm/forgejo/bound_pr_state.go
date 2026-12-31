package forgejo

import (
	"context"

	"github.com/kunchenguid/no-mistakes/internal/scm"
)

// GetBoundPRState is GetPRState for the parked-gate observer (issue #1914).
// GetPRState already refuses a held URL outside the configured repository
// (validateInputPR) and a response that names another pull request.
func (h *Host) GetBoundPRState(ctx context.Context, pr *scm.PR) (scm.PRState, error) {
	return h.GetPRState(ctx, pr)
}

var _ scm.BoundPRStateReader = (*Host)(nil)
