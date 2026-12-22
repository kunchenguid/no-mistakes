package github

import (
	"context"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/scm"
)

// partiallyUnreadableRollupResponse is the GraphQL reply GitHub sends when a
// head-commit rollup mixes a readable CheckRun with a StatusContext the token
// cannot read (issue #1780): the unreadable node comes back null and the
// response carries a FORBIDDEN entry in its errors array naming that node.
const partiallyUnreadableRollupResponse = `{"data":{"repository":{"object":{"statusCheckRollup":{"contexts":{"nodes":[` +
	`{"__typename":"CheckRun","name":"build","status":"COMPLETED","conclusion":"SUCCESS"},` +
	`null` +
	`],"pageInfo":{"hasNextPage":false,"endCursor":""}}}}}},` +
	`"errors":[{"type":"FORBIDDEN","path":["repository","object","statusCheckRollup","contexts","nodes",1],"message":"Resource not accessible by integration"}]}` + "\n"

// A rollup that is only partly readable must never be reported as passing.
// The readable CheckRun is green, so returning it alone would read as "all
// checks pass" while one context is unknown. GetChecks must fail instead, so
// the CI step counts the failure and parks for a human rather than succeeding.
// gh exits non-zero when a GraphQL response carries errors, even with partial
// data, so that is the usual path; the exit-0 case pins the decoder's own
// refusal of a null node in case gh's exit behavior ever changes.
func TestGetChecksRefusesPartiallyUnreadableRollup(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		response   githubTestResponse
		wantDetail string
	}{
		{
			name: "gh exits non-zero on the GraphQL error",
			response: githubTestResponse{
				stdout: partiallyUnreadableRollupResponse,
				stderr: "gh: Resource not accessible by integration",
				code:   1,
			},
			wantDetail: "Resource not accessible by integration",
		},
		{
			name:     "gh exits zero with a null node",
			response: githubTestResponse{stdout: partiallyUnreadableRollupResponse},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			host := New(githubTestCmdFactory(map[string]githubTestResponse{
				"gh pr view 123 --repo test/repo --json headRefOid --jq .headRefOid": {stdout: "deadbeef\n"},
				githubCommitChecksCommand("", "test/repo", "deadbeef"):               tc.response,
				"gh api --method GET repos/test/repo/actions/runs -f head_sha=deadbeef -f per_page=100 --paginate --slurp": {
					stdout: `[{"total_count":0,"workflow_runs":[]}]` + "\n",
				},
			}), nil, "", "test/repo")

			checks, err := host.GetChecks(context.Background(), &scm.PR{Number: "123", HeadSHA: "deadbeef"})
			if err == nil {
				t.Fatalf("GetChecks() = %+v, nil; want an error for the unreadable context, never the readable checks alone", checks)
			}
			if checks != nil {
				t.Fatalf("GetChecks() checks = %+v alongside error %v; want no checks from a partly unreadable rollup", checks, err)
			}
			if tc.wantDetail != "" && !strings.Contains(err.Error(), tc.wantDetail) {
				t.Fatalf("GetChecks() error = %v, want gh's GraphQL message %q in it", err, tc.wantDetail)
			}
		})
	}
}
