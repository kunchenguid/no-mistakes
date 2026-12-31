package github

import (
	"context"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/scm"
)

// TestGetBoundPRState: the host is registered for another repository than the
// held PR, so only the held URL may select the repository that is read.
func TestGetBoundPRState(t *testing.T) {
	t.Parallel()
	const held = "https://github.com/owner/repo/pull/42"
	for _, tc := range []struct {
		name, held, stdout string
		want               scm.PRState
	}{
		{"open", held, `{"number":42,"state":"OPEN","url":"` + held + `"}`, scm.PRStateOpen},
		{"closed", held, `{"number":42,"state":"CLOSED","url":"` + held + `"}`, scm.PRStateClosed},
		{"merged", held, `{"number":42,"state":"MERGED","url":"` + held + `"}`, scm.PRStateMerged},
		{"same number in another repository", held, `{"number":42,"state":"CLOSED","url":"https://github.com/moved/repo/pull/42"}`, ""},
		{"other number", held, `{"number":43,"state":"CLOSED","url":"https://github.com/owner/repo/pull/43"}`, ""},
		{"no URL", held, `{"number":42,"state":"CLOSED"}`, ""},
		{"held URL on another host", "https://ghe.example.com/owner/repo/pull/42", `{"number":42,"state":"CLOSED","url":"https://ghe.example.com/owner/repo/pull/42"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			host := New(githubTestCmdFactory(map[string]githubTestResponse{
				"gh pr view 42 --repo owner/repo --json state,number,url": {stdout: tc.stdout},
			}), nil, "github.com", "moved/repo")
			state, err := host.GetBoundPRState(context.Background(), &scm.PR{Number: "42", URL: tc.held})
			if state != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("GetBoundPRState() = %q, %v; want %q", state, err, tc.want)
			}
		})
	}
}
