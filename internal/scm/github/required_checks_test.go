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
	const status = `{"__typename":"StatusContext","context":"slow","state":"SUCCESS","isRequired":true}`
	const classic = `{"refUpdateRule":{"requiredStatusCheckContexts":["slow"]},"branchProtectionRule":null,"rules":{"nodes":[],"pageInfo":{"hasNextPage":false}}}`
	const base = `{"refUpdateRule":{"requiredStatusCheckContexts":["fast"]},"branchProtectionRule":null,"rules":{"nodes":[
		{"type":"PULL_REQUEST"},
		{"type":"REQUIRED_STATUS_CHECKS","parameters":{"requiredStatusChecks":[{"context":"slow","integrationId":17}]}}
	],"pageInfo":{"hasNextPage":false}}}`
	for _, tc := range []struct {
		name, nodes, policy string
		wantPending         int
		wantError           bool
	}{
		{"partial snapshot", "[" + fast + "]", base, 1, false},
		{"classic status", "[" + status + "]", classic, 0, false},
		{"classic protection with admin bypass", "[" + fast + "]",
			`{"refUpdateRule":{"requiredStatusCheckContexts":[]},"branchProtectionRule":{"requiredStatusCheckContexts":["slow"]},"rules":{"nodes":[],"pageInfo":{"hasNextPage":false}}}`, 1, false},
		{"classic protection without required checks", "[" + fast + "]",
			`{"refUpdateRule":null,"branchProtectionRule":{"requiredStatusCheckContexts":null},"rules":{"nodes":[],"pageInfo":{"hasNextPage":false}}}`, 0, false},
		{"unrelated publisher", `[{"__typename":"StatusContext","context":"slow","state":"SUCCESS","isRequired":false}]`, classic, 1, false},
		{"wrong app", "[" + fast + `,{"__typename":"CheckRun","name":"slow","isRequired":true,"conclusion":"SUCCESS","checkSuite":{"app":{"databaseId":9}}}]`, base, 1, false},
		{"both passed", "[" + fast + `,{"__typename":"CheckRun","name":"slow","isRequired":true,"conclusion":"SUCCESS","checkSuite":{"app":{"databaseId":17}}}]`, base, 0, false},
		{"app-bound status", "[" + fast + "," + status + "]", base, 0, false},
		{"required check with unknown app", "[" + fast + `,{"__typename":"CheckRun","name":"slow","isRequired":true,"conclusion":"SUCCESS","checkSuite":{"app":null}}]`, base, 0, false},
		{"duplicate app pin", "[" + fast + "," + status + "]", strings.Replace(base, `{"context":"slow","integrationId":17}`, `{"context":"slow","integrationId":17},{"context":"slow","integrationId":17}`, 1), 0, false},
		{"ambiguous app pins", "[" + fast + "," + status + "]", strings.Replace(base, `{"context":"slow","integrationId":17}`, `{"context":"slow","integrationId":17},{"context":"slow","integrationId":18}`, 1), 2, false},
		{"unreadable base", "[" + fast + "]", "null", 0, true},
		{"missing classic protection field", "[" + fast + "]", `{"refUpdateRule":null,"rules":{"nodes":[],"pageInfo":{"hasNextPage":false}}}`, 0, true},
		{"missing rules", "[" + fast + "]", `{"refUpdateRule":null,"branchProtectionRule":null}`, 0, true},
		{"missing rule parameters", "[" + fast + "]", `{"refUpdateRule":null,"branchProtectionRule":null,"rules":{"nodes":[{"type":"REQUIRED_STATUS_CHECKS"}],"pageInfo":{"hasNextPage":false}}}`, 0, true},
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
			pending := 0
			for _, c := range checks {
				if c.Pending() {
					if c.Name != "slow" || c.Kind != scm.CheckKindUnregistered || c.HeadSHA != "live" {
						t.Fatalf("pending check = %+v, want missing slow check at live head", c)
					}
					pending++
				}
			}
			if pending != tc.wantPending {
				t.Fatalf("pending=%d, want %d missing slow checks", pending, tc.wantPending)
			}
		})
	}
}

func TestGetChecksRequiredRuleOnLaterPageWithoutRegisteredJobs(t *testing.T) {
	t.Parallel()
	command := githubCommitChecksCommand("", "test/repo", "live")
	host := New(githubTestCmdFactory(map[string]githubTestResponse{
		"gh pr view 123 --repo test/repo --json headRefOid --jq .headRefOid": {stdout: "live\n"},
		command: {stdout: githubChecksWithBase("[]", `{"refUpdateRule":null,"branchProtectionRule":null,"rules":{"nodes":[{"type":"PULL_REQUEST"}],"pageInfo":{"hasNextPage":true,"endCursor":"next"}}}`)},
		command + " -f ruleCursor=next": {stdout: githubChecksWithBase("[]", `{"refUpdateRule":null,"branchProtectionRule":null,"rules":{"nodes":[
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

func TestGetChecksWithBranchProtectionPermissionDenied(t *testing.T) {
	t.Parallel()
	const forbidden = `{"type":"FORBIDDEN","path":["repository","pullRequest","baseRef","branchProtectionRule"]}`
	const unreadableRollup = `{"type":"FORBIDDEN","path":["repository","object","statusCheckRollup","contexts","nodes",1]}`
	const fast = `[{"__typename":"CheckRun","name":"fast","conclusion":"SUCCESS","isRequired":false}]`
	const emptyContexts = `{"requiredStatusCheckContexts":[]}`
	const hostName = "ghe.example.com"
	for _, tc := range []struct {
		name, ref, graphErrors string
		code, wantChecks       int
		wantError              string
		branch                 githubTestResponse
	}{
		{name: "unprotected", ref: `null`, graphErrors: forbidden, code: 1, wantChecks: 1},
		{name: "visible requirements", ref: `{"requiredStatusCheckContexts":["slow"]}`, graphErrors: forbidden, code: 1, wantChecks: 2},
		{name: "zero gh exit", ref: `null`, graphErrors: forbidden, wantChecks: 1},
		{name: "REST confirms no requirements", ref: emptyContexts, graphErrors: forbidden, code: 1, wantChecks: 1,
			branch: githubTestResponse{stdout: `{"name":"release/stable","protection":{"required_status_checks":{"contexts":[]}}}`}},
		{name: "REST confirms required context", ref: emptyContexts, graphErrors: forbidden, code: 1, wantChecks: 2,
			branch: githubTestResponse{stdout: `{"name":"release/stable","protection":{"required_status_checks":{"contexts":["slow"]}}}`}},
		{name: "REST lookup denied", ref: emptyContexts, graphErrors: forbidden, code: 1, wantError: "gh api base branch protection: HTTP 403",
			branch: githubTestResponse{stderr: "HTTP 403", code: 1}},
		{name: "REST omits contexts", ref: emptyContexts, graphErrors: forbidden, code: 1, wantError: "requested branch and its required status checks",
			branch: githubTestResponse{stdout: `{"name":"release/stable","protection":{"required_status_checks":{}}}`}},
		{name: "REST returns wrong branch", ref: emptyContexts, graphErrors: forbidden, code: 1, wantError: "requested branch and its required status checks",
			branch: githubTestResponse{stdout: `{"name":"main","protection":{"required_status_checks":{"contexts":[]}}}`}},
		{name: "other forbidden field", ref: `null`, graphErrors: strings.Replace(forbidden, "branchProtectionRule", "refUpdateRule", 1), wantError: "GraphQL errors"},
		{name: "mixed GraphQL errors", ref: `null`, graphErrors: forbidden + "," + unreadableRollup, wantError: "GraphQL errors"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := `{"name":"release/stable","refUpdateRule":` + tc.ref + `,"branchProtectionRule":null,"rules":{"nodes":[],"pageInfo":{"hasNextPage":false}}}`
			response := strings.TrimSuffix(strings.TrimSpace(githubChecksWithBase(fast, base)), "}") + `,"errors":[` + tc.graphErrors + `]}`
			host := New(githubTestCmdFactory(map[string]githubTestResponse{
				"gh pr view 123 --repo ghe.example.com/test/repo --json headRefOid --jq .headRefOid":       {stdout: "live\n"},
				githubCommitChecksCommand(hostName, "test/repo", "live"):                                   {stdout: response, code: tc.code},
				"gh api --hostname ghe.example.com --method GET repos/test/repo/branches/release%2Fstable": tc.branch,
				"gh api --hostname ghe.example.com --method GET repos/test/repo/actions/runs -f head_sha=live -f per_page=100 --paginate --slurp": {
					stdout: `[{"total_count":0,"workflow_runs":[]}]`,
				},
			}), nil, hostName, "ghe.example.com/test/repo")
			checks, err := host.GetChecks(context.Background(), &scm.PR{Number: "123", HeadSHA: "live"})
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) || checks != nil {
					t.Fatalf("checks=%+v err=%v, want error containing %q", checks, err, tc.wantError)
				}
				return
			}
			if err != nil || len(checks) != tc.wantChecks || checks[0].Bucket != scm.CheckBucketPass {
				t.Fatalf("checks=%+v err=%v, want %d checks starting with passing fast check", checks, err, tc.wantChecks)
			}
			if tc.wantChecks == 2 && (checks[1].Name != "slow" || !checks[1].Pending()) {
				t.Fatalf("checks=%+v, want visible requirement slow to remain pending", checks)
			}
		})
	}
}
