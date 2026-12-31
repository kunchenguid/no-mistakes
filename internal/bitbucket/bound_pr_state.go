package bitbucket

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/scm"
)

func (h *Host) GetBoundPRState(ctx context.Context, pr *scm.PR) (scm.PRState, error) {
	if pr == nil {
		return "", errors.New("pull request is required")
	}
	held, err := url.Parse(strings.TrimSpace(pr.URL))
	if err != nil {
		return "", err
	}
	parts := strings.Split(strings.Trim(held.Path, "/"), "/")
	if held.Scheme != "https" || !strings.EqualFold(held.Host, "bitbucket.org") || held.User != nil || held.RawQuery != "" || held.Fragment != "" || len(parts) != 4 || parts[0] == "" || parts[1] == "" || parts[2] != "pull-requests" {
		return "", errors.New("expected Bitbucket pull request URL")
	}
	id, err := strconv.Atoi(parts[3])
	if err != nil || id <= 0 {
		return "", errors.New("invalid Bitbucket pull request number")
	}
	if err := scm.CheckHeldPR(pr, strconv.Itoa(id), pr.URL); err != nil {
		return "", err
	}
	got, err := h.client.GetPR(ctx, RepoRef{Workspace: parts[0], RepoSlug: parts[1]}, id)
	if err != nil {
		return "", err
	}
	if got == nil {
		return "", errors.New("missing Bitbucket pull request")
	}
	if err := scm.CheckHeldPR(pr, strconv.Itoa(got.ID), got.URL); err != nil {
		return "", err
	}
	return normalizePRState(got.State), nil
}

var _ scm.BoundPRStateReader = (*Host)(nil)
