package gitea

import (
	"context"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/scm"
)

// TestGetBoundPRState: a closed PR that is not the held one must be refused,
// also when it has the same number in the repository registered now.
func TestGetBoundPRState(t *testing.T) {
	t.Parallel()
	const live = "https://gitea.example.com/owner/repo/pulls/42"
	for _, tc := range []struct {
		name, held string
		want       scm.PRState
	}{
		{"held PR", live, scm.PRStateClosed},
		{"same number in another repository", "https://gitea.example.com/old/repo/pulls/42", ""},
		{"no held URL", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			host := New(giteaTestCmdFactory(map[string]giteaTestResponse{
				"tea pulls 42 --repo owner/repo --login work --output json": {stdout: `{"index":42,"state":"closed","url":"` + live + `"}`},
			}), nil, "gitea.example.com", scm.TeaAccount{Login: "work"}, "owner/repo")
			state, err := host.GetBoundPRState(context.Background(), &scm.PR{Number: "42", URL: tc.held})
			if state != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("GetBoundPRState() = %q, %v; want %q", state, err, tc.want)
			}
		})
	}
}
