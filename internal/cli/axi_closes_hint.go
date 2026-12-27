package cli

import (
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/config"
)

var (
	// The optional first group marks a pull request number, which is not an
	// issue. The second is the project qualifier of owner/repo#42.
	textIssueRef = regexp.MustCompile(`(?i)(?:^|[^\w&#/.-])((?:pr|mr|pull request|merge request)\s+)?((?:[\w.-]+/)+[\w.-]+)?#([1-9]\d{0,8})\b`)
	textIssueURL = regexp.MustCompile(`https?://[^/\s]+/([\w.-]+(?:/[\w.-]+)+?)/(?:-/)?issues/([1-9]\d{0,8})\b`)
	textIssueNum = regexp.MustCompile(`(?i)\bissues?\s+([1-9]\d{0,8})\b`)

	// fix-135, issue/135, gh-135-title, and the 135-title shape GitHub and
	// GitLab give a branch created from an issue.
	branchIssueWord = regexp.MustCompile(`(?i)(?:^|[/_-])(?:issues?|gh|fix(?:es)?|close[sd]?|resolves?|bug)[/_-]?#?([1-9]\d{0,8})(?:$|[/_-])`)
	branchIssueLead = regexp.MustCompile(`(?:^|/)([1-9]\d{0,8})[_-][A-Za-z]`)
)

// warnMissingCloses tells the caller that an issue the branch name or intent
// mentions will not be closed by the pull request, because --closes was not
// passed. It is off unless the matching repository_overrides entry sets
// pr.warn_missing_closes, and it only prints: closure is never inferred.
//
// It runs before the push, while adding --closes can still reach the PR body.
// An issue the caller's own PR description already names is left to them.
func warnMissingCloses(w io.Writer, global *config.GlobalConfig, remote, branch, intent, prBody string) {
	override, ok := global.RepositoryOverrideFor(remote)
	if !ok || !override.PR.WarnMissingCloses {
		return
	}
	refs := mentionedIssues(branch, intent)
	described := issueNumbers(textIssues(prBody))
	refs = slices.DeleteFunc(refs, func(ref string) bool { return slices.Contains(described, issueNumber(ref)) })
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
// to, spelled as --closes accepts them. A branch only carries a number, so one
// the intent already named is not repeated.
func mentionedIssues(branch, intent string) []string {
	refs := textIssues(intent)
	numbers := issueNumbers(refs)
	for _, pattern := range []*regexp.Regexp{branchIssueWord, branchIssueLead} {
		for _, match := range pattern.FindAllStringSubmatch(branch, -1) {
			if !slices.Contains(numbers, match[1]) {
				refs, numbers = append(refs, match[1]), append(numbers, match[1])
			}
		}
	}
	return refs
}

func textIssues(text string) []string {
	var refs []string
	add := func(ref string) {
		if !slices.Contains(refs, ref) {
			refs = append(refs, ref)
		}
	}
	for _, match := range textIssueURL.FindAllStringSubmatch(text, -1) {
		add(match[1] + "#" + match[2])
	}
	for _, match := range textIssueRef.FindAllStringSubmatch(text, -1) {
		switch {
		case match[1] != "":
		case match[2] != "":
			add(match[2] + "#" + match[3])
		default:
			add(match[3])
		}
	}
	for _, match := range textIssueNum.FindAllStringSubmatch(text, -1) {
		add(match[1])
	}
	return refs
}

func issueNumbers(refs []string) []string {
	numbers := make([]string, 0, len(refs))
	for _, ref := range refs {
		numbers = append(numbers, issueNumber(ref))
	}
	return numbers
}

func issueNumber(ref string) string {
	return ref[strings.LastIndexByte(ref, '#')+1:]
}
