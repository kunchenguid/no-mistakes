package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/kunchenguid/no-mistakes/internal/scm"
)

// GetBoundPRState reads the state of exactly the pull request that pr.URL names,
// for the parked-gate observer (issue #1914). GetPRState asks the registered
// repository for the number alone, so after an upstream change it can answer
// for another repository's pull request. This read names the held URL's
// repository and refuses a response with another number or URL.
func (h *Host) GetBoundPRState(ctx context.Context, pr *scm.PR) (scm.PRState, error) {
	if pr == nil {
		return "", errors.New("pull request is required")
	}
	number, err := parsePullRequestURL(pr.URL, h.host, "")
	if err != nil {
		return "", err
	}
	out, err := h.cmd(ctx, "gh", "pr", "view", strconv.Itoa(number), "--repo", HostPrefixedSlug(pr.URL), "--json", "state,number,url").Output()
	if err != nil {
		return "", fmt.Errorf("gh pr view: %w", err)
	}
	var live struct {
		Number int    `json:"number"`
		State  string `json:"state"`
		URL    string `json:"url"`
	}
	if err := json.Unmarshal(out, &live); err != nil {
		return "", fmt.Errorf("parse gh pr view: %w", err)
	}
	if err := scm.CheckHeldPR(pr, strconv.Itoa(live.Number), live.URL); err != nil {
		return "", fmt.Errorf("gh pr view: %w", err)
	}
	return normalizePRState(live.State), nil
}

var _ scm.BoundPRStateReader = (*Host)(nil)
