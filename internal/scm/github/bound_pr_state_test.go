package github

import (
	"context"
	"os/exec"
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

// TestGetBoundPRStateRefusesAnotherHostBeforeTheProviderCall: the provider
// would answer CLOSED for the held URL, so only the refusal before the call can
// keep that answer out.
func TestGetBoundPRStateRefusesAnotherHostBeforeTheProviderCall(t *testing.T) {
	t.Parallel()
	const held = "https://ghe.example.com/owner/repo/pull/42"
	provider := githubTestCmdFactory(map[string]githubTestResponse{
		"gh pr view 42 --repo ghe.example.com/owner/repo --json state,number,url": {stdout: `{"number":42,"state":"CLOSED","url":"` + held + `"}`},
	})
	calls := 0
	host := New(func(ctx context.Context, name string, args ...string) *exec.Cmd {
		calls++
		return provider(ctx, name, args...)
	}, nil, "github.com", "owner/repo")
	if state, err := host.GetBoundPRState(context.Background(), &scm.PR{Number: "42", URL: held}); err == nil || state != "" || calls != 0 {
		t.Fatalf("GetBoundPRState() = %q, %v after %d provider calls; want a refusal and none", state, err, calls)
	}
}
