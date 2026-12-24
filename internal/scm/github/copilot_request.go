package github

import (
	"context"
	"fmt"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/scm"
)

// PrepareCopilotReviewRequest checks the live PR again before the caller
// reserves an attempt. A nil request means the observation no longer permits
// one. GitHub's POST accepts only the PR number, so the head check and the
// request cannot be made atomic at the forge.
func (h *Host) PrepareCopilotReviewRequest(ctx context.Context, pr *scm.PR, prID string) (request func() error, err error) {
	if !strings.EqualFold(h.host, "github.com") || prID == "" {
		return nil, scm.ErrUnsupported
	}
	owner, name, number, err := h.prCoordinates(pr)
	if err != nil {
		return nil, err
	}
	repo := owner + "/" + name
	if urlNumber, err := parsePullRequestURL(pr.URL, h.host, repo); err != nil || urlNumber != number {
		return nil, fmt.Errorf("Copilot request does not match the run's pull request URL")
	}
	snapshot, err := h.readCopilotReviews(ctx, owner, name, number, pr.HeadSHA)
	if err != nil {
		return nil, err
	}
	review, err := selectCopilotReview(snapshot, pr.HeadSHA)
	if err != nil {
		return nil, err
	}
	if review.RequestPRID != prID {
		return nil, nil
	}
	return func() error {
		endpoint := fmt.Sprintf("repos/%s/pulls/%d/copilot-code-review", repo, number)
		cmd := h.cmd(ctx, "gh", "api", "--hostname", h.host, "--method", "POST", endpoint,
			"-H", "X-GitHub-Api-Version: 2026-03-10")
		if _, detail, err := stdoutOnly(cmd); err != nil {
			if strings.Contains(detail, "HTTP 409") {
				return fmt.Errorf("GitHub Copilot review request: %s: %w", detail, scm.ErrReviewAlreadyPending)
			}
			return fmt.Errorf("GitHub Copilot review request: %s: %w", detail, err)
		}
		return nil
	}, nil
}
