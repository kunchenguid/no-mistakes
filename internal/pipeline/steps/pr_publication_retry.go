package steps

import (
	"fmt"
	"regexp"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/scm"
)

// gh wraps responses in several forms, including "GraphQL: ... (HTTP 502)".
// Explicit request, authorization or validation failures win over nested diagnostics.
var (
	prPermanent = regexp.MustCompile(`(?i)\b(http 4[0-9]{2}|unauthorized|forbidden|authentication|gh auth|bad credentials|validation failed|rate limit|permission denied)\b`)
	prTransient = regexp.MustCompile(`(?i)\b(http 5[0-9]{2}|unexpected EOF|connection reset( by peer)?)\b|: EOF(:|$)`)
)

func retryPRCall(sctx *pipeline.StepContext, operation string, call func(retry bool) (*scm.PR, error)) (*scm.PR, error) {
	const attempts = 3
	for attempt := 1; ; attempt++ {
		pr, err := call(attempt > 1)
		if err == nil || attempt == attempts || resolvedProviderForBody(sctx) != scm.ProviderGitHub ||
			prPermanent.MatchString(err.Error()) || !prTransient.MatchString(err.Error()) {
			return pr, err
		}
		delay := time.Duration(attempt) * time.Second
		sctx.Log(fmt.Sprintf("transient GitHub error during %s; retrying in %s (attempt %d/%d)", operation, delay, attempt+1, attempts))
		select {
		case <-sctx.Ctx.Done():
			return nil, sctx.Ctx.Err()
		case <-time.After(delay):
		}
	}
}

func findPublicationPR(sctx *pipeline.StepContext, host scm.Host, branch string) (*scm.PR, error) {
	found, err := host.FindPR(sctx.Ctx, branch, "")
	if err != nil {
		return nil, err
	}
	return bindExistingPR(sctx, host, found)
}

func createPublicationPR(sctx *pipeline.StepContext, host scm.Host, branch, base string, content scm.PRContent) (*scm.PR, error) {
	return retryPRCall(sctx, "PR creation", func(retry bool) (*scm.PR, error) {
		if retry {
			// The server may have created the PR before we lost its response.
			existing, err := findPublicationPR(sctx, host, branch)
			if err != nil {
				return nil, err
			}
			if existing != nil {
				reader, ok := host.(scm.PRContentReader)
				if !ok || existing.BaseBranch != base {
					return nil, fmt.Errorf("cannot confirm the target of the pull request found after creation")
				}
				actual, err := reader.GetPRContent(sctx.Ctx, existing)
				if err != nil {
					return nil, err
				}
				if actual != content {
					return nil, fmt.Errorf("pull request found after creation has different content; refusing to overwrite it")
				}
				return existing, nil
			}
		}
		return host.CreatePR(sctx.Ctx, branch, base, content)
	})
}

func updatePublicationPR(sctx *pipeline.StepContext, host scm.Host, pr *scm.PR, before, proposed scm.PRContent) (*scm.PR, error) {
	return retryPRCall(sctx, "PR update", func(retry bool) (*scm.PR, error) {
		if retry {
			// Reconcile a lost PATCH response without overwriting a concurrent edit.
			reader, ok := host.(scm.PRContentReader)
			if !ok {
				return nil, fmt.Errorf("cannot verify PR content before retrying update")
			}
			// Head verification may wait for propagation. Read the author's text afterwards.
			if err := verifyPublishedPR(sctx, host, pr); err != nil {
				return nil, err
			}
			current, err := reader.GetPRContent(sctx.Ctx, pr)
			if err != nil {
				return nil, err
			}
			if current.Body == proposed.Body && (proposed.Title == "" || current.Title == proposed.Title) {
				return pr, nil
			}
			if current != before {
				return nil, fmt.Errorf("PR content changed before retrying update; refusing to overwrite newer text")
			}
		}
		return host.UpdatePR(sctx.Ctx, pr, proposed)
	})
}
