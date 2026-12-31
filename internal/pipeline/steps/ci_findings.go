package steps

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/scm"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// Bounds on the review-bot comment findings one observation may carry. The
// findings payload rides the IPC event stream, and one oversized frame kills
// the whole subscription (see the executor's approval-park comment), so a bot
// that left hundreds of comments is summarized past this point rather than
// rendered in full.
const (
	maxReviewBotCommentFindings  = 50
	maxReviewBotCommentBytes     = 2 * 1024
	maxReviewBotObservationBytes = 64 * 1024
)

type reviewBotCheck struct {
	check scm.Check
	bot   scm.ReviewBot
	// green marks a bot check that completed without failing, or a
	// registered bot with no check on the head yet. It is only
	// observed under ci.review_bot_comments: always, and unlike a red check
	// it produces nothing when the bot left no unresolved comment.
	green bool
	// reportOnly marks a listed, optional failing check: no unattended
	// resolver sends its findings to the fixer.
	reportOnly bool
}

func (c reviewBotCheck) finding(description string) Finding {
	finding := Finding{
		Severity:    types.FindingSeverityWarning,
		Action:      types.ActionAskUser,
		Category:    types.FindingCategoryCIReviewBot,
		Check:       c.check.Name,
		CheckID:     c.check.ProviderID,
		Description: description,
	}
	if c.reportOnly {
		finding.Category = types.FindingCategoryCIReviewBotReportOnly
		finding.Description += reportOnlyNote
	}
	return finding
}

// ciIssues is one settled observation of the pull request: what the monitor
// concluded is wrong with the head once every check finished and every
// authorized transient rerun was spent. It is the input to the classifier
// that turns each issue into a finding carrying its action.
type ciIssues struct {
	provider scm.Provider
	// requiredReviews is the trusted ci.required_reviews list; it alone
	// enables an opt-in review bot.
	requiredReviews []string
	// reportOnly is the trusted ci.report_only_checks list.
	reportOnly []string
	checks     []scm.Check
	// failing is the sorted list of fail-bucket check names. It may carry a
	// name more than once when same-named checks fail together.
	failing []string
	// unresolvedCancelled is the sorted list of provider-attributed checks
	// that no rerun is going to replace (see cancelledAfterRerun and
	// cancelledWithoutRerun).
	unresolvedCancelled []string
	mergeConflict       bool
	// behindBase is a green PR the forge refuses to merge until it is
	// brought up to date with its base.
	behindBase bool
	// reruns reports how many transient reruns this run spent on a check.
	reruns func(string) int
	// optionalSetupRerun reports whether a check's last rerun replaced an
	// optional setup failure; a missing replacement carries no evidence itself.
	optionalSetupRerun func(string) bool
	// botComments are the unresolved review-thread comments left by
	// registered review bots, fetched only when such a bot's check is red,
	// or, under ci.review_bot_comments: always, when it completed green or
	// has not registered on the head yet.
	botComments []scm.ReviewComment
	// greenBots asks the classifier to also read the registered review bots
	// whose check completed green or has not registered on the head yet
	// (ci.review_bot_comments: always).
	greenBots bool
	// registeredBotsOnly drops the bots that have no check on the head, so a
	// bot is read only for a head it has itself reported on
	// (ci.review_bot_comments_early).
	registeredBotsOnly bool
	// failureDetails is what each failing check's job reported about its
	// failure, keyed by checkTrackingKey (ci.failure_details).
	failureDetails map[string]string
}

// ciObservationFindings converts one settled observation into findings, one
// per issue, each carrying the action the executor's shared findings
// machinery acts on:
//
//   - a failing check the provider attributes to the job itself is an
//     auto-fix error: the repair half fetches its logs by provider identity and the fix
//     agent, not this classifier, decides whether the code caused it (its
//     no-code-change conclusion parks for a decision);
//   - such a failing check that ci.report_only_checks names and the provider
//     reports as optional is an ask-user warning instead, so it parks without
//     an automatic fix round;
//   - a merge conflict is an auto-fix error whose repair always revalidates;
//   - a green PR behind a base that requires up-to-date branches takes the
//     same rebase repair;
//   - a failing check published by a recognized review bot (scm.ReviewBotsFor)
//     is the bot's opinion about the change, not a verdict on it, so it
//     becomes one ask-user warning per unresolved bot comment, anchored to
//     the file and line the comment is about; under
//     ci.review_bot_comments: always the same rule covers a bot check that
//     completed green or has not registered yet, whose unresolved comments
//     are findings too;
//   - a provider-attributed outcome no rerun will replace is an ask-user
//     warning, exactly as before findings existed: nothing a fix agent does
//     can clear it.
//
// Review bots are recognized from provider structure only - bucket, state, the
// check suite's app identity - never from check names or log text, so that is
// as trustworthy as the status API behind it. An empty app identity is never a
// review bot. The one name match is ci.report_only_checks, exact, against the
// trusted list.
func ciObservationFindings(issues ciIssues) Findings {
	var items []Finding
	codeChecks := 0
	reportOnly := 0
	externalReviews := 0
	var botChecks []reviewBotCheck
	bots := scm.ReviewBotsFor(issues.requiredReviews)
	for _, check := range selectedFailingChecks(issues.checks, issues.failing) {
		bot, known := scm.ReviewBotForCheck(bots, check)
		if check.ExternalReview != "" && !known {
			externalReviews++
			items = append(items, Finding{
				Severity: types.FindingSeverityWarning, Action: types.ActionAskUser,
				Category: types.FindingCategoryCIReviewBot,
				Check:    check.Name, CheckID: check.ProviderID,
				Description: fmt.Sprintf("Required external review %s is %s at the current PR head; completion is not proven. Strict completion gating is supported only for documented reviewer profiles on supported forges.", check.ExternalReview, check.State),
			})
			continue
		}
		if known {
			botChecks = append(botChecks, reviewBotCheck{check: check, bot: bot, reportOnly: reportOnlyCheck(issues.reportOnly, check)})
			continue
		}
		if reportOnlyCheck(issues.reportOnly, check) {
			reportOnly++
			items = append(items, Finding{
				Severity:    types.FindingSeverityWarning,
				Action:      types.ActionAskUser,
				Category:    types.FindingCategoryCIReportOnly,
				Check:       check.Name,
				CheckID:     check.ProviderID,
				Description: ciCheckDescription(check, issues.failureDetails) + reportOnlyNote,
			})
			continue
		}
		codeChecks++
		items = append(items, Finding{
			Severity:    types.FindingSeverityError,
			Action:      types.ActionAutoFix,
			Category:    types.FindingCategoryCICheck,
			Check:       check.Name,
			CheckID:     check.ProviderID,
			Description: ciCheckDescription(check, issues.failureDetails),
		})
	}
	// A comment two checks of one app share belongs to the one that keeps
	// normal handling.
	slices.SortStableFunc(botChecks, func(a, b reviewBotCheck) int {
		switch {
		case a.reportOnly == b.reportOnly:
			return 0
		case a.reportOnly:
			return 1
		}
		return -1
	})
	if issues.greenBots {
		for _, green := range greenReviewBotChecks(bots, issues.checks) {
			if issues.registeredBotsOnly && green.check.Name == "" {
				continue
			}
			botChecks = append(botChecks, green)
		}
	}
	items = append(items, reviewBotFindings(issues.provider, botChecks, issues.botComments)...)
	if issues.mergeConflict {
		items = append(items, Finding{
			Severity:    types.FindingSeverityError,
			Action:      types.ActionAutoFix,
			Category:    types.FindingCategoryCIMergeConflict,
			Description: "PR has merge conflicts with the base branch",
		})
	}
	if issues.behindBase {
		items = append(items, Finding{
			Severity:    types.FindingSeverityError,
			Action:      types.ActionAutoFix,
			Category:    types.FindingCategoryCIBehindBase,
			Description: ciBehindBaseDescription,
		})
	}
	transient, transientSummary := unresolvedTransientFindings(issues.unresolvedCancelled, issues.checks, issues.reruns, issues.reportOnly, issues.optionalSetupRerun)
	items = append(items, transient...)

	var parts []string
	if externalReviews > 0 {
		parts = append(parts, fmt.Sprintf("%d required external reviews incomplete", externalReviews))
	}
	switch codeChecks {
	case 0:
	case 1:
		parts = append(parts, "1 CI check failing")
	default:
		parts = append(parts, fmt.Sprintf("%d CI checks failing", codeChecks))
	}
	if reportOnly == 1 {
		parts = append(parts, "1 report-only CI check failing")
	} else if reportOnly > 1 {
		parts = append(parts, fmt.Sprintf("%d report-only CI checks failing", reportOnly))
	}
	if issues.mergeConflict {
		parts = append(parts, "PR has merge conflicts with the base branch")
	}
	if issues.behindBase {
		parts = append(parts, ciBehindBaseDescription)
	}
	if summary := reviewBotSummary(items); summary != "" {
		parts = append(parts, summary)
	}
	if len(transient) > 0 {
		parts = append(parts, transientSummary)
	}
	return Findings{Summary: strings.Join(parts, "; "), Items: items}
}

const reportOnlyNote = " - report-only (ci.report_only_checks), so no automatic fix"

// reportOnlyCheck requires the provider's own word that the check is optional:
// a standing list must never hide a failure that blocks the merge. A setup
// failure counts even once it is bucketed as cancelled for the rerun policy; a
// check that was only cancelled has not failed.
func reportOnlyCheck(names []string, check scm.Check) bool {
	return (check.Failing() || check.PreRunFailure) && check.Optional && slices.Contains(names, check.Name)
}

func reportOnlyChecks(sctx *pipeline.StepContext) []string {
	if sctx.Config == nil {
		return nil
	}
	return sctx.Config.CI.ReportOnlyChecks
}

// logListedRequiredChecks says why a listed failure was not treated as
// report-only; without it the setting looks ignored.
func logListedRequiredChecks(sctx *pipeline.StepContext, checks []scm.Check) {
	for _, check := range checks {
		if (check.Failing() || check.PreRunFailure) && !check.Optional && slices.Contains(reportOnlyChecks(sctx), check.Name) {
			sctx.Log(fmt.Sprintf("warning: %q is listed in ci.report_only_checks but the provider does not report it as optional, so it keeps normal handling", check.Name))
		}
	}
}

// ciObservationOutcome is the step outcome for a settled observation. A
// blocking severity parks the step unless the executor auto-fixes first;
// AutoFixable is what lets the executor's auto_fix.ci loop pick up the
// auto-fix findings, and it is false when nothing here is one, so a poll
// with only ask-user findings never starts a round.
func ciObservationOutcome(findings Findings) *pipeline.StepOutcome {
	encoded, _ := json.Marshal(findings)
	return &pipeline.StepOutcome{
		NeedsApproval: hasBlockingFindings(findings.Items),
		AutoFixable:   hasAutoFixFindings(findings.Items),
		Findings:      string(encoded),
	}
}

func hasAutoFixFindings(items []Finding) bool {
	for _, item := range items {
		if item.ActionOrDefault() == types.ActionAutoFix {
			return true
		}
	}
	return false
}

func selectedFailingChecks(checks []scm.Check, names []string) []scm.Check {
	used := make([]bool, len(checks))
	selected := make([]scm.Check, 0, len(names))
	for _, name := range names {
		matched := false
		for i, check := range checks {
			if used[i] || !check.Failing() || check.Name != name {
				continue
			}
			selected = append(selected, check)
			used[i] = true
			matched = true
			break
		}
		if !matched {
			selected = append(selected, scm.Check{Name: name, Bucket: scm.CheckBucketFail})
		}
	}
	return selected
}

// ciCheckDescription keeps the "CI check failing: <name>" prefix every earlier
// CI gate used, then adds the provider's own state and details link so a human
// reading the gate can open the check without leaving the finding. Under
// ci.failure_details it ends with what the failed job reported.
func ciCheckDescription(check scm.Check, details map[string]string) string {
	description := fmt.Sprintf("CI check failing: %s", check.Name)
	if state := strings.ToLower(strings.TrimSpace(check.State)); state != "" {
		description += fmt.Sprintf(" - provider reported %s", state)
	}
	if link := strings.TrimSpace(check.Link); link != "" {
		description += " - " + link
	}
	if detail := details[checkTrackingKey(check)]; detail != "" {
		description += " - " + detail
	}
	return description
}

// reviewBotFindings renders red review-bot checks as ask-user findings for
// their unresolved comments, bounded once across the complete observation.
// A red check with no unresolved comment still needs a decision, so it becomes
// one finding of its own rather than disappearing. Evidence a required-review
// adapter attached to its own check (scm.Check.ReviewFindings) belongs to that
// check by construction and comes first, so a separately read copy of the same
// comment is not rendered twice.
func reviewBotFindings(provider scm.Provider, checks []reviewBotCheck, comments []scm.ReviewComment) []Finding {
	var candidates []Finding
	seenComments := map[string]bool{}
	for _, checked := range checks {
		matched := false
		hasComments := false
		attached := len(checked.check.ReviewFindings)
		for i, comment := range append(append([]scm.ReviewComment(nil), checked.check.ReviewFindings...), comments...) {
			if i >= attached {
				author, ok := scm.ReviewBotForLogin(provider, comment.Author)
				identityMatches := ok && (author.AuthorID == 0 || comment.AuthorID == author.AuthorID)
				// An adapter-verified instance identity stands in for the
				// registry's GitHub.com ID, but only for the same bot.
				if checked.check.ExternalReview != "" && comment.VerifiedAuthor && ok && author.Identity() == checked.bot.Identity() {
					identityMatches = true
				}
				if !ok || author.Identity() != checked.bot.Identity() || !identityMatches {
					continue
				}
			}
			hasComments = true
			key := "id:" + comment.ID
			if comment.ID == "" {
				key = fmt.Sprintf("content:%s\x00%s\x00%d\x00%s", comment.Author, comment.Path, comment.Line, comment.Body)
			}
			if seenComments[key] {
				continue
			}
			seenComments[key] = true
			matched = true
			body := clipUTF8(strings.TrimSpace(comment.Body), maxReviewBotCommentBytes)
			if url := strings.TrimSpace(comment.URL); i < attached && url != "" {
				body += " - " + url
			}
			finding := checked.finding(fmt.Sprintf("%s: %s", strings.TrimSpace(comment.Author), body))
			finding.File, finding.Line = comment.Path, comment.Line
			candidates = append(candidates, finding)
		}
		incompleteReview := checked.check.ExternalReview != "" && checked.check.State != "UNRESOLVED_FINDINGS"
		if checked.green || matched && !incompleteReview {
			continue
		}
		description := fmt.Sprintf("Review bot check failing: %s", checked.check.Name)
		if checked.check.ExternalReview != "" {
			description = fmt.Sprintf("Required external review %s is %s at the current PR head", checked.check.ExternalReview, checked.check.State)
		}
		if link := strings.TrimSpace(checked.check.Link); link != "" {
			description += " - " + link
		}
		switch {
		case checked.check.ExternalReview != "":
			description += " - review completion or resolution is still required"
		case hasComments:
			description += " - its unresolved comments are represented by another failed check from the same app"
		default:
			description += " - no unresolved review comments were found, so decide whether to proceed"
		}
		candidates = append(candidates, checked.finding(description))
	}
	findingSize := func(item Finding) int {
		raw, _ := json.Marshal(item)
		return len(raw)
	}
	var items []Finding
	bytesUsed := 0
	omitted := 0
	for i, item := range candidates {
		size := findingSize(item)
		if len(items) == maxReviewBotCommentFindings || bytesUsed+size > maxReviewBotObservationBytes {
			omitted = len(candidates) - i
			break
		}
		items = append(items, item)
		bytesUsed += size
	}
	if omitted == 0 {
		return items
	}
	// An unattended resolver waits only for a report-only finding it can see, so
	// the marker stands in for any it omits.
	marker := func() Finding {
		finding := Finding{
			Severity:    types.FindingSeverityWarning,
			Action:      types.ActionAskUser,
			Category:    types.FindingCategoryCIReviewBot,
			Check:       checks[0].check.Name,
			CheckID:     checks[0].check.ProviderID,
			Description: fmt.Sprintf("%d more review-bot findings were omitted from this gate; read them on the pull request", omitted),
		}
		rest := candidates[len(items):]
		if i := slices.IndexFunc(rest, func(item Finding) bool { return types.IsReportOnlyCategory(item.Category) }); i >= 0 {
			finding.Category, finding.Check, finding.CheckID = rest[i].Category, rest[i].Check, rest[i].CheckID
		}
		return finding
	}
	for len(items) > 0 && (len(items) >= maxReviewBotCommentFindings || bytesUsed+findingSize(marker()) > maxReviewBotObservationBytes) {
		last := items[len(items)-1]
		items = items[:len(items)-1]
		bytesUsed -= findingSize(last)
		omitted++
	}
	return append(items, marker())
}

// clipUTF8 shortens s to at most limit bytes without splitting a character,
// marking the cut.
func clipUTF8(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "..."
}

func reviewBotSummary(items []Finding) string {
	byCheck := map[string]int{}
	var order []string
	for _, item := range items {
		if !types.IsReviewBotCategory(item.Category) {
			continue
		}
		if _, ok := byCheck[item.Check]; !ok {
			order = append(order, item.Check)
		}
		byCheck[item.Check]++
	}
	parts := make([]string, 0, len(order))
	for _, name := range order {
		count := byCheck[name]
		subject := fmt.Sprintf("review bot check %s needs", name)
		if name == "" {
			subject = "review bot comments need"
		}
		if count == 1 {
			parts = append(parts, fmt.Sprintf("%s a decision (1 finding)", subject))
			continue
		}
		parts = append(parts, fmt.Sprintf("%s a decision (%d findings)", subject, count))
	}
	return strings.Join(parts, "; ")
}

// reviewBotCommentsAlways reports whether ci.review_bot_comments asks the
// CI step to read a review bot's comments when its check completed green or has
// not registered on the head yet, not only when it failed.
func reviewBotCommentsAlways(sctx *pipeline.StepContext) bool {
	return sctx.Config != nil && sctx.Config.CI.ReviewBotComments == config.CIReviewBotCommentsAlways
}

// greenReviewBotChecks returns the registered review-bot checks that
// completed without failing, plus a nameless entry for every registered bot
// with no check on this head at all: a bot that has not registered its check
// on a new head yet can still have unresolved comments from an earlier one. A
// pending or cancelled bot check is excluded: its review may still be
// posting, and reading comments before the check completes would race it.
func greenReviewBotChecks(bots []scm.ReviewBot, checks []scm.Check) []reviewBotCheck {
	var green []reviewBotCheck
	present := map[string]bool{}
	for _, check := range checks {
		bot, ok := scm.ReviewBotForCheck(bots, check)
		if !ok {
			continue
		}
		present[bot.Identity()] = true
		if check.Bucket == scm.CheckBucketPass || check.Bucket == scm.CheckBucketSkip {
			green = append(green, reviewBotCheck{check: check, bot: bot, green: true})
		}
	}
	for _, bot := range bots {
		if !present[bot.Identity()] {
			green = append(green, reviewBotCheck{bot: bot, green: true})
		}
	}
	return green
}

// readReviewBotComments returns the PR's unresolved review-bot comments, or
// nil when the host cannot supply them.
func readReviewBotComments(sctx *pipeline.StepContext, host scm.Host, pr *scm.PR) ([]scm.ReviewComment, error) {
	if !host.Capabilities().ReviewComments {
		return nil, nil
	}
	rch, ok := host.(scm.ReviewCommentsHost)
	if !ok {
		return nil, nil
	}
	comments, err := rch.GetReviewComments(sctx.Ctx, pr)
	if errors.Is(err, scm.ErrUnsupported) {
		return nil, nil
	}
	return comments, err
}

// reviewBotComments fetches the unresolved review-bot comments when a
// registered review bot's check is red, or under ci.review_bot_comments:
// always when one completed green or has not registered yet, and the host
// can supply them. It is best effort: an unreadable comment list leaves the
// bot's check finding without its comments rather than failing the
// observation.
func reviewBotComments(sctx *pipeline.StepContext, host scm.Host, pr *scm.PR, checks []scm.Check) []scm.ReviewComment {
	bots := scm.ReviewBotsFor(requiredReviews(sctx))
	wanted := reviewBotCommentsAlways(sctx) && len(greenReviewBotChecks(bots, checks)) > 0
	for _, check := range checks {
		if _, ok := scm.ReviewBotForCheck(bots, check); ok && check.Failing() {
			wanted = true
			break
		}
	}
	if !wanted {
		return nil
	}
	comments, err := readReviewBotComments(sctx, host, pr)
	if err != nil {
		sctx.Log(fmt.Sprintf("warning: could not read review bot comments: %v", err))
		return nil
	}
	return comments
}

// greenReviewBotFindings is the observation for an all-green head under
// ci.review_bot_comments: always: the unresolved comments of every registered
// review bot whose check completed green or has not registered on this head
// yet, through the same classifier a red bot check uses. Empty when the policy
// is on_failure or the bots left nothing unresolved. Unlike reviewBotComments it
// returns the read error, because the caller would otherwise report
// checks-passed over comments it never read.
func (s *CIStep) greenReviewBotFindings(sctx *pipeline.StepContext, host scm.Host, pr *scm.PR, checks []scm.Check) (Findings, error) {
	if !reviewBotCommentsAlways(sctx) || len(greenReviewBotChecks(scm.ReviewBotsFor(requiredReviews(sctx)), checks)) == 0 {
		return Findings{}, nil
	}
	comments, err := readReviewBotComments(sctx, host, pr)
	if err != nil {
		return Findings{}, err
	}
	findings := ciObservationFindings(ciIssues{
		provider:        host.Provider(),
		requiredReviews: requiredReviews(sctx),
		checks:          checks,
		reruns:          s.transientReruns.used,
		botComments:     comments,
		greenBots:       true,
	})
	if s.continueForMergeability {
		findings = s.withoutDismissed(findings)
	}
	return findings, nil
}

// reviewBotCommentsEarly reports whether ci.review_bot_comments_early asks the
// CI step to surface a review bot's comments while other checks still run.
func reviewBotCommentsEarly(sctx *pipeline.StepContext) bool {
	return sctx.Config != nil && sctx.Config.CI.ReviewBotCommentsEarly
}

// completedReviewBotChecks returns the registered review-bot checks that have
// completed on this head and that the current ci.review_bot_comments policy
// reads: a failing one always, a passing or skipped one only under always.
// A bot with no check on the head yet is never returned, because its
// unresolved threads can belong to an earlier head.
func completedReviewBotChecks(sctx *pipeline.StepContext, checks []scm.Check) []scm.Check {
	bots := scm.ReviewBotsFor(requiredReviews(sctx))
	var completed []scm.Check
	for _, check := range checks {
		if _, ok := scm.ReviewBotForCheck(bots, check); !ok {
			continue
		}
		switch {
		case check.Failing():
			completed = append(completed, check)
		case reviewBotCommentsAlways(sctx) && (check.Bucket == scm.CheckBucketPass || check.Bucket == scm.CheckBucketSkip):
			completed = append(completed, check)
		}
	}
	return completed
}

// earlyReviewBotFindings is the observation under
// ci.review_bot_comments_early while other checks are still running: the
// unresolved comments of the registered review bots whose own check completed
// on this head, read through readReviewBotComments and classified by
// ciObservationFindings exactly as the settled observation does. Empty when
// no such bot has completed or it left nothing to decide. Only the bot checks
// are observed: any other check that fails later gets its own round once it
// completes.
func (s *CIStep) earlyReviewBotFindings(sctx *pipeline.StepContext, host scm.Host, pr *scm.PR, checks []scm.Check) (Findings, error) {
	completed := completedReviewBotChecks(sctx, checks)
	if len(completed) == 0 {
		return Findings{}, nil
	}
	comments, err := readReviewBotComments(sctx, host, pr)
	if err != nil {
		return Findings{}, err
	}
	var failing []string
	for _, check := range completed {
		if check.Failing() {
			failing = append(failing, check.Name)
		}
	}
	sort.Strings(failing)
	findings := ciObservationFindings(ciIssues{
		provider:           host.Provider(),
		requiredReviews:    requiredReviews(sctx),
		reportOnly:         reportOnlyChecks(sctx),
		checks:             completed,
		failing:            failing,
		reruns:             s.transientReruns.used,
		botComments:        comments,
		greenBots:          reviewBotCommentsAlways(sctx),
		registeredBotsOnly: true,
	})
	return s.withoutDismissed(findings), nil
}

func (s *CIStep) withoutDismissed(findings Findings) Findings {
	if len(s.earlyDismissed) == 0 || len(findings.Items) == 0 {
		return findings
	}
	open := make([]Finding, 0, len(findings.Items))
	for _, item := range findings.Items {
		if !s.earlyDismissed[earlyFindingKey(item)] {
			open = append(open, item)
		}
	}
	if len(open) == len(findings.Items) {
		return findings
	}
	findings.Items = open
	if len(open) == 0 {
		return Findings{}
	}
	return findings
}

func earlyFindingKey(item Finding) string {
	return fmt.Sprintf("%s\x00%s\x00%d\x00%s", item.Check, item.File, item.Line, item.Description)
}

// ContinueAfterApproval keeps the CI step monitoring when an operator approves
// or skips an early review-bot round: the answer dismisses those comments for
// the early observation only, and any other check that is still running, has
// failed, or cannot be read gets its own round from the settled observation.
// The step completes as an ordinary approve or skip only for a gate that is
// not made of review-bot findings alone, or when the live checks were read for
// this head, every check other than a review bot's has completed green, and
// mergeability does not still need a round. A conflict keeps the monitor
// running so that round runs. A behind base that ci.rebase_behind repairs, or
// an unresolved or failed mergeability read, does so only when no review bot's
// check is red.
func (s *CIStep) ContinueAfterApproval(sctx *pipeline.StepContext, findingsJSON string) bool {
	if !reviewBotCommentsEarly(sctx) {
		return false
	}
	parsed, err := types.ParseFindingsJSON(findingsJSON)
	if err != nil || len(parsed.Items) == 0 {
		return false
	}
	for _, item := range parsed.Items {
		if !types.IsReviewBotCategory(item.Category) {
			return false
		}
	}
	settled, mergeabilityHeld := s.otherChecksSettledGreen(sctx)
	if settled {
		return false
	}
	if s.earlyDismissed == nil {
		s.earlyDismissed = map[string]bool{}
	}
	for _, item := range parsed.Items {
		s.earlyDismissed[earlyFindingKey(item)] = true
	}
	s.continueForMergeability = mergeabilityHeld
	return true
}

func (s *CIStep) monitoringAfterEarlyApproval() bool {
	return len(s.earlyDismissed) > 0
}

// otherChecksSettledGreen reports whether every check other than a review
// bot's has completed green. mergeabilityHeld is true only in that case, when
// observeMergeability still requires a conflict round or, with no red review
// bot check, a behind-base round or another read.
func (s *CIStep) otherChecksSettledGreen(sctx *pipeline.StepContext) (settled bool, mergeabilityHeld bool) {
	if sctx.Run == nil || sctx.Run.PRURL == nil {
		return false, false
	}
	host, _ := buildHost(sctx, resolvedProvider(sctx))
	if host == nil || host.Available(sctx.Ctx) != nil {
		return false, false
	}
	prURL := strings.TrimSpace(*sctx.Run.PRURL)
	prNumber, err := scm.ExtractPRNumber(prURL)
	if err != nil {
		return false, false
	}
	pr := &scm.PR{Number: prNumber, URL: prURL, HeadSHA: sctx.Run.HeadSHA}
	checks, _, moved, err := getCIChecks(sctx.Ctx, host, pr)
	if err != nil || moved {
		return false, false
	}
	// A missing required Copilot review must still hold the step here, so it
	// is never excluded.
	if hasExecutingPendingChecks(checks, false) {
		return false, false
	}
	bots := scm.ReviewBotsFor(requiredReviews(sctx))
	redBot := false
	for _, check := range checks {
		if !check.Failing() {
			continue
		}
		if _, isBot := scm.ReviewBotForCheck(bots, check); !isBot {
			return false, false
		}
		redBot = true
	}
	_, conflict, behind, known, mergeErr := observeMergeability(sctx.Ctx, host, pr)
	held := conflict || !redBot && (mergeErr != nil || !known || behind && sctx.Config != nil && sctx.Config.CI.RebaseBehind)
	return !held, held
}

// reviewBotCommentsReadFailureOutcome parks the step when, under
// ci.review_bot_comments: always, the unresolved comments of a green or
// not-yet-registered review bot could not be read on several consecutive polls. Reporting
// checks-passed without reading them is what the policy exists to prevent,
// and waiting silently would spin until ci_timeout.
func reviewBotCommentsReadFailureOutcome(err error) *pipeline.StepOutcome {
	findings := Findings{
		Summary: "review bot comments could not be read from the provider",
		Items: []Finding{{
			Severity:    types.FindingSeverityWarning,
			Action:      types.ActionAskUser,
			Category:    types.FindingCategoryCIReviewBot,
			Description: fmt.Sprintf("Every check passed, but the review bot's unresolved comments could not be read: %v. ci.review_bot_comments is \"always\", so checks-passed is not reported without reading them; decide whether to proceed.", err),
		}},
	}
	encoded, _ := json.Marshal(findings)
	return &pipeline.StepOutcome{NeedsApproval: true, Findings: string(encoded)}
}

// ciBehindBaseDescription names a green PR the forge refuses to merge until it
// is up to date with its base.
const ciBehindBaseDescription = "PR is behind a base branch that requires branches to be up to date before merging"

// ciFixTargets is what a CI fix round repairs: the findings the executor
// selected for it (the auto-fix subset of the last observation, or whatever
// the human selected at the gate), reduced to the exact checks whose logs the
// repair fetches and whether a merge conflict is among them.
type ciFixTargets struct {
	Findings      Findings
	Checks        []scm.CheckTarget
	MergeConflict bool
	// BehindBase asks for the merge-conflict repair's rebase on a PR that
	// has no conflicts but is behind its base.
	BehindBase bool
}

func parseCIFixTargets(raw string) (ciFixTargets, error) {
	if strings.TrimSpace(raw) == "" {
		return ciFixTargets{}, nil
	}
	findings, err := types.ParseFindingsJSON(raw)
	if err != nil {
		return ciFixTargets{}, err
	}
	return ciFixTargetsFromFindings(findings), nil
}

func ciFixTargetsFromFindings(findings Findings) ciFixTargets {
	targets := ciFixTargets{Findings: findings}
	seen := map[string]bool{}
	for _, item := range findings.Items {
		if item.Category == types.FindingCategoryCIMergeConflict {
			targets.MergeConflict = true
		}
		if item.Category == types.FindingCategoryCIBehindBase {
			targets.BehindBase = true
		}
		name := strings.TrimSpace(item.Check)
		id := strings.TrimSpace(item.CheckID)
		if name == "" || id != "" && seen[id] {
			continue
		}
		if id != "" {
			seen[id] = true
		}
		targets.Checks = append(targets.Checks, scm.CheckTarget{Name: name, ProviderID: id})
	}
	sort.Slice(targets.Checks, func(i, j int) bool {
		if targets.Checks[i].Name == targets.Checks[j].Name {
			return targets.Checks[i].ProviderID < targets.Checks[j].ProviderID
		}
		return targets.Checks[i].Name < targets.Checks[j].Name
	})
	return targets
}

func (t ciFixTargets) empty() bool { return len(t.Findings.Items) == 0 }

// description names the round's targets the way the CI step log always has.
func (t ciFixTargets) checkNames() []string {
	names := make([]string, 0, len(t.Checks))
	for _, check := range t.Checks {
		names = append(names, check.Name)
	}
	return names
}

func (t ciFixTargets) description() string {
	desc := strings.Join(t.checkNames(), ", ")
	switch {
	case t.MergeConflict && desc != "":
		desc += " + merge conflict"
	case t.MergeConflict:
		desc = "merge conflict"
	case t.BehindBase && desc != "":
		desc += " + behind base"
	case t.BehindBase:
		desc = "behind base"
	case desc == "":
		count := len(t.Findings.Items)
		if count == 1 {
			return "1 selected finding"
		}
		desc = fmt.Sprintf("%d selected findings", count)
	}
	return desc
}

// ciRepairParkOutcome parks the step over the findings a repair round could
// not clear, re-labelled ask-user: the fix agent has already concluded that
// no code change is warranted, or the repair could not be settled, so
// letting the auto_fix.ci loop pick the same findings up again would spend a
// round on a question only a human can answer. summary carries the agent's
// conclusion or the settlement error.
func ciRepairParkOutcome(findings Findings, deferredRaw, summary string) *pipeline.StepOutcome {
	parked := types.FindingsMetadata(findings)
	parked.Summary = summary
	encoded, _ := json.Marshal(parked)
	return ciTerminalRepairOutcome(&pipeline.StepOutcome{NeedsApproval: true, Findings: string(encoded)}, findings, deferredRaw)
}

func ciTerminalRepairOutcome(outcome *pipeline.StepOutcome, selected Findings, deferredRaw string) *pipeline.StepOutcome {
	parked, err := types.ParseFindingsJSON(outcome.Findings)
	if err != nil {
		parked = Findings{}
	}
	seenIDs := make(map[string]bool, len(parked.Items))
	seenItems := make(map[Finding]bool, len(parked.Items))
	for _, item := range parked.Items {
		if item.ID != "" {
			seenIDs[item.ID] = true
		}
		seenItems[item] = true
	}
	appendFinding := func(item Finding) {
		if item.ID != "" && seenIDs[item.ID] || seenItems[item] {
			return
		}
		parked.Items = append(parked.Items, item)
		if item.ID != "" {
			seenIDs[item.ID] = true
		}
		seenItems[item] = true
	}
	for _, item := range selected.Items {
		item.Action = types.ActionAskUser
		appendFinding(item)
	}
	if deferred, err := types.ParseFindingsJSON(deferredRaw); err == nil {
		for _, item := range deferred.Items {
			appendFinding(item)
		}
	}
	encoded, _ := json.Marshal(parked)
	outcome.NeedsApproval = true
	outcome.AutoFixable = false
	outcome.Findings = string(encoded)
	return outcome
}
