package cli

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/closingissues"
	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/pipeline/steps"
)

var (
	// Pull request numbers, which are not issues. Only the plural form covers
	// a list: in "after PR #12, #135 is still open" the second is an issue.
	textPullRequests = regexp.MustCompile(`(?i)\b(?:(?:pr|mr|pull request|merge request)` + textPullRequestItem +
		`|(?:prs|mrs|pull requests|merge requests)` + textPullRequestItem + `(?:(?:[\s,&]|and|or|to)*` + textNumberRef + `)*)`)
	// The optional first group is the project qualifier of owner/repo#42.
	textIssueRef = regexp.MustCompile(`(?:^|[^\w&#/.-])((?:[\w.-]+/)+[\w.-]+)?#([1-9]\d{0,8})\b`)
	textIssueURL = regexp.MustCompile(`https?://[^/\s]+/([\w.-]+(?:/[\w.-]+)+?)/(?:-/)?issues/([1-9]\d{0,8})\b`)
	textIssueNum = regexp.MustCompile(`(?i)\bissues?\s+([1-9]\d{0,8})\b`)

	// fix-135, issue/135, gh-135-title, the 135-title shape GitHub and GitLab
	// give a branch created from an issue, and feature/135.
	branchIssueWord = regexp.MustCompile(`(?i)(?:^|[/_-])(?:issues?|gh|(?:bug|hot)?fix(?:e[sd])?|close[sd]?|resolve[sd]?|bug)[/_-]?#?([1-9]\d{0,8})(?:$|[/_-])`)
	branchIssueLead = regexp.MustCompile(`(?:^|/)([1-9]\d{0,8})[_-][A-Za-z]`)
	branchIssueLast = regexp.MustCompile(`/#?([1-9]\d{0,8})$`)
	branchDate      = regexp.MustCompile(`(^|\D)\d{4}[/_-](?:0[1-9]|1[0-2])[/_-](?:0[1-9]|[12]\d|3[01])(\D|$)`)
)

const (
	textNumberRef       = `[(\[]?(?:(?:[\w.-]+/)+[\w.-]+)?#\d+\b[)\]]?`
	textPullRequestItem = `\s+` + textNumberRef
)

// warnMissingCloses tells the caller that an issue the branch name or intent
// mentions will not be closed by the pull request, because --closes was not
// passed. It is off unless the matching repository_overrides entry sets
// pr.warn_missing_closes, and it only prints: closure is never inferred.
//
// It runs before the push, while adding --closes can still reach the PR body.
// An issue the caller's own PR description already names is left to them, and
// a forge on which --closes would fail the PR step gets no advice to pass it.
func warnMissingCloses(ctx context.Context, w io.Writer, global *config.GlobalConfig, repo *db.Repo, branch, intent, prBody string) {
	override, ok := global.RepositoryOverrideFor(repo.UpstreamURL)
	if !ok || !override.PR.WarnMissingCloses {
		return
	}
	project := steps.ClosingReferenceRepository(ctx, global, repo)
	if project == "" {
		return
	}
	described := textIssues(prBody, project)
	refs := slices.DeleteFunc(mentionedIssues(branch, intent, project), func(ref string) bool { return containsIssue(described, ref) })
	if len(refs) == 0 {
		return
	}
	const maxNamed = 5
	named, more := refs, ""
	if len(named) > maxNamed {
		named, more = named[:maxNamed], fmt.Sprintf(" and %d more", len(refs)-maxNamed)
	}
	fmt.Fprintf(w, "warning: the branch name or intent mentions issue %s%s, but --closes was not passed, so no closing reference will be added. "+
		"For each issue it fully resolves, run `no-mistakes axi run --closes <issue>` before the PR is opened, or add the reference to the PR description afterwards.\n",
		strings.Join(named, ", "), more)
}

// mentionedIssues lists the issues the intent and then the branch name refer
// to, as textIssues spells them. A branch only carries a number, which is an
// issue of project, the pull request's own repository.
func mentionedIssues(branch, intent, project string) []string {
	refs := textIssues(intent, project)
	branch = branchDate.ReplaceAllString(branch, "$1$2")
	for _, pattern := range []*regexp.Regexp{branchIssueWord, branchIssueLead, branchIssueLast} {
		for _, match := range pattern.FindAllStringSubmatch(branch, -1) {
			if !containsIssue(refs, match[1]) {
				refs = append(refs, match[1])
			}
		}
	}
	return refs
}

// textIssues lists each issue text refers to once, spelled as --closes accepts
// it: a bare number for an issue of project, the pull request's own repository,
// and owner/repo#42 for any other.
func textIssues(text, project string) []string {
	text = textPullRequests.ReplaceAllString(text, " ")
	var refs []string
	add := func(ref string) {
		if ref = closingissues.Localize(ref, project); !containsIssue(refs, ref) {
			refs = append(refs, ref)
		}
	}
	for _, match := range textIssueURL.FindAllStringSubmatch(text, -1) {
		add(match[1] + "#" + match[2])
	}
	for _, match := range textIssueRef.FindAllStringSubmatch(text, -1) {
		if match[1] != "" {
			add(match[1] + "#" + match[2])
		} else {
			add(match[2])
		}
	}
	for _, match := range textIssueNum.FindAllStringSubmatch(text, -1) {
		add(match[1])
	}
	return refs
}

func containsIssue(refs []string, ref string) bool {
	return closingissues.Covers(refs, []string{ref})
}
