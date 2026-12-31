package gitea

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/kunchenguid/no-mistakes/internal/scm"
)

// GetBoundPRState is GetPRState for the parked-gate observer (issue #1914): it
// refuses a response that does not name the pull request in pr.URL, for example
// the same number in a repository registered later.
func (h *Host) GetBoundPRState(ctx context.Context, pr *scm.PR) (scm.PRState, error) {
	if pr == nil {
		return "", errors.New("pull request is required")
	}
	view, err := h.viewPR(ctx, pr.Number)
	if err != nil {
		return "", err
	}
	if err := scm.CheckHeldPR(pr, strconv.Itoa(view.Index), view.URL); err != nil {
		return "", fmt.Errorf("tea pull view: %w", err)
	}
	return view.state(), nil
}

var _ scm.BoundPRStateReader = (*Host)(nil)
