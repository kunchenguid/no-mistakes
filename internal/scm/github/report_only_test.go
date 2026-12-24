package github

import (
	"context"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/scm"
)

// Intent (issue #1794): only GitHub's own isRequired=false marks a check as
// optional; a required or unanswered one never is.
func TestGetChecks_OptionalOnlyWhenGitHubSaysNotRequired(t *testing.T) {
	t.Parallel()
	host := New(githubTestCmdFactory(map[string]githubTestResponse{
		"gh pr view 123 --repo test/repo --json headRefOid --jq .headRefOid": {stdout: "deadbeef\n"},
		githubRequiredChecksCommand("test/repo", "deadbeef"): {
			stdout: githubCommitChecksResponse(`[
				{"__typename":"CheckRun","name":"optional-run","status":"COMPLETED","conclusion":"FAILURE","isRequired":false},
				{"__typename":"CheckRun","name":"required-run","status":"COMPLETED","conclusion":"FAILURE","isRequired":true},
				{"__typename":"StatusContext","context":"optional-status","state":"FAILURE","isRequired":false},
				{"__typename":"StatusContext","context":"unanswered-status","state":"FAILURE"}
			]`),
		},
		"gh api --method GET repos/test/repo/actions/runs -f head_sha=deadbeef -f per_page=100 --paginate --slurp": {
			stdout: `[{"total_count":0,"workflow_runs":[]}]` + "\n",
		},
	}), nil, "", "test/repo").WithRequiredStatus(true)

	checks, err := host.GetChecks(context.Background(), &scm.PR{Number: "123", HeadSHA: "deadbeef"})
	if err != nil {
		t.Fatalf("GetChecks() error = %v", err)
	}
	want := map[string]bool{"optional-run": true, "required-run": false, "optional-status": true, "unanswered-status": false}
	if len(checks) != len(want) {
		t.Fatalf("checks = %+v, want %d", checks, len(want))
	}
	for _, check := range checks {
		if check.Optional != want[check.Name] {
			t.Errorf("%s: Optional = %v, want %v", check.Name, check.Optional, want[check.Name])
		}
	}
}

// A run that knows only the PR URL still asks GraphQL by number.
func TestGetChecks_PRKnownOnlyByURL(t *testing.T) {
	t.Parallel()
	const url = "https://github.com/test/repo/pull/123"
	host := New(githubTestCmdFactory(map[string]githubTestResponse{
		"gh pr view " + url + " --repo test/repo --json headRefOid --jq .headRefOid": {stdout: "deadbeef\n"},
		githubRequiredChecksCommand("test/repo", "deadbeef"): {
			stdout: githubCommitChecksResponse(`[{"__typename":"StatusContext","context":"optional-status","state":"FAILURE","isRequired":false}]`),
		},
		"gh api --method GET repos/test/repo/actions/runs -f head_sha=deadbeef -f per_page=100 --paginate --slurp": {
			stdout: `[{"total_count":0,"workflow_runs":[]}]` + "\n",
		},
	}), nil, "", "test/repo").WithRequiredStatus(true)

	checks, err := host.GetChecks(context.Background(), &scm.PR{URL: url, HeadSHA: "deadbeef"})
	if err != nil {
		t.Fatalf("GetChecks() error = %v", err)
	}
	if len(checks) != 1 || !checks[0].Optional {
		t.Fatalf("checks = %+v, want the one optional status", checks)
	}
}

func githubRequiredChecksCommand(repo, headSHA string) string {
	return strings.Replace(githubCommitChecksCommand("", repo, headSHA), commitChecksQuery, requiredChecksQuery, 1) + " -F number=123"
}

// Intent (issue #1794): without a list the check read asks nothing about
// required status and needs no PR number.
func TestGetChecks_AsksNothingAboutRequirementWithoutAList(t *testing.T) {
	t.Parallel()
	const url = "https://github.com/test/repo/merge-queue"
	host := New(githubTestCmdFactory(map[string]githubTestResponse{
		"gh pr view " + url + " --repo test/repo --json headRefOid --jq .headRefOid": {stdout: "deadbeef\n"},
		githubCommitChecksCommand("", "test/repo", "deadbeef"): {
			stdout: githubCommitChecksResponse(`[{"__typename":"StatusContext","context":"status","state":"FAILURE"}]`),
		},
		"gh api --method GET repos/test/repo/actions/runs -f head_sha=deadbeef -f per_page=100 --paginate --slurp": {
			stdout: `[{"total_count":0,"workflow_runs":[]}]` + "\n",
		},
	}), nil, "", "test/repo")

	checks, err := host.GetChecks(context.Background(), &scm.PR{URL: url, HeadSHA: "deadbeef"})
	if err != nil {
		t.Fatalf("GetChecks() error = %v", err)
	}
	if len(checks) != 1 || checks[0].Optional {
		t.Fatalf("checks = %+v, want the one status, not optional", checks)
	}
}
