package github

import (
	"context"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/scm"
)

func TestGetChecksRequiredContexts(t *testing.T) {
	t.Parallel()
	const fast = `{"__typename":"CheckRun","name":"fast","status":"COMPLETED","conclusion":"SUCCESS","isRequired":true}`
	const base = `{"refUpdateRule":{"requiredStatusCheckContexts":["fast"]},"rules":{"nodes":[
		{"type":"PULL_REQUEST"},
		{"type":"REQUIRED_STATUS_CHECKS","parameters":{"requiredStatusChecks":[{"context":"slow","integrationId":17}]}}
	],"pageInfo":{"hasNextPage":false}}}`
	for _, tc := range []struct {
		name, nodes, policy    string
		wantPending, wantError bool
	}{
		{"partial snapshot", "[" + fast + "]", base, true, false},
		{"classic status", `[{"__typename":"StatusContext","context":"slow","state":"SUCCESS","isRequired":true}]`,
			`{"refUpdateRule":{"requiredStatusCheckContexts":["slow"]},"rules":{"nodes":[],"pageInfo":{"hasNextPage":false}}}`, false, false},
		{"unrelated publisher", `[{"__typename":"StatusContext","context":"slow","state":"SUCCESS","isRequired":false}]`,
			`{"refUpdateRule":{"requiredStatusCheckContexts":["slow"]},"rules":{"nodes":[],"pageInfo":{"hasNextPage":false}}}`, true, false},
		{"wrong app", "[" + fast + `,{"__typename":"CheckRun","name":"slow","isRequired":true,"conclusion":"SUCCESS","checkSuite":{"app":{"databaseId":9}}}]`, base, true, false},
		{"both passed", "[" + fast + `,{"__typename":"CheckRun","name":"slow","isRequired":true,"conclusion":"SUCCESS","checkSuite":{"app":{"databaseId":17}}}]`, base, false, false},
		{"unreadable base", "[" + fast + "]", "null", false, true},
		{"missing rules", "[" + fast + "]", `{"refUpdateRule":null}`, false, true},
		{"missing rule parameters", "[" + fast + "]", `{"refUpdateRule":null,"rules":{"nodes":[{"type":"REQUIRED_STATUS_CHECKS"}],"pageInfo":{"hasNextPage":false}}}`, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := New(githubTestCmdFactory(map[string]githubTestResponse{
				"gh pr view 123 --repo test/repo --json headRefOid --jq .headRefOid": {stdout: "live\n"},
				githubCommitChecksCommand("", "test/repo", "live"):                   {stdout: githubChecksWithBase(tc.nodes, tc.policy)},
				"gh api --method GET repos/test/repo/actions/runs -f head_sha=live -f per_page=100 --paginate --slurp": {
					stdout: `[{"total_count":0,"workflow_runs":[]}]`,
				},
			}), nil, "", "test/repo")
			checks, err := host.GetChecks(context.Background(), &scm.PR{Number: "123", HeadSHA: "old"})
			if tc.wantError {
				if err == nil || !strings.Contains(err.Error(), "required") || checks != nil {
					t.Fatalf("checks=%+v err=%v, want required-check read failure", checks, err)
				}
				return
			}
			if err != nil || len(checks) == 0 || checks[0].Bucket != scm.CheckBucketPass {
				t.Fatalf("checks=%+v err=%v, want first check passing", checks, err)
			}
			var pending []string
			for _, c := range checks {
				if c.Pending() {
					pending = append(pending, c.Name)
				}
			}
			if (len(pending) > 0) != tc.wantPending || len(pending) > 1 || len(pending) == 1 && pending[0] != "slow" {
				t.Fatalf("pending=%v, want slow pending=%v", pending, tc.wantPending)
			}
		})
	}
}

func TestGetChecksRequiredRuleOnLaterPageWithoutRegisteredJobs(t *testing.T) {
	t.Parallel()
	command := githubCommitChecksCommand("", "test/repo", "live")
	host := New(githubTestCmdFactory(map[string]githubTestResponse{
		"gh pr view 123 --repo test/repo --json headRefOid --jq .headRefOid": {stdout: "live\n"},
		command: {stdout: githubChecksWithBase("[]", `{"refUpdateRule":null,"rules":{"nodes":[{"type":"PULL_REQUEST"}],"pageInfo":{"hasNextPage":true,"endCursor":"next"}}}`)},
		command + " -f ruleCursor=next": {stdout: githubChecksWithBase("[]", `{"refUpdateRule":null,"rules":{"nodes":[
			{"type":"REQUIRED_STATUS_CHECKS","parameters":{"requiredStatusChecks":[{"context":"slow","integrationId":null}]}}
		],"pageInfo":{"hasNextPage":false}}}`)},
		"gh api --method GET repos/test/repo/actions/runs -f head_sha=live -f per_page=100 --paginate --slurp": {
			stdout: `[{"total_count":1,"workflow_runs":[{"id":1,"name":"slow","status":"completed","conclusion":"success"}]}]`,
		},
	}), nil, "", "test/repo")
	checks, err := host.GetChecks(context.Background(), &scm.PR{Number: "123", HeadSHA: "old"})
	if err != nil || len(checks) != 2 || checks[0].Name != "slow" || !checks[0].Pending() || checks[0].HeadSHA != "live" || checks[1].Bucket != scm.CheckBucketPass {
		t.Fatalf("checks=%+v err=%v, a workflow summary must not cover a missing required job", checks, err)
	}
}
