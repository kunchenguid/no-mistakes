package gitlab

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/scm"
)

// gitlabLockedState is the state GitLab holds a merge request in while a merge
// is in progress. It is transient: a failed merge returns the merge request to
// opened, so the parked-gate observer must not read it as closed.
const gitlabLockedState = "locked"

// GetBoundPRState reads the state of exactly the merge request that pr.URL
// names, for the parked-gate observer (issue #1914). Unlike GetPRState (the CI
// gate's read, which is unchanged), it passes the held URL's project to
// --repo, so an ambient GITLAB_REPO cannot redirect the read to a same-numbered
// merge request in another project. It also refuses a response whose IID or
// web_url names a different merge request, and reports locked as unresolved.
func (h *Host) GetBoundPRState(ctx context.Context, pr *scm.PR) (scm.PRState, error) {
	if pr == nil {
		return "", errors.New("merge request is required")
	}
	held := strings.TrimSpace(pr.URL)
	number, err := h.parseMergeRequestURL(ctx, held)
	if err != nil {
		return "", err
	}
	if n := strings.TrimSpace(pr.Number); n != "" && n != strconv.Itoa(number) {
		return "", errors.New("merge request number does not match the held URL")
	}
	parsed, err := url.Parse(held)
	if err != nil {
		return "", err
	}
	project, _, ok := mergeRequestURLPath(parsed)
	if !ok {
		return "", errors.New("expected GitLab merge request URL")
	}
	repo := parsed.Scheme + "://" + parsed.Host + "/" + strings.Join(project, "/")
	mr, err := h.viewMRInRepository(ctx, strconv.Itoa(number), repo)
	if err != nil {
		return "", err
	}
	if mr.IID != number || !sameMergeRequestURL(mr.WebURL, held) {
		return "", errors.New("glab mr view: response names a different merge request")
	}
	if strings.EqualFold(strings.TrimSpace(mr.State), gitlabLockedState) {
		return scm.PRState(strings.ToUpper(gitlabLockedState)), nil
	}
	return normalizePRState(mr.State), nil
}

func sameMergeRequestURL(a, b string) bool {
	normalize := func(s string) string { return strings.TrimRight(strings.TrimSpace(s), "/") }
	return normalize(a) != "" && strings.EqualFold(normalize(a), normalize(b))
}

var _ scm.BoundPRStateReader = (*Host)(nil)
