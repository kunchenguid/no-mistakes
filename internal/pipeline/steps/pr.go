package steps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/conventional"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/safepath"
	"github.com/kunchenguid/no-mistakes/internal/scm"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// PRStep creates or updates a pull request via the provider CLI or API.
type PRStep struct {
	// host overrides the SCM boundary for tests of publication composition.
	// Production always constructs the configured provider below.
	host scm.Host
	// mediaUploader uploads image/video evidence at PR render time. Nil uses
	// the GitHub host's user-attachments client. Tests inject a stub so they
	// never talk to live GitHub.
	mediaUploader userAssetUploader
	// titleReplaced is set on the drafting copy when a supplied title
	// will replace the drafted one, so the drafted title is neither validated
	// nor formatted: discarded text must not block publishing.
	titleReplaced bool

	headProofUnavailable string
	// titleCheckTimeout overrides prTitleCheckTimeout so tests can prove a
	// hung pr.title_check is a rejection without waiting minutes.
	titleCheckTimeout time.Duration
	// gitlabUploader uploads image evidence to a GitLab project. Nil uses the
	// GitLab host. Tests inject a stub so they never talk to live GitLab.
	gitlabUploader gitlabEvidenceUploader
}

type prContent struct {
	Title       string         `json:"title"`
	Body        string         `json:"body"`
	IntentBrief *prIntentBrief `json:"intent_brief,omitempty"`
}

var prContentSchema = json.RawMessage(`{
	"type": "object",
	"properties": {
		"title": {"type": "string", "description": "Concise pull request title following repository configuration"},
		"body": {"type": "string", "description": "GitHub-flavored markdown body starting with ## What Changed. Plain text, NOT JSON."}
	},
	"required": ["title", "body"]
}`)

var prContentBriefSchema = json.RawMessage(`{
	"type": "object",
	"properties": {
		"title": {"type": "string", "description": "Concise pull request title following repository configuration"},
		"body": {"type": "string", "description": "GitHub-flavored markdown body starting with ## What Changed. Plain text, NOT JSON."},
		"intent_brief": {
			"type": "object", "properties": {
				"goal": {"type": "string", "maxLength": 200},
				"why": {"type": "array", "maxItems": 3, "items": {"type": "string", "maxLength": 220}},
				"scope": {"type": "array", "maxItems": 3, "items": {"type": "string", "maxLength": 220}},
				"out_of_scope": {"type": "array", "maxItems": 3, "items": {"type": "string", "maxLength": 220}}
			}, "required": ["goal", "why", "scope", "out_of_scope"], "additionalProperties": false
		}
	},
	"required": ["title", "body", "intent_brief"]
}`)

var prTitleSchema = json.RawMessage(`{
	"type": "object",
	"properties": {
		"title": {"type": "string", "description": "Bare concise pull request title text"}
	},
	"required": ["title"]
}`)

var prTitleBriefSchema = json.RawMessage(`{
	"type": "object",
	"properties": {
		"title": {"type": "string", "description": "Bare concise pull request title text"},
		"intent_brief": {
			"type": "object", "properties": {
				"goal": {"type": "string", "maxLength": 200},
				"why": {"type": "array", "maxItems": 3, "items": {"type": "string", "maxLength": 220}},
				"scope": {"type": "array", "maxItems": 3, "items": {"type": "string", "maxLength": 220}},
				"out_of_scope": {"type": "array", "maxItems": 3, "items": {"type": "string", "maxLength": 220}}
			}, "required": ["goal", "why", "scope", "out_of_scope"], "additionalProperties": false
		}
	},
	"required": ["title", "intent_brief"]
}`)

const (
	githubPullRequestBodyHardLimitChars = 65536
	// Count bytes, not runes, so multi-byte markdown still stays under
	// GitHub's character limit with room for provider-side formatting drift.
	pullRequestBodySafetyBufferBytes = 2048
	maxPullRequestBodyBytes          = githubPullRequestBodyHardLimitChars - pullRequestBodySafetyBufferBytes
	minLatestPipelineUpdateBytes     = 256
)

type pipelineUpdateGroup struct {
	header string
	units  []string
	footer string
}

func (s *PRStep) Name() types.StepName { return types.StepPR }

func (s *PRStep) Execute(sctx *pipeline.StepContext) (*pipeline.StepOutcome, error) {
	if sctx.Run.Integration != nil {
		if _, err := sctx.Run.Integration.RuntimeURL(sctx.Ctx, sctx.Repo.WorkingPath); err != nil {
			return nil, err
		}
	}
	step := *s
	s = &step
	sctx.PublicIntentBrief = ""
	s.headProofUnavailable = ""
	if err := assertPipelineHeadContinuity(sctx, s.Name()); err != nil {
		return nil, err
	}
	ctx := sctx.Ctx

	branch := sctx.Run.Branch
	if strings.HasPrefix(branch, "refs/heads/") {
		branch = strings.TrimPrefix(branch, "refs/heads/")
	}
	baseBranch := targetPRBaseBranch(sctx)
	if branch == baseBranch {
		if err := refuseSkipWithClosingIssues(sctx, fmt.Sprintf("the branch is the PR base branch %s", branch)); err != nil {
			return nil, err
		}
		sctx.Log(fmt.Sprintf("skipping PR creation on base branch %s", branch))
		logSuppliedPRTextUnused(sctx, "PR creation was skipped")
		return &pipeline.StepOutcome{Skipped: true}, nil
	}
	provider := resolvedProvider(sctx)
	host := s.host
	var skipReason string
	if host == nil {
		host, skipReason = buildHost(sctx, provider)
	}
	if host == nil {
		if err := refuseSkipWithClosingIssues(sctx, skipReason); err != nil {
			return nil, err
		}
		sctx.Log(fmt.Sprintf("skipping PR creation: %s", skipReason))
		logSuppliedPRTextUnused(sctx, "PR creation was skipped")
		return &pipeline.StepOutcome{Skipped: true, SkipReason: skipReason}, nil
	}
	if err := host.Available(ctx); err != nil {
		if pluginContractBroken(err) {
			return nil, err
		}
		if err := refuseSkipWithClosingIssues(sctx, err.Error()); err != nil {
			return nil, err
		}
		sctx.Log(fmt.Sprintf("skipping PR creation: %v", err))
		logSuppliedPRTextUnused(sctx, "PR creation was skipped")
		return &pipeline.StepOutcome{Skipped: true, SkipReason: err.Error()}, nil
	}

	if _, err := publishedPRPushBinding(sctx, host); err != nil {
		return nil, err
	}
	_, verifiesHead := host.(scm.PRHeadVerifier)
	if !verifiesHead {
		s.headProofUnavailable = fmt.Sprintf("PR head proof unavailable for provider %s; the exact pushed head was not verified.", provider)
		sctx.Log(s.headProofUnavailable)
	}

	// Capture live author content before model drafting. An unreadable
	// provider cannot promise template preservation.
	var template string
	if name := configuredPRTemplate(sctx); name != "" {
		if _, ok := host.(scm.PRContentReader); !ok {
			return nil, fmt.Errorf("pr.template requires raw PR content reads; this provider is unsupported")
		}
		var err error
		template, err = loadPRTemplate(ctx, sctx.WorkDir, sctx.Config.TrustedConfigSHA, name)
		if err != nil {
			return nil, err
		}
	}
	bodyLimit := scm.HostMaxPRBodyChars(host)
	sctx.Log(fmt.Sprintf("checking for existing pull request on branch %s...", branch))
	existing, err := host.FindPR(ctx, branch, "")
	if err != nil {
		return nil, err
	}
	existing, err = bindExistingPR(sctx, host, existing)
	if err != nil {
		return nil, err
	}
	requestedBaseBranch := runPRBaseBranch(sctx)
	if existing != nil && observedBaseBranch(sctx) != "" {
		// Restarted validation used the adopted base. Preserve that scope
		// instead of restoring the original target after Review and Test.
		baseBranch = observedBaseBranch(sctx)
		requestedBaseBranch = ""
	}
	if existing != nil && !sctx.EvalReplay {
		liveBase := strings.TrimSpace(existing.BaseBranch)
		if liveBase != "" && liveBase != baseBranch {
			lookupCtx, cancel := context.WithTimeout(ctx, fetchUpstreamTimeout)
			sha, lookupErr := git.LsRemote(lookupCtx, sctx.WorkDir, resolveUpstreamURL(sctx), "refs/heads/"+baseBranch)
			if lookupErr != nil && errors.Is(lookupCtx.Err(), context.DeadlineExceeded) {
				lookupErr = fmt.Errorf("%w; check upstream connectivity and retry: %v", context.DeadlineExceeded, lookupErr)
			}
			cancel()
			if lookupErr != nil {
				return nil, fmt.Errorf("look up PR base branch %q: %w", baseBranch, lookupErr)
			}
			if sha == "" {
				baseBranch = liveBase
				// Apply the deleted-target fallback to both update paths without
				// changing recorded intent or creating a config-only retarget.
				if requestedBaseBranch != "" {
					requestedBaseBranch = liveBase
				}
			}
		}
	}
	baseSHA, err := resolveBranchBaseSHA(ctx, sctx, sctx.Run.BaseSHA, baseBranch)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		applied := sctx.Run.PRTextAppliedAt != nil
		freshTitle := sctx.Run.PRTitleFresh && !applied && suppliedPRTitle(sctx) != ""
		freshBody := sctx.Run.PRBodyFresh && !applied && suppliedPRBody(sctx) != ""
		if err := verifyPublishedPR(sctx, host, existing); err != nil {
			return nil, err
		}
		var live scm.PRContent
		if reader, ok := host.(scm.PRContentReader); ok {
			live, err = reader.GetPRContent(ctx, existing)
			if err != nil {
				return nil, fmt.Errorf("read existing PR before publication: %w", err)
			}
		} else if template != "" || keepsPRUpdateText(sctx) || freshBody {
			if freshBody {
				return nil, fmt.Errorf("provider cannot read existing PR content for a supplied description")
			}
			if template == "" {
				return nil, fmt.Errorf("provider cannot read existing PR content for pr.update_text: keep")
			}
			return nil, fmt.Errorf("provider cannot read existing PR content for author-safe template updates")
		}
		// Claim after the live read and before composition, so a reattach can
		// add references until the body is actually being composed.
		if err := claimClosingIssueRefs(sctx, host, provider); err != nil {
			return nil, err
		}
		sctx.Log(fmt.Sprintf("pull request already exists: %s, updating...", describePR(existing)))
		ownedBody := template != "" || hasPRAppendixMarkers(live.Body) || keepsPRUpdateText(sctx) || freshBody
		keepAppliedTitle := !ownedBody && applied && sctx.Run.PRTitleFresh && suppliedPRTitle(sctx) != ""
		if applied && !keepAppliedTitle {
			logSuppliedPRTextUnused(sctx, "it was already applied earlier in this run, so later edits on the pull request are kept")
		} else if !applied && !freshTitle && !freshBody {
			logSuppliedPRTextUnused(sctx, "the pull request already exists, and inherited text does not request an update")
		}
		updated := existing
		// Removing pr.template must not switch an already owned body back to
		// destructive drafting. Its live author narrative still wins.
		// update_text: keep uses that same path when no template is configured.
		if ownedBody {
			if _, err := parsePROwnedBody(live.Body); err != nil && !(freshBody && errors.Is(err, errUnownedLegacyAttestation)) {
				if errors.Is(err, errUnownedLegacyAttestation) && template == "" && keepsPRUpdateText(sctx) {
					return nil, fmt.Errorf("existing PR has an unowned legacy attestation; explicitly separate its generated evidence from the narrative once before using pr.update_text: keep")
				}
				return nil, err
			}
			var emptyNarrative string
			var title string
			if freshBody && template != "" {
				if heading, missing := missingTemplateHeading(template, suppliedPRBody(sctx)); missing {
					return nil, fmt.Errorf("supplied PR description must keep every pr.template top-level # heading with the same text and order; %q is missing, changed or out of order", heading)
				}
			}
			if needsPRIntentBrief(sctx) {
				if template != "" && !freshBody {
					if live.Body == "" {
						drafter := *s
						drafter.titleReplaced = freshTitle
						draft, err := drafter.draftTemplateNarrative(sctx, branch, baseBranch, baseSHA, template)
						if err != nil {
							return nil, err
						}
						emptyNarrative = neutralizeAttestationMarkers(provider, draft.Body)
						title = draft.Title
					} else {
						if sctx.Config.PR.TitleFormat != "" && !freshTitle {
							title, err = s.draftConfiguredPRTitle(sctx, branch, baseBranch, baseSHA)
							if err != nil {
								return nil, err
							}
						} else if err := s.draftPRIntentBrief(sctx, branch, baseBranch, baseSHA); err != nil {
							return nil, err
						}
					}
				} else if sctx.Config != nil && sctx.Config.PR.TitleFormat != "" && !freshTitle {
					title, err = s.draftConfiguredPRTitle(sctx, branch, baseBranch, baseSHA)
					if err != nil {
						return nil, err
					}
				} else if err := s.draftPRIntentBrief(sctx, branch, baseBranch, baseSHA); err != nil {
					return nil, err
				}
			} else if live.Body == "" && template != "" && !freshBody {
				drafter := *s
				drafter.titleReplaced = freshTitle
				draft, err := drafter.draftTemplateNarrative(sctx, branch, baseBranch, baseSHA, template)
				if err != nil {
					return nil, err
				}
				emptyNarrative = neutralizeAttestationMarkers(provider, draft.Body)
				title = draft.Title
			} else if sctx.Config != nil && sctx.Config.PR.TitleFormat != "" && !freshTitle {
				title, err = s.draftConfiguredPRTitle(sctx, branch, baseBranch, baseSHA)
				if err != nil {
					return nil, err
				}
			}
			if freshTitle {
				title, err = renderSuppliedPRTitle(sctx, suppliedPRTitle(sctx))
				if err != nil {
					return nil, err
				}
			}
			title, err = s.enforcePRTitleCheck(sctx, title, freshTitle, branch, baseBranch, baseSHA)
			if err != nil {
				return nil, err
			}
			appendix, err := s.buildPRAppendix(sctx, provider)
			if err != nil {
				return nil, err
			}
			if err := retargetExistingPRIfNeeded(sctx, host, existing, requestedBaseBranch); err != nil {
				return nil, err
			}
			var narrative *string
			if freshBody {
				body := neutralizeAttestationMarkers(provider, suppliedPRBody(sctx))
				narrative = &body
			}
			if err := updateOwnedPRWithNarrative(sctx, host, existing, live, title, emptyNarrative, appendix, bodyLimit, narrative); err != nil {
				return nil, err
			}
		} else {
			drafter := *s
			drafter.titleReplaced = freshTitle || keepAppliedTitle
			content, err := drafter.buildPRContent(sctx, branch, baseBranch, baseSHA, provider, bodyLimit)
			if err != nil {
				return nil, err
			}
			if freshTitle || keepAppliedTitle {
				content, err = applySuppliedPRTitle(sctx, content)
				if err != nil {
					return nil, err
				}
			}
			content.Title, err = s.enforcePRTitleCheck(sctx, content.Title, freshTitle || keepAppliedTitle, branch, baseBranch, baseSHA)
			if err != nil {
				return nil, err
			}
			if err := verifyClosingIssuesInBody(content.Body, sctx); err != nil {
				return nil, err
			}
			if err := verifyPRHeadProofDisclosure(content.Body, s.headProofUnavailable, bodyLimit); err != nil {
				return nil, err
			}
			if err := retargetExistingPRIfNeeded(sctx, host, existing, requestedBaseBranch); err != nil {
				return nil, err
			}
			updated, err = host.UpdatePR(ctx, existing, scm.PRContent{Title: content.Title, Body: content.Body})
			if err != nil {
				// A revalidation cycle may already have pushed a repaired head. Its
				// attestation is part of delivery, so CI must not run after a failed
				// update while the existing body still binds the previous head.
				return nil, fmt.Errorf("update existing pull request: %w", err)
			}
		}
		if err := verifyClosingIssues(ctx, host, updated, sctx); err != nil {
			return nil, err
		}
		if err := verifyPublishedPR(sctx, host, updated); err != nil {
			return nil, err
		}
		if freshTitle || freshBody {
			if err := markSuppliedPRTextApplied(sctx); err != nil {
				return nil, err
			}
		}
		if updated != nil && updated.URL != "" {
			if err := sctx.DB.UpdateRunPRURL(sctx.Run.ID, updated.URL); err != nil {
				slog.Warn("failed to persist PR URL", "run", sctx.Run.ID, "url", updated.URL, "err", err)
			}
			return &pipeline.StepOutcome{PRURL: updated.URL}, nil
		}
		return &pipeline.StepOutcome{}, nil
	}

	if err := claimClosingIssueRefs(sctx, host, provider); err != nil {
		return nil, err
	}
	suppliedBody := suppliedPRBody(sctx) != ""
	var content prContent
	if suppliedBody {
		// Like pr.template, an owned body is only promised where the created
		// body can be read back and later runs can preserve it.
		if _, ok := host.(scm.PRContentReader); !ok || !supportsPRTemplates(provider) {
			return nil, fmt.Errorf("a supplied PR description requires raw PR content reads; this provider is unsupported")
		}
		content, err = s.buildSuppliedPRContent(sctx, branch, baseBranch, baseSHA, template, provider, bodyLimit)
	} else {
		drafter := *s
		drafter.titleReplaced = suppliedPRTitle(sctx) != ""
		content, err = drafter.buildPRContent(sctx, branch, baseBranch, baseSHA, provider, bodyLimit)
		if err == nil {
			content, err = applySuppliedPRTitle(sctx, content)
		}
	}
	if err != nil {
		return nil, err
	}
	content.Title, err = s.enforcePRTitleCheck(sctx, content.Title, suppliedPRTitle(sctx) != "", branch, baseBranch, baseSHA)
	if err != nil {
		return nil, err
	}
	if err := verifyClosingIssuesInBody(content.Body, sctx); err != nil {
		return nil, err
	}
	if err := verifyPRHeadProofDisclosure(content.Body, s.headProofUnavailable, bodyLimit); err != nil {
		return nil, err
	}
	sctx.Log("creating pull request...")
	created, err := host.CreatePR(ctx, branch, baseBranch, scm.PRContent{Title: content.Title, Body: content.Body})
	if err != nil {
		return nil, err
	}
	if sctx.Run.PRTitleFresh || sctx.Run.PRBodyFresh {
		if err := markSuppliedPRTextApplied(sctx); err != nil {
			return nil, err
		}
	}
	if created == nil || strings.TrimSpace(created.URL) == "" {
		if template != "" || keepsPRUpdateText(sctx) || suppliedBody {
			return nil, fmt.Errorf("%s create returned no readable PR identity", createdOwnedBodyOwner(template, suppliedBody))
		}
		if len(sctx.ClosingIssueRefs) > 0 {
			return nil, fmt.Errorf("verify closing issues: created pull request identity is unavailable")
		}
		if verifiesHead {
			return nil, fmt.Errorf("verify published PR: created pull request identity is unavailable")
		}
		return &pipeline.StepOutcome{}, nil
	}
	if !verifiesHead {
		sctx.Log(fmt.Sprintf("created pull request: %s", created.URL))
		if err := sctx.DB.UpdateRunPRURL(sctx.Run.ID, created.URL); err != nil {
			slog.Warn("failed to persist PR URL", "run", sctx.Run.ID, "url", created.URL, "err", err)
		}
	}
	if template != "" || keepsPRUpdateText(sctx) || suppliedBody {
		owner := createdOwnedBodyOwner(template, suppliedBody)
		reader, ok := host.(scm.PRContentReader)
		if !ok {
			return nil, fmt.Errorf("provider cannot verify the created body for %s", owner)
		}
		actual, err := reader.GetPRContent(ctx, created)
		if err != nil {
			return nil, fmt.Errorf("verify created PR for %s: %w", owner, err)
		}
		if actual.Body != content.Body {
			return nil, fmt.Errorf("created PR body differs from the proposed %s and evidence; refusing successful publication", owner)
		}
	}
	if err := verifyClosingIssues(ctx, host, created, sctx); err != nil {
		return nil, err
	}
	if verifiesHead {
		if err := verifyPublishedPR(sctx, host, created); err != nil {
			return nil, err
		}
		if err := sctx.DB.UpdateRunPRURL(sctx.Run.ID, created.URL); err != nil {
			return nil, fmt.Errorf("persist verified PR URL: %w", err)
		}
		sctx.Log(fmt.Sprintf("created pull request: %s", created.URL))
	}
	return &pipeline.StepOutcome{PRURL: created.URL}, nil
}

func markSuppliedPRTextApplied(sctx *pipeline.StepContext) error {
	if sctx.Run.PRTextAppliedAt != nil {
		return nil
	}
	ts, err := sctx.DB.MarkRunPRTextApplied(sctx.Run.ID)
	if err != nil {
		return fmt.Errorf("record supplied PR text publication: %w", err)
	}
	sctx.Run.PRTextAppliedAt = &ts
	return nil
}

// retargetExistingPRIfNeeded moves an already-open PR onto the effective
// per-run target when the live forge base disagrees. Execute applies the
// deleted-target fallback before calling this helper. Repo-config
// pr.base_branch changes still do not retarget: requested is empty in that
// path, so title and body update in place and CI keeps following the live
// forge base.
func retargetExistingPRIfNeeded(sctx *pipeline.StepContext, host scm.Host, existing *scm.PR, requested string) error {
	requested = strings.TrimSpace(requested)
	if requested == "" || existing == nil {
		return nil
	}
	actual := strings.TrimSpace(existing.BaseBranch)
	if actual == requested {
		return nil
	}
	if err := requireOwnedPRIdentity(sctx, existing); err != nil {
		return err
	}
	retargeter, ok := host.(scm.PRBaseRetargeter)
	if !ok {
		if actual == "" {
			return fmt.Errorf("existing pull request %s has no readable base branch, and this provider cannot retarget it to %s", describePR(existing), requested)
		}
		return fmt.Errorf("existing pull request %s targets %s, not %s, and this provider cannot retarget it", describePR(existing), actual, requested)
	}
	from := actual
	if from == "" {
		from = "its current base"
	}
	sctx.Log(fmt.Sprintf("retargeting existing pull request %s from %s to %s", describePR(existing), from, requested))
	if err := retargeter.SetPRBaseBranch(sctx.Ctx, existing, requested); err != nil {
		return fmt.Errorf("retarget pull request to %s: %w", requested, err)
	}
	existing.BaseBranch = requested
	return nil
}

// bindExistingPR prefers the run's persisted PR URL over a branch-only
// FindPR hit after GetPRState proves that identity is still open. A closed
// or merged persisted PR is stale: title/body update the discovered PR, and
// a per-run --base-branch retarget is refused rather than moving either
// object. First-attach (no persisted URL) keeps the discovered PR.
func bindExistingPR(sctx *pipeline.StepContext, host scm.Host, discovered *scm.PR) (*scm.PR, error) {
	owned := runPRURL(sctx)
	if owned == "" {
		return discovered, nil
	}
	if host == nil {
		return nil, fmt.Errorf("read persisted pull request %s state: host unavailable", owned)
	}
	ownedPR := discovered
	if !samePRIdentity(owned, discovered) {
		ownedPR = prFromOwnedURL(owned)
	}
	ctx := context.Background()
	if sctx != nil && sctx.Ctx != nil {
		ctx = sctx.Ctx
	}
	state, err := host.GetPRState(ctx, ownedPR)
	if err != nil {
		return nil, fmt.Errorf("read persisted pull request %s state: %w", owned, err)
	}
	if state != scm.PRStateOpen {
		if runPRBaseBranch(sctx) != "" {
			return nil, fmt.Errorf("persisted pull request %s is stale (%s); refusing to retarget another pull request", owned, strings.ToLower(string(state)))
		}
		return discovered, nil
	}
	existing := discovered
	if !samePRIdentity(owned, discovered) {
		existing = ownedPR
		if sctx != nil && sctx.Log != nil {
			sctx.Log(fmt.Sprintf("using persisted pull request %s instead of discovered %s", owned, describePR(discovered)))
		}
	}
	if strings.TrimSpace(existing.BaseBranch) != "" {
		return existing, nil
	}
	reader, ok := host.(scm.PRBaseBranchReader)
	if !ok {
		return existing, nil
	}
	base, err := reader.GetPRBaseBranch(ctx, existing)
	if err != nil {
		return nil, fmt.Errorf("read persisted pull request %s: %w", owned, err)
	}
	existing.BaseBranch = strings.TrimSpace(base)
	return existing, nil
}

func prFromOwnedURL(owned string) *scm.PR {
	pr := &scm.PR{URL: owned}
	if n, err := scm.ExtractPRNumber(owned); err == nil {
		pr.Number = n
	}
	return pr
}

// requireOwnedPRIdentity fails closed unless the PR about to be mutated is
// proven to be the run's persisted review object. Retarget uses this before
// any base move. Title/body update of a first-attach FindPR hit (no
// persisted URL) still proceeds so a later pr.base_branch change updates
// the open PR instead of opening a duplicate.
func requireOwnedPRIdentity(sctx *pipeline.StepContext, existing *scm.PR) error {
	owned := runPRURL(sctx)
	if owned == "" {
		return fmt.Errorf("refusing to retarget pull request %s: this run has no persisted PR identity", describePR(existing))
	}
	if samePRIdentity(owned, existing) {
		return nil
	}
	return fmt.Errorf("discovered pull request %s does not match this run's persisted pull request %s", describePR(existing), owned)
}

func runPRURL(sctx *pipeline.StepContext) string {
	if sctx == nil || sctx.Run == nil || sctx.Run.PRURL == nil {
		return ""
	}
	return strings.TrimSpace(*sctx.Run.PRURL)
}

func samePRIdentity(ownedURL string, discovered *scm.PR) bool {
	ownedURL = strings.TrimRight(strings.TrimSpace(ownedURL), "/")
	if ownedURL == "" || discovered == nil {
		return false
	}
	discoveredURL := strings.TrimRight(strings.TrimSpace(discovered.URL), "/")
	if discoveredURL != "" {
		return strings.EqualFold(ownedURL, discoveredURL)
	}
	ownedNum, err := scm.ExtractPRNumber(ownedURL)
	if err != nil || ownedNum == "" {
		return false
	}
	return discovered.Number != "" && discovered.Number == ownedNum
}

func describePR(pr *scm.PR) string {
	if pr == nil {
		return ""
	}
	if pr.URL != "" {
		return pr.URL
	}
	if pr.Number != "" {
		return "#" + pr.Number
	}
	return ""
}

// buildPRContent drafts the pull request title and body and then applies the
// publication redaction boundary. New template bodies and author-preserving
// updates use composeOwnedPRContent, which calls the same redactPRContent owner
// before stamping its integrity guard. This covers every source: agent-authored
// prose, extracted user intent, findings, fix summaries, step errors, artifact
// paths, artifact captions, and captured output embedded from evidence files.
//
// The scrub deliberately sits here rather than at each of those sources. A
// per-source scrub is a set of guards that has to be complete to work, and the
// next rendering path somebody adds is not going to have one; a boundary scrub
// covers sources nobody has written yet.
func (s *PRStep) buildPRContent(sctx *pipeline.StepContext, branch, baseBranch, baseSHA string, provider scm.Provider, bodyLimit int) (prContent, error) {
	if name := configuredPRTemplate(sctx); name != "" {
		if !supportsPRTemplates(provider) {
			return prContent{}, fmt.Errorf("pr.template is unsupported by this provider")
		}
		template, err := loadPRTemplate(sctx.Ctx, sctx.WorkDir, sctx.Config.TrustedConfigSHA, name)
		if err != nil {
			return prContent{}, err
		}
		content, err := s.draftTemplateNarrative(sctx, branch, baseBranch, baseSHA, template)
		if err != nil {
			return prContent{}, err
		}
		appendix, err := s.buildPRAppendix(sctx, provider)
		if err != nil {
			return prContent{}, err
		}
		narrative := neutralizeAttestationMarkers(provider, content.Body)
		appendix = appendIssuesSection(appendix, issuesSection(sctx, narrative))
		return composeOwnedPRContent(prOwnedBody{before: narrative}, provider, content.Title, appendix, bodyLimit, sctx.WorkDir, nmWorktreesRoot())
	}
	content, err := s.draftPRContent(sctx, branch, baseBranch, baseSHA, provider, bodyLimit)
	if err != nil {
		return prContent{}, err
	}
	// A kept draft is already an owned body. Redacting it again would change
	// bytes the integrity guard just stamped.
	if keepsPRUpdateText(sctx) {
		return content, nil
	}
	redacted := redactPRContent(content, provider, sctx.WorkDir, nmWorktreesRoot())
	if err := validateOwnedPRBudget(redacted.Body, bodyLimit); err != nil {
		return prContent{}, err
	}
	return redacted, nil
}

// redactPRContent removes the run worktree paths, the operator's home
// directory, and the control characters gh rewrites on read, from the content
// about to be published, and writes body line endings the way provider reads
// them back (normalizePRNewlines).
// Ordinary drafts call it after length caps; no step grows the text. Owned
// composition calls it before its integrity guard and non-truncating size check
// so publication cannot invalidate that guard.
func redactPRContent(content prContent, provider scm.Provider, runWorktree, worktreesRoot string) prContent {
	content.Title = safepath.RedactText(safepath.RedactWorktrees(neutralizePRControls(content.Title), runWorktree, worktreesRoot))
	content.Body = safepath.RedactText(safepath.RedactWorktrees(normalizePRNewlines(provider, neutralizePRControls(content.Body)), runWorktree, worktreesRoot))
	return content
}

func (s *PRStep) draftPRContent(sctx *pipeline.StepContext, branch, baseBranch, baseSHA string, provider scm.Provider, bodyLimit int) (prContent, error) {
	ctx := sctx.Ctx
	diffStat, _ := git.Run(ctx, sctx.WorkDir, "diff", "--stat", baseSHA+".."+sctx.Run.HeadSHA)
	if len(diffStat) > maxPRPromptInventoryBytes {
		diffStat, _ = git.Run(ctx, sctx.WorkDir, "diff", "--shortstat", baseSHA+".."+sctx.Run.HeadSHA)
	}
	finalDiff, err := git.Run(ctx, sctx.WorkDir, "diff", "--name-status", baseSHA+".."+sctx.Run.HeadSHA)
	if err != nil {
		return prContent{}, fmt.Errorf("read final branch diff: %w", err)
	}
	inventory := prPromptInventory(sctx, finalDiff, baseSHA)
	var pipelineMD, riskLine, testingMD, evidenceMD string
	if !keepsPRUpdateText(sctx) {
		pipelineMD, riskLine, testingMD, evidenceMD = s.buildPipelineSection(sctx, provider)
		if marker := extractPipelineAttestationMarker(pipelineMD); marker != "" &&
			((bodyLimit > 0 && scm.PRBodyLen(marker) > bodyLimit) || len(marker) > maxPullRequestBodyBytes) {
			return prContent{}, fmt.Errorf("pipeline attestation exceeds PR body limit")
		}
	}

	titleRules := prTitlePromptRules(sctx)
	scopeRules := prTitleScopeRules(sctx)
	prompt := fmt.Sprintf(`Draft a pull request title and summary for the full branch delta.

Context:
- branch: %s
- base commit: %s
- target commit: %s
- PR base branch: %s

Rules:
- Cover the full branch delta, not just the latest commit.
%s
%s
- Body: a "## What Changed" section in GitHub-flavored markdown. 1-3 concise bullet points describing the concrete changes in this branch (what code/behavior shifted), not the user's motivation. Do not include Intent, Risk Assessment, Testing, or Pipeline sections - those are prepended/appended separately. The body value must be plain markdown text, never a JSON object or serialized JSON string.
- Derive every body claim from the final diff. Inspect it directly when the paths and statuses below do not provide enough detail.
- Do not invent tests or behavior.

Diff stat:
%s

Final diff paths and statuses:
%s%s%s`, branch, baseSHA, sctx.Run.HeadSHA, baseBranch, titleRules, scopeRules, diffStat, inventory, prDraftIntentPromptSection(sctx), executionContextPromptSection(sctx.WorkDir))

	prompt += prIntentBriefPromptSection(sctx)
	prompt += prBodyBudgetPromptSection(bodyLimit)
	prompt += agent.MemoryFilesRule

	schema := prContentSchema
	if needsPRIntentBrief(sctx) {
		schema = prContentBriefSchema
	}
	result, err := sctx.RunAgentContext(ctx, agent.RunOpts{
		Purpose:    "pr-draft",
		Prompt:     prompt,
		CWD:        sctx.WorkDir,
		JSONSchema: schema,
		OnChunk:    sctx.LogChunk,
	})
	if err != nil {
		slog.Warn("agent failed for PR content, using fallback", "error", err)
		fallback, fallbackErr := s.fallbackPRContent(sctx, finalDiff, riskLine, testingMD, pipelineMD, evidenceMD, bodyLimit, provider)
		return fallback, fallbackErr
	}

	var content prContent
	if result != nil && result.Output != nil {
		if err := json.Unmarshal(result.Output, &content); err == nil {
			if err := acceptPRIntentBrief(sctx, content.IntentBrief); err != nil {
				return prContent{}, err
			}
			content.Title = strings.TrimSpace(content.Title)
			content.Body = strings.TrimSpace(content.Body)
			content.Body = unwrapNestedPRBody(content.Body)
			content.Body = stripGeneratedSections(content.Body)
			content.Body = neutralizeAttestationMarkers(provider, content.Body)
			if (content.Title != "" || s.titleReplaced) && content.Body != "" {
				if !s.titleReplaced {
					originalTitle := content.Title
					content.Title, err = renderPRTitle(sctx, content.Title)
					if err != nil {
						return prContent{}, err
					}
					if content.Title != originalTitle {
						slog.Warn("normalized agent PR title", "from", originalTitle, "to", content.Title)
					}
				}
				if keepsPRUpdateText(sctx) {
					return s.publishKeptDraft(sctx, provider, content.Title, content.Body, bodyLimit)
				}
				content.Body = assembleDraftPRBody(sctx, content.Body, riskLine, testingMD, pipelineMD, evidenceMD, bodyLimit, provider)
				return content, nil
			}
		}
	}

	if needsPRIntentBrief(sctx) && strings.TrimSpace(sctx.PublicIntentBrief) == "" {
		return prContent{}, fmt.Errorf("agent returned no valid configured public Intent brief")
	}
	return s.fallbackPRContent(sctx, finalDiff, riskLine, testingMD, pipelineMD, evidenceMD, bodyLimit, provider)
}

func (s *PRStep) draftConfiguredPRTitle(sctx *pipeline.StepContext, branch, baseBranch, baseSHA string) (string, error) {
	paths, err := git.Run(sctx.Ctx, sctx.WorkDir, "diff", "--name-status", baseSHA+".."+sctx.Run.HeadSHA)
	if err != nil {
		return "", fmt.Errorf("read final branch diff for PR title: %w", err)
	}
	inventory := prPromptInventory(sctx, paths, baseSHA)
	// A run that supplied only the description drafts its title here even
	// without pr.title_format, under the ordinary conventional-title rules.
	titleRules := "- Do not include a branch identifier or any repository formatter prefix or suffix; those are applied deterministically after drafting."
	if sctx.Config == nil || sctx.Config.PR.TitleFormat == "" {
		titleRules = prTitlePromptRules(sctx) + "\n" + prTitleScopeRules(sctx)
	}
	prompt := fmt.Sprintf(`Draft only the bare concise pull request title text for the full final branch delta.

Context:
- branch: %s
- base commit: %s
- target commit: %s
- PR base branch: %s

Rules:
- Return only the title component in the structured title field.
%s
- Derive the title from the final diff and inspect it directly when the paths below do not provide enough detail.
- Do not invent behavior.

Final diff paths and statuses:
%s%s%s`, branch, baseSHA, sctx.Run.HeadSHA, baseBranch, titleRules, inventory, prDraftIntentPromptSection(sctx), executionContextPromptSection(sctx.WorkDir))
	prompt += prIntentBriefPromptSection(sctx)
	prompt += agent.MemoryFilesRule
	schema := prTitleSchema
	if needsPRIntentBrief(sctx) {
		schema = prTitleBriefSchema
	}
	result, err := sctx.RunAgentContext(sctx.Ctx, agent.RunOpts{
		Purpose:    "pr-draft",
		Prompt:     prompt,
		CWD:        sctx.WorkDir,
		JSONSchema: schema,
		OnChunk:    sctx.LogChunk,
	})
	if err != nil {
		return "", fmt.Errorf("draft configured PR title: %w", err)
	}
	var content prContent
	if result == nil || json.Unmarshal(result.Output, &content) != nil || strings.TrimSpace(content.Title) == "" {
		return "", fmt.Errorf("agent returned no valid configured PR title")
	}
	if err := acceptPRIntentBrief(sctx, content.IntentBrief); err != nil {
		return "", err
	}
	title, err := renderPRTitle(sctx, strings.TrimSpace(content.Title))
	if err != nil {
		return "", err
	}
	return title, nil
}

const maxPRPromptInventoryBytes = 8 * 1024

func prPromptInventory(sctx *pipeline.StepContext, raw, baseSHA string) string {
	if len(raw) <= maxPRPromptInventoryBytes {
		return raw
	}
	type inventoryLine struct {
		text   string
		anchor bool
	}
	type inventoryGroup struct {
		name        string
		lines       []inventoryLine
		directories map[string]bool
		shown       int
		listed      bool
		anchor      bool
	}
	var groups []*inventoryGroup
	byName := map[string]*inventoryGroup{}
	statuses := map[string]int{}
	lines := strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
	for _, line := range lines {
		fields := strings.Split(line, "\t")
		entry := inventoryLine{text: line, anchor: true}
		name := ""
		if len(fields) >= 2 && fields[0] != "" {
			name = fields[len(fields)-1]
			if unquoted, err := strconv.Unquote(name); err == nil {
				name = unquoted
			}
			entry.anchor = fields[0] != "A" || len(fields) > 2
			statuses[fields[0][:1]]++
		}
		directory := path.Dir(name)
		root := strings.Split(directory, "/")[0]
		group := byName[root]
		if group == nil {
			group = &inventoryGroup{name: root, directories: map[string]bool{}}
			byName[root] = group
			groups = append(groups, group)
		}
		group.anchor = group.anchor || entry.anchor
		group.directories[directory] = true
		group.lines = append(group.lines, entry)
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].anchor != groups[j].anchor {
			return groups[i].anchor
		}
		return groups[i].name < groups[j].name
	})
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	const headerFormat = "%d inventory lines: %d shown, %d omitted for length. Directory counts (top-level groups): %d total, %d listed, %d omitted.\n"
	const groupFormat = "- %q: %d changed, %d shown, %d omitted across %d directories\n"
	metadataBytes, rowBytes, listed, omittedEntries, omittedDirectories := 0, 0, 0, 0, 0
	for _, group := range groups {
		maxRowBytes := len(fmt.Sprintf(groupFormat, group.name, len(group.lines), len(group.lines), len(group.lines), len(group.directories)))
		if metadataBytes+maxRowBytes <= 2048 {
			group.listed = true
			metadataBytes += maxRowBytes
			rowBytes += len(fmt.Sprintf(groupFormat, group.name, len(group.lines), 0, len(group.lines), len(group.directories)))
			listed++
		} else {
			omittedEntries += len(group.lines)
			omittedDirectories += len(group.directories)
		}
	}
	metadata := fmt.Sprintf("Unlisted groups contain %d changed entries across %d directories. Recover their full names and statuses with the commands below.\n", omittedEntries, omittedDirectories)
	metadata += fmt.Sprintf("Change totals: A=%d M=%d D=%d R=%d C=%d T=%d U=%d\n", statuses["A"], statuses["M"], statuses["D"], statuses["R"], statuses["C"], statuses["T"], statuses["U"])
	metadata += "This summary omits entries only for length and does not classify them as generated. Inspect the complete delta before drafting when the summary is insufficient.\nStatus/rename, modified-file and sparse-group anchors, then bounded samples:\n"
	dir, delta := quote(sctx.WorkDir), quote(baseSHA+".."+sctx.Run.HeadSHA)
	recovery := fmt.Sprintf("\n\nRecover the complete inventory and full diff in a POSIX shell:\ngit -C %s diff --name-status %s --\ngit -C %s diff %s --", dir, delta, dir, delta)
	inventoryBytes := len(fmt.Sprintf(headerFormat, len(lines), 0, len(lines), len(groups), listed, len(groups)-listed)) + rowBytes + len(metadata) + len(recovery)
	// Only these decimal counts and the sample grow during selection. Account
	// for digit boundaries exactly, without rendering the whole inventory.
	countBytes := func(shown, total int) int {
		return len(strconv.Itoa(shown)) + len(strconv.Itoa(total-shown))
	}
	var sample []string
	for _, anchors := range []bool{true, false} {
		samples := 0
		for _, group := range groups {
			groupSamples := 0
			for _, entry := range group.lines {
				if (entry.anchor || len(group.lines) <= 2) != anchors {
					continue
				}
				if !anchors && (samples >= 40 || groupSamples >= 2) {
					continue
				}
				addedBytes := len(entry.text) + countBytes(len(sample)+1, len(lines)) - countBytes(len(sample), len(lines))
				if len(sample) > 0 {
					addedBytes++ // separator between sample lines
				}
				if group.listed {
					addedBytes += countBytes(group.shown+1, len(group.lines)) - countBytes(group.shown, len(group.lines))
				}
				if inventoryBytes+addedBytes > maxPRPromptInventoryBytes {
					continue
				}
				sample = append(sample, entry.text)
				group.shown++
				inventoryBytes += addedBytes
				samples++
				groupSamples++
			}
		}
	}
	var b strings.Builder
	b.Grow(inventoryBytes)
	fmt.Fprintf(&b, headerFormat, len(lines), len(sample), len(lines)-len(sample), len(groups), listed, len(groups)-listed)
	for _, group := range groups {
		if group.listed {
			fmt.Fprintf(&b, groupFormat, group.name, len(group.lines), group.shown, len(group.lines)-group.shown, len(group.directories))
		}
	}
	b.WriteString(metadata)
	b.WriteString(strings.Join(sample, "\n"))
	b.WriteString(recovery)
	return b.String()
}

func prTitlePromptRules(sctx *pipeline.StepContext) string {
	if sctx != nil && sctx.Config != nil && sctx.Config.PR.TitleFormat != "" {
		return "- Title must be only the bare concise title text used by the repository's configured title formatter. Do not include a branch identifier or any formatter prefix or suffix; those are applied deterministically after drafting."
	}
	return "- Title must use conventional commit format: \"type(scope): description\" or \"type: description\". Valid types: feat, fix, docs, style, refactor, perf, test, build, ci, chore, revert. Scope is optional. Do not capitalize the type. Do not use the raw branch name.\n" + conventional.ReleaseTypeRule
}

func prTitleScopeRules(sctx *pipeline.StepContext) string {
	if sctx != nil && sctx.Config != nil && sctx.Config.PR.TitleFormat != "" {
		return ""
	}
	return "- When including a scope, it MUST be a real package/module name that exists in the codebase (for example, a directory under internal/, cmd/, or the equivalent top-level grouping for this project), identified by inspecting the changed paths. Pick the primary module affected by the change, not a secondary or incidental one.\n- Keep the scope at a coarse level, not too granular: a codebase typically has fewer than 10 distinct scopes in use across its history. Prefer a broad module name (e.g. \"daemon\", \"pipeline\", \"cli\") over a narrow file or sub-feature name. If you cannot confidently identify a real primary module, omit the scope and use \"type: description\"."
}

func renderPRTitle(sctx *pipeline.StepContext, title string) (string, error) {
	if sctx == nil || sctx.Config == nil || sctx.Config.PR.TitleFormat == "" {
		return conventional.TightenTitle(title), nil
	}
	branch := strings.TrimSpace(strings.TrimPrefix(sctx.Run.Branch, "refs/heads/"))
	if sctx.Config.PR.RequiresBranch() {
		var err error
		branch, err = sctx.Config.Commit.BranchValue(sctx.Run.Branch)
		if err != nil {
			return "", fmt.Errorf("resolve branch identifier for PR title: %w", err)
		}
	}
	return sctx.Config.PR.RenderTitle(branch, title)
}

// buildPipelineSection queries step results and rounds from the DB and
// produces the deterministic pipeline, risk, and testing sections. These are
// scoped to this run's own steps and rounds, so they already describe only
// the final terminal state each step reached in this run.
func (s *PRStep) buildPipelineSection(sctx *pipeline.StepContext, provider scm.Provider) (pipelineMD, riskLine, testingMD, evidenceMD string) {
	return s.buildPipelineSectionFor(sctx, provider, false)
}

func (s *PRStep) buildPipelineSectionFor(sctx *pipeline.StepContext, provider scm.Provider, owned bool) (pipelineMD, riskLine, testingMD, evidenceMD string) {
	steps, err := sctx.DB.GetStepsByRun(sctx.Run.ID)
	if err != nil {
		slog.Warn("failed to query step results for pipeline summary", "error", err)
		return "", "", "", ""
	}

	rounds := make(map[string][]*db.StepRound, len(steps))
	for _, sr := range steps {
		r, err := sctx.DB.GetRoundsByStep(sr.RoundsStepID())
		if err != nil {
			slog.Warn("failed to query rounds for step", "step", sr.StepName, "error", err)
			continue
		}
		rounds[sr.ID] = r
	}

	policy := pipelineAttestationPolicy{}
	if sctx.Config != nil {
		policy.AllowTestCommandOverride = strings.TrimSpace(sctx.Config.Test.AllowApproveOverFailure)
	}
	pipelineMD, riskLine = buildPipelineSummaryFor(steps, rounds, sctx.Run.HeadSHA, provider, policy)
	if s.headProofUnavailable != "" {
		intro := noMistakesPRSignature + " " + s.headProofUnavailable
		if pipelineMD == "" {
			pipelineMD = "## Pipeline\n\n" + intro + "\n\n"
		} else {
			pipelineMD = strings.Replace(pipelineMD, noMistakesPRSignature, intro, 1)
		}
	}
	// The review conversation rides inside the Pipeline section as an ordinary
	// `### ` group, so the existing body-budget logic can drop it whole rather
	// than competing with the attestation it must never displace.
	if conversationMD := buildReviewConversationSection(sctx); conversationMD != "" && pipelineMD != "" {
		pipelineMD += "\n\n" + conversationMD
	}
	// Ordinary Bitbucket descriptions keep their existing Markdown-only skin.
	// Owned templates additionally carry the exact existing declaration as
	// visible text; the raw consumer/restamper uses the same marker and schema.
	if owned && provider == scm.ProviderBitbucket && pipelineMD != "" {
		pipelineMD += "\n\n```text\n" + buildPipelineAttestationWithPolicy(steps, rounds, sctx.Run.HeadSHA, policy) + "\n```"
	}
	compact := true
	if sctx.Config != nil {
		compact = sctx.Config.Test.Evidence.Compact
	}
	testingMD = buildPRTestingSummary(steps, rounds, sctx.Repo.UpstreamURL, sctx.Run.HeadSHA, sctx.WorkDir, testEvidenceDir(sctx), publishRunEvidence(sctx), provider, s.attachRunEvidenceMedia(sctx, provider, steps, rounds), compact, evidenceLinkBase(sctx.Config))
	evidenceMD = s.gitlabEvidenceSection(sctx, provider)
	return pipelineMD, riskLine, testingMD, evidenceMD
}

// unwrapNestedPRBody detects when the agent returned the body as a
// serialized prContent JSON string and extracts the real markdown body.
func unwrapNestedPRBody(body string) string {
	if len(body) == 0 || body[0] != '{' {
		return body
	}
	var nested prContent
	if err := json.Unmarshal([]byte(body), &nested); err != nil {
		return body
	}
	if strings.TrimSpace(nested.Body) != "" {
		slog.Warn("agent returned nested JSON in PR body, unwrapping")
		return strings.TrimSpace(nested.Body)
	}
	return body
}

// appendGeneratedSections appends deterministic sections after the agent's body
// and applies the PR body length guard.
// prBodyBudgetPromptSection tells the drafting agent about a host's PR-body
// character cap so it keeps its "## What Changed" section short. The Intent,
// Risk, Testing, and Pipeline sections are appended deterministically, so the
// agent only controls a slice of the budget; this nudge keeps that slice small.
// Returns "" when the provider has no practical limit (bodyLimit <= 0).
func prBodyBudgetPromptSection(bodyLimit int) string {
	if bodyLimit <= 0 {
		return ""
	}
	return fmt.Sprintf("\n\n- This repository's host caps the entire PR description at %d characters. The Intent, Risk Assessment, and Pipeline sections are appended automatically; a Testing section is included when budget allows. Keep the \"## What Changed\" section to a few short bullet points.", bodyLimit)
}

// assemblePRBody composes the final PR body from its sections and keeps it
// within bodyLimit (0 = unlimited). When the full body overruns the cap it
// first drops the Testing section - the only one that embeds artifact and log
// file contents and is therefore effectively unbounded - so the body sheds
// log dumps while keeping its Intent, What Changed, Risk, and Pipeline
// narrative intact. prependIntentSectionWithinLimit is the final backstop
// when even that core overruns.
func assemblePRBodyFull(sctx *pipeline.StepContext, whatChanged, riskLine, testingMD, pipelineMD string, bodyLimit int, provider scm.Provider) string {
	sections := appendGeneratedSections(whatChanged, riskLine, testingMD, pipelineMD, provider)
	full := prependIntentSection(sections, sctx)
	if bodyLimit <= 0 || scm.PRBodyLen(full) <= bodyLimit {
		return full
	}
	if testingMD != "" {
		sections = appendGeneratedSections(whatChanged, riskLine, "", pipelineMD, provider)
		core := prependIntentSection(sections, sctx)
		if scm.PRBodyLen(core) <= bodyLimit {
			return core
		}
	}
	return assemblePRBodyCoreWithinLimit(sctx, whatChanged, riskLine, pipelineMD, bodyLimit, provider)
}

func assemblePRBodyCoreWithinLimit(sctx *pipeline.StepContext, whatChanged, riskLine, pipelineMD string, bodyLimit int, provider scm.Provider) string {
	prefix := prependIntentSection(appendGeneratedSections(whatChanged, riskLine, "", "", provider), sctx)
	if pipelineMD == "" {
		return scm.ClampPRBody(prefix, bodyLimit)
	}

	header, _ := splitPipelineSectionHeader(pipelineMD)
	headerLen := scm.PRBodyLen(header)
	if header == "" || headerLen > bodyLimit {
		return scm.ClampPRBody(prefix+"\n\n"+pipelineMD, bodyLimit)
	}

	separator := "\n\n"
	prefixBudget := bodyLimit - headerLen - scm.PRBodyLen(separator)
	if prefixBudget <= 0 {
		return header
	}
	prefix = scm.ClampPRBody(prefix, prefixBudget)
	if scm.PRBodyLen(prefix) > prefixBudget {
		prefix = ""
		separator = ""
	}
	pipelineBudget := bodyLimit - scm.PRBodyLen(prefix) - scm.PRBodyLen(separator)
	pipeline := clampPipelineSectionWithinLimit(pipelineMD, pipelineBudget)
	return prefix + separator + pipeline
}

func clampPipelineSectionWithinLimit(pipelineMD string, bodyLimit int) string {
	if scm.PRBodyLen(pipelineMD) <= bodyLimit {
		return pipelineMD
	}
	header, updates := splitPipelineSectionHeader(pipelineMD)
	if header == "" || scm.PRBodyLen(header) > bodyLimit {
		return scm.ClampPRBody(pipelineMD, bodyLimit)
	}
	updateBudget := bodyLimit - scm.PRBodyLen(header)
	if updateBudget <= 0 {
		return header
	}
	updates = scm.ClampPRBody(updates, updateBudget)
	if scm.PRBodyLen(updates) > updateBudget {
		return header
	}
	return header + updates
}

func appendGeneratedSections(body, riskLine, testingMD, pipelineMD string, provider scm.Provider) string {
	body = stripGeneratedSections(body)
	return appendGeneratedSectionsToCleanBody(body, riskLine, testingMD, pipelineMD, provider)
}

func buildPRBodyFull(body, riskLine, testingMD, pipelineMD string, sctx *pipeline.StepContext, maxBytes int, provider scm.Provider) string {
	body = stripGeneratedSections(body)
	sections := appendGeneratedSectionsToCleanBodyWithinLimit(body, riskLine, testingMD, pipelineMD, maxBytes, provider)
	// Neutralized for the same reason as in prependIntentSection: intent is
	// agent-extracted text placed ahead of the pipeline section.
	cleaned := neutralizeAttestationMarkers(provider, publicPRIntent(sctx))
	if cleaned == "" {
		return sections
	}

	intent := "## Intent\n\n" + cleaned
	separator := "\n\n"
	if len(intent)+len(separator)+len(sections) <= maxBytes {
		return intent + separator + sections
	}
	sectionsBudget := maxBytes - len(separator) - len(intent)
	minimumSectionsBytes := len(pipelineSectionHeader(pipelineMD))
	if sectionsBudget > 0 && (minimumSectionsBytes == 0 || sectionsBudget >= minimumSectionsBytes) {
		sections = appendGeneratedSectionsToCleanBodyWithinLimit(body, riskLine, testingMD, pipelineMD, sectionsBudget, provider)
		return intent + separator + sections
	}

	intentBudget := maxBytes - len(separator) - len(sections)
	if intentBudget <= 0 {
		return sections
	}
	return truncateTextAtLineBoundary(intent, intentBudget, essentialPRBodyTruncationMarker()) + separator + sections
}

func appendGeneratedSectionsToCleanBody(body, riskLine, testingMD, pipelineMD string, provider scm.Provider) string {
	return appendGeneratedSectionsToCleanBodyWithinLimit(body, riskLine, testingMD, pipelineMD, maxPullRequestBodyBytes, provider)
}

// appendGeneratedSectionsToCleanBodyWithinLimit is the single choke point that
// decides which attestation comment a body consumer sees.
//
// pipelineMD carries the run's real attestation. Every other component -
// what-changed, intent, risk, and above all the Testing section, which embeds
// artifact captions, captured output, and whole files read from the evidence
// directory - is agent-derived and can carry a foreign attestation comment. The
// compliance check (.github/actions/require-no-mistakes/verify.py) scans the raw
// body and binds the FIRST marker it finds to the PR head, so a foreign copy
// placed before pipelineMD fails a PR the pipeline did produce.
//
// The neutralization is applied HERE rather than at each render path on
// purpose. The first attempt at this fix escaped the marker inside
// escapePipelineFoldMarkers, which is per-render-path; it neutralized the
// artifact-fence and tested-detail copies and missed another path, and PR #831
// still shipped three live foreign markers ahead of the real one. Fencing is no
// defense either - verify.py reads raw text, so a marker inside a ```text block
// counts exactly the same.
func appendGeneratedSectionsToCleanBodyWithinLimit(body, riskLine, testingMD, pipelineMD string, maxBytes int, provider scm.Provider) string {
	body = neutralizeAttestationMarkers(provider, body)
	riskLine = neutralizeAttestationMarkers(provider, riskLine)
	testingMD = neutralizeAttestationMarkers(provider, testingMD)
	generatedSections := generatedEssentialSections(riskLine, testingMD)
	prefix := body + generatedSections
	if pipelineMD == "" {
		return essentialPRBodyWithinBudget(body, generatedSections, maxBytes)
	}

	separator := ""
	if prefix != "" {
		separator = "\n\n"
	}
	if len(prefix+separator+pipelineMD) <= maxBytes {
		return prefix + separator + pipelineMD
	}

	prefix = essentialPRBodyWithinPipelineBudget(body, generatedSections, pipelineMD, maxBytes)
	return appendPipelineSectionWithinLimit(prefix, pipelineMD, maxBytes)
}

func generatedEssentialSections(riskLine, testingMD string) string {
	var b strings.Builder
	if riskLine != "" {
		b.WriteString("\n\n## Risk Assessment\n\n")
		b.WriteString(riskLine)
	}
	if testingMD != "" {
		b.WriteString("\n\n")
		b.WriteString(testingMD)
	}
	return b.String()
}

func essentialPRBodyWithinLimit(body, generatedSections string) string {
	return essentialPRBodyWithinBudget(body, generatedSections, maxPullRequestBodyBytes)
}

func essentialPRBodyWithinPipelineBudget(body, generatedSections, pipelineMD string, maxBytes int) string {
	minPipeline := minimumPipelineRetainingLatestUpdate(pipelineMD)
	if minPipeline == "" || len(minPipeline) > maxBytes {
		minPipeline = minimumPipelineOmissionSection(pipelineMD)
	}
	if minPipeline == "" || len(minPipeline) > maxBytes {
		minPipeline = pipelineSectionHeader(pipelineMD)
	}
	if minPipeline == "" || len(minPipeline) > maxBytes {
		return essentialPRBodyWithinBudget(body, generatedSections, maxBytes)
	}

	prefixBudget := maxBytes - len(minPipeline)
	if body != "" || generatedSections != "" {
		prefixBudget -= len("\n\n")
	}
	if prefixBudget <= 0 {
		return ""
	}
	return essentialPRBodyWithinBudget(body, generatedSections, prefixBudget)
}

func essentialPRBodyWithinBudget(body, generatedSections string, maxBytes int) string {
	full := body + generatedSections
	if len(full) <= maxBytes {
		return full
	}
	if generatedSections == "" {
		return truncateTextAtLineBoundary(body, maxBytes, essentialPRBodyTruncationMarker())
	}

	bodyBudget := maxBytes - len(generatedSections)
	if bodyBudget <= 0 {
		return truncateTextAtLineBoundary(generatedSections, maxBytes, essentialPRBodyTruncationMarker())
	}
	return truncatePRBodySections(body, bodyBudget, essentialPRBodyTruncationMarker()) + generatedSections
}

func appendPipelineSectionWithinLimit(prefix, pipelineMD string, maxBytes int) string {
	separator := ""
	if prefix != "" {
		separator = "\n\n"
	}
	full := prefix + separator + pipelineMD
	if len(full) <= maxBytes {
		return full
	}

	pipelineBudget := maxBytes - len(prefix) - len(separator)
	if pipelineBudget <= 0 {
		return truncateTextAtLineBoundary(prefix, maxBytes, essentialPRBodyTruncationMarker())
	}

	truncatedPipeline := truncatePipelineSection(pipelineMD, pipelineBudget)
	if truncatedPipeline == "" {
		return prefix
	}
	candidate := prefix + separator + truncatedPipeline
	if len(candidate) <= maxBytes {
		return candidate
	}
	if len(prefix) <= maxBytes {
		return prefix
	}
	return truncateTextAtLineBoundary(prefix, maxBytes, essentialPRBodyTruncationMarker())
}

func truncatePipelineSection(pipelineMD string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(pipelineMD) <= maxBytes {
		return pipelineMD
	}

	header, updates := splitPipelineSectionHeader(pipelineMD)
	groups := parsePipelineUpdateGroups(updates)
	totalUnits := countPipelineUpdateUnits(groups)
	if totalUnits == 0 {
		return pipelineOmissionSectionWithinLimit(header, 0, maxBytes)
	}

	for omitted := 1; omitted < totalUnits; omitted++ {
		candidate := renderPipelineWithOmittedUpdates(header, groups, omitted)
		if len(candidate) <= maxBytes {
			return candidate
		}
	}

	if candidate := renderPipelineWithTruncatedLatestUpdate(header, groups, maxBytes); candidate != "" {
		return candidate
	}

	return pipelineOmissionSectionWithinLimit(header, totalUnits, maxBytes)
}

func minimumPipelineOmissionSection(pipelineMD string) string {
	header, updates := splitPipelineSectionHeader(pipelineMD)
	totalUnits := countPipelineUpdateUnits(parsePipelineUpdateGroups(updates))
	return header + pipelineUpdatesOmissionMarker(totalUnits) + "\n"
}

func minimumPipelineRetainingLatestUpdate(pipelineMD string) string {
	header, updates := splitPipelineSectionHeader(pipelineMD)
	groups := parsePipelineUpdateGroups(updates)
	totalUnits := countPipelineUpdateUnits(groups)
	if totalUnits == 0 {
		return ""
	}

	group, unit, ok := latestPipelineUpdateUnit(groups)
	if !ok {
		return ""
	}

	omitted := totalUnits - 1
	var b strings.Builder
	b.WriteString(header)
	if omitted > 0 {
		b.WriteString(pipelineUpdatesOmissionMarker(omitted))
		b.WriteString("\n\n")
	}
	b.WriteString(group.header)

	unitBudget := len(unit)
	if unitBudget > minLatestPipelineUpdateBytes {
		unitBudget = minLatestPipelineUpdateBytes + len("\n\n") + len(pipelineLatestUpdateTruncationMarker())
	}
	if group.footer != "" {
		unitBudget += len("\n\n") + len(group.footer)
	}

	return renderPipelineWithTruncatedLatestUpdate(header, groups, b.Len()+unitBudget)
}

func pipelineOmissionSectionWithinLimit(header string, omitted, maxBytes int) string {
	markerOnly := header + pipelineUpdatesOmissionMarker(omitted) + "\n"
	if len(markerOnly) <= maxBytes {
		return markerOnly
	}
	if len(header) <= maxBytes {
		return header
	}
	return ""
}

func pipelineSectionHeader(pipelineMD string) string {
	header, _ := splitPipelineSectionHeader(pipelineMD)
	return header
}

func splitPipelineSectionHeader(pipelineMD string) (string, string) {
	const heading = "## Pipeline\n\n"
	if !strings.HasPrefix(pipelineMD, heading) {
		return "", pipelineMD
	}

	rest := pipelineMD[len(heading):]
	introEnd := strings.Index(rest, "\n\n")
	if introEnd < 0 {
		return heading, rest
	}

	headerEnd := len(heading) + introEnd + len("\n\n")
	// The generated attestation is data, not an update detail. Keep it in the
	// fixed header so PR-body truncation never drops the machine-readable
	// snapshot while omitting older human-readable update rounds.
	rest = pipelineMD[headerEnd:]
	if strings.HasPrefix(rest, pipelineAttestationCommentPrefix) {
		if end := strings.Index(rest, pipelineAttestationCommentClosingToken); end >= 0 {
			headerEnd += end + len(pipelineAttestationCommentClosingToken)
			if strings.HasPrefix(pipelineMD[headerEnd:], "\n\n") {
				headerEnd += len("\n\n")
			}
		}
	}
	return pipelineMD[:headerEnd], pipelineMD[headerEnd:]
}

func parsePipelineUpdateGroups(updates string) []pipelineUpdateGroup {
	var groups []pipelineUpdateGroup
	rest := updates
	for strings.TrimSpace(rest) != "" {
		rest = strings.TrimLeft(rest, "\n")
		if strings.HasPrefix(rest, "<details>") {
			end := strings.Index(rest, "</details>")
			if end >= 0 {
				end += len("</details>")
				if end < len(rest) && rest[end] == '\n' {
					end++
				}
				groups = append(groups, parsePipelineDetailsGroup(rest[:end]))
				rest = rest[end:]
				continue
			}
		}
		if strings.HasPrefix(rest, "### ") {
			end := nextPipelineFoldStart(rest[4:])
			if end >= 0 {
				end += 4
			} else {
				end = len(rest)
			}
			groups = append(groups, parsePipelineHeadingGroup(rest[:end]))
			rest = rest[end:]
			continue
		}

		nextFold := nextPipelineFoldStart(rest)
		raw := rest
		if nextFold >= 0 {
			raw = rest[:nextFold]
			rest = rest[nextFold:]
		} else {
			rest = ""
		}
		units := splitPipelineUpdateUnits(raw)
		if len(units) > 0 {
			groups = append(groups, pipelineUpdateGroup{units: units})
		}
	}
	return groups
}

func nextPipelineFoldStart(rest string) int {
	detailsAt := strings.Index(rest, "\n<details>")
	headingAt := strings.Index(rest, "\n### ")
	switch {
	case detailsAt < 0:
		return headingAt
	case headingAt < 0:
		return detailsAt
	case detailsAt < headingAt:
		return detailsAt
	default:
		return headingAt
	}
}

func parsePipelineHeadingGroup(raw string) pipelineUpdateGroup {
	lineEnd := strings.Index(raw, "\n")
	if lineEnd < 0 {
		return pipelineUpdateGroup{header: raw}
	}
	contentStart := lineEnd + 1
	if strings.HasPrefix(raw[contentStart:], "\n") {
		contentStart++
	}
	return pipelineUpdateGroup{
		header: raw[:contentStart],
		units:  splitPipelineUpdateUnits(raw[contentStart:]),
	}
}

func parsePipelineDetailsGroup(raw string) pipelineUpdateGroup {
	footerStart := strings.LastIndex(raw, "</details>")
	summaryEnd := strings.Index(raw, "</summary>")
	if footerStart < 0 || summaryEnd < 0 || summaryEnd > footerStart {
		return pipelineUpdateGroup{units: splitPipelineUpdateUnits(raw)}
	}

	contentStart := summaryEnd + len("</summary>")
	if strings.HasPrefix(raw[contentStart:], "\n\n") {
		contentStart += len("\n\n")
	} else if strings.HasPrefix(raw[contentStart:], "\n") {
		contentStart++
	}

	footerEnd := footerStart + len("</details>")
	if footerEnd < len(raw) && raw[footerEnd] == '\n' {
		footerEnd++
	}

	return pipelineUpdateGroup{
		header: raw[:contentStart],
		units:  splitPipelineUpdateUnits(raw[contentStart:footerStart]),
		footer: raw[footerStart:footerEnd],
	}
}

func splitPipelineUpdateUnits(content string) []string {
	var units []string
	var b strings.Builder
	for _, line := range strings.SplitAfter(content, "\n") {
		b.WriteString(line)
		if strings.TrimSpace(line) != "" {
			continue
		}
		if strings.TrimSpace(b.String()) == "" {
			b.Reset()
			continue
		}
		units = append(units, b.String())
		b.Reset()
	}
	if strings.TrimSpace(b.String()) != "" {
		units = append(units, b.String())
	}
	return units
}

func countPipelineUpdateUnits(groups []pipelineUpdateGroup) int {
	total := 0
	for _, group := range groups {
		total += len(group.units)
	}
	return total
}

func renderPipelineWithOmittedUpdates(header string, groups []pipelineUpdateGroup, omitted int) string {
	var b strings.Builder
	b.WriteString(header)
	if omitted > 0 {
		b.WriteString(pipelineUpdatesOmissionMarker(omitted))
		b.WriteString("\n\n")
	}

	remainingOmitted := omitted
	wroteGroup := false
	for _, group := range groups {
		if remainingOmitted >= len(group.units) {
			remainingOmitted -= len(group.units)
			continue
		}

		start := remainingOmitted
		remainingOmitted = 0
		units := group.units[start:]
		if len(units) == 0 {
			continue
		}
		if wroteGroup {
			b.WriteString("\n")
		}
		b.WriteString(group.header)
		for _, unit := range units {
			b.WriteString(unit)
		}
		if group.footer != "" {
			last := units[len(units)-1]
			if !strings.HasSuffix(last, "\n\n") {
				if !strings.HasSuffix(last, "\n") {
					b.WriteString("\n")
				}
				b.WriteString("\n")
			}
		}
		b.WriteString(group.footer)
		wroteGroup = true
	}

	return b.String()
}

func renderPipelineWithTruncatedLatestUpdate(header string, groups []pipelineUpdateGroup, maxBytes int) string {
	group, unit, ok := latestPipelineUpdateUnit(groups)
	if !ok {
		return ""
	}

	totalUnits := countPipelineUpdateUnits(groups)
	omitted := totalUnits - 1
	var b strings.Builder
	b.WriteString(header)
	if omitted > 0 {
		b.WriteString(pipelineUpdatesOmissionMarker(omitted))
		b.WriteString("\n\n")
	}
	b.WriteString(group.header)
	prefix := b.String()

	footerSeparatorBytes := 0
	if group.footer != "" {
		footerSeparatorBytes = len("\n\n")
	}
	unitBudget := maxBytes - len(prefix) - len(group.footer) - footerSeparatorBytes
	if unitBudget <= 0 {
		return ""
	}

	marker := pipelineLatestUpdateTruncationMarker()
	truncatedUnit := truncatePipelineUpdateAtLineBoundary(unit, unitBudget, marker)
	if truncatedUnit == "" {
		return ""
	}

	candidate := prefix + truncatedUnit
	if group.footer != "" {
		if !strings.HasSuffix(truncatedUnit, "\n\n") {
			if !strings.HasSuffix(truncatedUnit, "\n") {
				candidate += "\n"
			}
			candidate += "\n"
		}
		candidate += group.footer
	}
	if len(candidate) <= maxBytes {
		return candidate
	}
	return ""
}

func latestPipelineUpdateUnit(groups []pipelineUpdateGroup) (pipelineUpdateGroup, string, bool) {
	for i := len(groups) - 1; i >= 0; i-- {
		group := groups[i]
		for j := len(group.units) - 1; j >= 0; j-- {
			if strings.TrimSpace(group.units[j]) == "" {
				continue
			}
			return group, group.units[j], true
		}
	}
	return pipelineUpdateGroup{}, "", false
}

func pipelineUpdatesOmissionMarker(omitted int) string {
	rounds := "rounds"
	if omitted == 1 {
		rounds = "round"
	}
	return fmt.Sprintf("_... (%d earlier update %s omitted to keep the PR body within GitHub's %d-char limit; full history is in the run log.)_", omitted, rounds, githubPullRequestBodyHardLimitChars)
}

func pipelineLatestUpdateTruncationMarker() string {
	return fmt.Sprintf("_... (latest pipeline update truncated to keep the PR body within GitHub's %d-char limit; full history is in the run log.)_", githubPullRequestBodyHardLimitChars)
}

func truncateEssentialPRBodyIfNeeded(body string) string {
	if len(body) <= maxPullRequestBodyBytes {
		return body
	}
	return truncateTextAtLineBoundary(body, maxPullRequestBodyBytes, essentialPRBodyTruncationMarker())
}

func essentialPRBodyTruncationMarker() string {
	return fmt.Sprintf("_... (body truncated to keep the PR body within GitHub's %d-char limit.)_", githubPullRequestBodyHardLimitChars)
}

func truncatePRBodySections(body string, maxBytes int, marker string) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(body) <= maxBytes {
		return body
	}

	sections := splitPRBodySections(body)
	if len(sections) <= 1 {
		return truncateTextAtLineBoundary(body, maxBytes, marker)
	}

	for {
		joined := joinPRBodySections(sections)
		if len(joined) <= maxBytes {
			return joined
		}

		i := largestPRBodySectionIndex(sections)
		if i < 0 {
			return truncateTextAtLineBoundary(joined, maxBytes, marker)
		}
		sectionBudget := len(sections[i]) - (len(joined) - maxBytes)
		truncated := truncateTextAtLineBoundary(sections[i], sectionBudget, marker)
		if len(truncated) >= len(sections[i]) {
			return truncateTextAtLineBoundary(joined, maxBytes, marker)
		}
		sections[i] = truncated
	}
}

func largestPRBodySectionIndex(sections []string) int {
	index := -1
	length := 0
	for i, section := range sections {
		if len(section) <= length {
			continue
		}
		index = i
		length = len(section)
	}
	return index
}

func splitPRBodySections(body string) []string {
	if body == "" {
		return nil
	}

	var starts []int
	for start := 0; start < len(body); {
		end := strings.IndexByte(body[start:], '\n')
		lineEnd := len(body)
		next := len(body)
		if end >= 0 {
			lineEnd = start + end
			next = lineEnd + 1
		}
		if isPRBodySectionHeading(body[start:lineEnd]) {
			starts = append(starts, start)
		}
		start = next
	}
	if len(starts) == 0 || starts[0] != 0 {
		starts = append([]int{0}, starts...)
	}

	sections := make([]string, 0, len(starts))
	for i, start := range starts {
		end := len(body)
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		sections = append(sections, body[start:end])
	}
	return sections
}

func isPRBodySectionHeading(line string) bool {
	line = strings.TrimSpace(line)
	return strings.HasPrefix(line, "## ") && !strings.HasPrefix(line, "### ")
}

func joinPRBodySections(sections []string) string {
	var b strings.Builder
	for _, section := range sections {
		if section == "" {
			continue
		}
		if b.Len() > 0 {
			current := b.String()
			if !strings.HasSuffix(current, "\n") {
				b.WriteString("\n")
			}
			current = b.String()
			if !strings.HasSuffix(current, "\n\n") {
				b.WriteString("\n")
			}
			section = strings.TrimLeft(section, "\n")
		}
		b.WriteString(section)
	}
	return b.String()
}

func truncateTextAtLineBoundary(text string, maxBytes int, marker string) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(text) <= maxBytes {
		return text
	}
	if marker != "" {
		marker = "\n\n" + marker
	}
	available := maxBytes - len(marker)
	if available <= 0 {
		if len(marker) <= maxBytes {
			return strings.TrimLeft(marker, "\n")
		}
		return ""
	}

	available = utf8BoundaryBefore(text, available)
	cut := strings.LastIndex(text[:available], "\n")
	if cut <= 0 {
		cut = available
	}
	return strings.TrimRight(text[:cut], "\n") + marker
}

func truncatePipelineUpdateAtLineBoundary(text string, maxBytes int, marker string) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(text) <= maxBytes {
		return text
	}
	if marker != "" {
		marker = "\n\n" + marker
	}
	available := maxBytes - len(marker)
	if available <= 0 {
		if len(marker) <= maxBytes {
			return strings.TrimLeft(marker, "\n")
		}
		return ""
	}

	available = utf8BoundaryBefore(text, available)
	searchEnd := available
	if searchEnd < len(text) && text[searchEnd] == '\n' {
		searchEnd++
	}
	cut := strings.LastIndex(text[:searchEnd], "\n")
	if cut <= 0 {
		return strings.TrimRight(text[:available], "\n") + marker
	}
	return strings.TrimRight(text[:cut], "\n") + marker
}

func utf8BoundaryBefore(text string, n int) int {
	if n >= len(text) {
		return len(text)
	}
	if n <= 0 {
		return 0
	}
	for n > 0 && !utf8.RuneStart(text[n]) {
		n--
	}
	return n
}

func stripGeneratedSections(body string) string {
	if body == "" {
		return ""
	}

	lines := strings.Split(body, "\n")
	out := make([]string, 0, len(lines))
	skipping := false

	for _, raw := range lines {
		line := strings.TrimSpace(raw)

		if skipping {
			if strings.HasPrefix(line, "## ") {
				if isGeneratedSectionHeading(line) {
					continue
				}
				skipping = false
			} else {
				continue
			}
		}

		if isGeneratedSectionHeading(line) {
			skipping = true
			continue
		}

		out = append(out, raw)
	}

	return strings.TrimSpace(strings.Join(out, "\n"))
}

func isGeneratedSectionHeading(line string) bool {
	if !strings.HasPrefix(strings.TrimSpace(line), "##") {
		return false
	}

	heading := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "##"))
	heading = strings.TrimRight(heading, ":.!? ")
	heading = strings.ToLower(heading)

	switch heading {
	case "intent", "risk assessment", "testing", "tests", "pipeline", "issues", "evidence":
		return true
	default:
		return false
	}
}

// prependIntentSection prepends a "## Intent" section sourced from the
// already-extracted user intent. The intent text is reused verbatim (after
// the same secret/adversarial scrubbing the agent prompt path applies)
// rather than being paraphrased by the agent. Returns body unchanged when
// no intent is available or publication is disabled.
func prependIntentSection(body string, sctx *pipeline.StepContext) string {
	// Intent is agent-extracted text that lands ahead of the pipeline section,
	// so it can shadow the real attestation the same way the Testing section
	// can. See appendGeneratedSectionsToCleanBodyWithinLimit.
	cleaned := neutralizeAttestationMarkers(resolvedProviderForBody(sctx), publicPRIntent(sctx))
	if cleaned == "" {
		return body
	}
	section := "## Intent\n\n" + cleaned
	if strings.TrimSpace(body) == "" {
		return section
	}
	return section + "\n\n" + body
}

func (s *PRStep) fallbackPRContent(sctx *pipeline.StepContext, finalDiff, riskLine, testingMD, pipelineMD, evidenceMD string, bodyLimit int, provider scm.Provider) (prContent, error) {
	if needsPRIntentBrief(sctx) && strings.TrimSpace(sctx.PublicIntentBrief) == "" {
		return prContent{}, fmt.Errorf("cannot publish configured public Intent brief without a valid draft")
	}
	title := "update pull request"
	if !s.titleReplaced {
		var err error
		if title, err = renderPRTitle(sctx, title); err != nil {
			return prContent{}, err
		}
	}
	diffSummary := strings.TrimSpace(finalDiff)
	body := "## What Changed\n\nFinal changed paths and statuses:\n\n```text\n" + escapeMarkdownFence(diffSummary) + "\n```"
	if diffSummary == "" {
		body = "## What Changed\n\nFinal diff unavailable; no complete scope summary was generated."
	}
	body = neutralizeAttestationMarkers(provider, body)
	if keepsPRUpdateText(sctx) {
		return s.publishKeptDraft(sctx, provider, title, body, bodyLimit)
	}
	body = assembleDraftPRBody(sctx, body, riskLine, testingMD, pipelineMD, evidenceMD, bodyLimit, provider)
	return prContent{
		Title: title,
		Body:  body,
	}, nil
}

func createdOwnedBodyOwner(template string, suppliedBody bool) string {
	if suppliedBody {
		return "supplied PR description"
	}
	return createdBodyOwner(template)
}

func createdBodyOwner(template string) string {
	if template != "" {
		return "pr.template"
	}
	return "pr.update_text: keep"
}

func keepsPRUpdateText(sctx *pipeline.StepContext) bool {
	return sctx != nil && sctx.Config != nil && sctx.Config.PR.KeepsUpdateText()
}
