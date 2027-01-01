package steps

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/forgecontext"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/scm"
)

func publicationContext(t *testing.T) *pipeline.StepContext {
	return &pipeline.StepContext{
		Ctx: t.Context(), Log: func(s string) { t.Log(s) },
		Run: &db.Run{}, Repo: &db.Repo{},
		ForgeContext: &forgecontext.Context{Provider: scm.ProviderGitHub},
	}
}

func TestPRRetryBudget(t *testing.T) {
	for _, tc := range []struct {
		diagnostic string
		attempts   int
	}{
		{"gh pr list: HTTP 502: Bad Gateway", 3},
		{"gh pr create: unexpected EOF: exit status 1", 3},
		{"gh api PATCH pull request: read: connection reset by peer", 3},
		{"gh pr list: Post https://api.github.com/graphql: EOF: exit status 1", 3},
		{"HTTP 422: validation failed", 1},
		{"HTTP 403: proxy returned HTTP 502", 1},
		{"authentication failed: unexpected EOF", 1},
		{"HTTP 429: rate limit exceeded", 1},
		{"run gh auth login: HTTP 502", 1},
		{"parse gh pr list JSON: unexpected end of JSON input", 1},
	} {
		t.Run(tc.diagnostic, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				sctx := publicationContext(t)
				start := time.Now()
				var calls []time.Duration
				failure := errors.New(tc.diagnostic)
				_, err := retryPRCall(sctx, "PR lookup", func(bool) (*scm.PR, error) {
					calls = append(calls, time.Since(start))
					return nil, failure
				})
				if !errors.Is(err, failure) || !slices.Equal(calls, []time.Duration{0, time.Second, 3 * time.Second}[:tc.attempts]) {
					t.Fatalf("attempts at %v, err %v", calls, err)
				}
			})
		})
	}
}

type retryPublicationHost struct {
	scm.Host
	pr      *scm.PR
	live    scm.PRContent
	applied bool
	calls   []string
}

func (h *retryPublicationHost) FindPR(context.Context, string, string) (*scm.PR, error) {
	h.calls = append(h.calls, "find")
	return h.pr, nil
}
func (h *retryPublicationHost) GetPRContent(context.Context, *scm.PR) (scm.PRContent, error) {
	h.calls = append(h.calls, "read")
	return h.live, nil
}
func (h *retryPublicationHost) CreatePR(_ context.Context, _, base string, c scm.PRContent) (*scm.PR, error) {
	h.calls = append(h.calls, "create")
	if h.applied || len(h.calls) > 1 {
		h.pr = &scm.PR{URL: "https://github.com/test/repo/pull/2", BaseBranch: base}
		h.live = c
	}
	if len(h.calls) == 1 {
		return nil, errors.New("gh pr create: HTTP 503")
	}
	return h.pr, nil
}
func (h *retryPublicationHost) UpdatePR(_ context.Context, pr *scm.PR, c scm.PRContent) (*scm.PR, error) {
	h.calls = append(h.calls, "update")
	if h.applied || len(h.calls) > 1 {
		h.live = c
	}
	if len(h.calls) == 1 {
		return nil, errors.New("gh api PATCH pull request: unexpected EOF")
	}
	return pr, nil
}

func TestPRRetryReconcilesLostResponse(t *testing.T) {
	for _, applied := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			sctx := publicationContext(t)
			h := &retryPublicationHost{applied: applied}
			before := scm.PRContent{Title: "test", Body: "first"}
			pr, err := createPublicationPR(sctx, h, "branch", "main", before)
			want := []string{"create", "find", "create"}
			if applied {
				want[2] = "read"
			}
			if err != nil || pr == nil || pr != h.pr || !slices.Equal(h.calls, want) {
				t.Fatalf("create %v: %v", h.calls, err)
			}
			h.calls = nil
			next := scm.PRContent{Title: "test", Body: "new"}
			_, err = updatePublicationPR(sctx, h, pr, before, next)
			want = []string{"update", "read"}
			if !applied {
				want = append(want, "update")
			}
			if err != nil || h.live != next || !slices.Equal(h.calls, want) {
				t.Fatalf("update %v: %v", h.calls, err)
			}
		})
	}
}

func TestPRRetryRefusesForeignChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sctx := publicationContext(t)
		h := &retryPublicationHost{pr: &scm.PR{BaseBranch: "main"}, live: scm.PRContent{Body: "edited externally"}}
		proposal := scm.PRContent{Body: "new"}
		if _, err := createPublicationPR(sctx, h, "branch", "main", proposal); err == nil || !slices.Equal(h.calls, []string{"create", "find", "read"}) {
			t.Fatalf("unexpected PR adoption: %v %v", h.calls, err)
		}
		h.calls = nil
		if _, err := updatePublicationPR(sctx, h, h.pr, scm.PRContent{Body: "old"}, proposal); err == nil || !slices.Equal(h.calls, []string{"update", "read"}) {
			t.Fatalf("unexpected PR overwrite: %v %v", h.calls, err)
		}
	})
}

func TestPRRetryCancellationAndOtherForges(t *testing.T) {
	sctx := publicationContext(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	sctx.Ctx = ctx
	calls := 0
	failure := errors.New("HTTP 502")
	request := func(bool) (*scm.PR, error) { calls++; cancel(); return nil, failure }
	if _, err := retryPRCall(sctx, "PR lookup", request); !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("cancelled: calls=%d err=%v", calls, err)
	}
	sctx.Ctx = t.Context()
	sctx.ForgeContext.Provider = scm.ProviderGitLab
	if _, err := retryPRCall(sctx, "PR lookup", request); !errors.Is(err, failure) || calls != 2 {
		t.Fatalf("GitLab: calls=%d err=%v", calls, err)
	}
}

type editingPRHost struct {
	*retryPublicationHost
	previous string
}

func (h *editingPRHost) VerifyPRHead(context.Context, *scm.PR, string, string) error {
	h.calls = append(h.calls, "verify")
	if h.previous != "" {
		previous := h.previous
		h.previous = ""
		return &scm.PRHeadChangedError{HeadSHA: previous}
	}
	h.live.Body = "author edit while the head caught up"
	return nil
}

func TestPRRetryProtectsEditDuringHeadVerification(t *testing.T) {
	t.Parallel()
	sctx, previous, _ := prLagPublishedContext(t, "new_run")
	sctx.ForgeContext = &forgecontext.Context{Provider: scm.ProviderGitHub}
	before := scm.PRContent{Body: "old"}
	h := &editingPRHost{retryPublicationHost: &retryPublicationHost{live: before}, previous: previous}
	_, err := updatePublicationPR(sctx, h, &scm.PR{BaseBranch: "main"}, before, scm.PRContent{Body: "new"})
	if err == nil || h.live.Body != "author edit while the head caught up" || !slices.Equal(h.calls, []string{"update", "verify", "verify", "read"}) {
		t.Fatalf("retry should preserve the edit: calls=%v live=%+v err=%v", h.calls, h.live, err)
	}
}
