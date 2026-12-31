package plugin

import (
	"context"
	"errors"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/scm"
)

// GetBoundPRState is GetPRState for the parked-gate observer (issue #1914).
// viewPR already refuses a response whose URL differs from the held one
// (samePR), but only when the caller holds a URL.
func (h *Host) GetBoundPRState(ctx context.Context, pr *scm.PR) (scm.PRState, error) {
	if pr == nil || strings.TrimSpace(pr.URL) == "" {
		return "", errors.New("the held pull request URL is required")
	}
	return h.GetPRState(ctx, pr)
}

var _ scm.BoundPRStateReader = (*Host)(nil)
