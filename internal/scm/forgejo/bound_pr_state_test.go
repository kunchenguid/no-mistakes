package forgejo

import (
	"context"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/scm"
)

// TestGetBoundPRState: a closed PR that is not the held one must be refused,
// also when it has the same number in the repository registered now.
func TestGetBoundPRState(t *testing.T) {
	t.Parallel()
	const live = testPRURL
	for _, tc := range []struct {
		name, held string
		want       scm.PRState
	}{
		{"held PR", live, scm.PRStateClosed},
		{"same number in another repository", "https://evil.example/octo/widgets/pulls/42", ""},
		{"no held URL", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			host := newTestHost(&fakeRecorder{responses: []fakeResponse{{stdout: `{"pull_request":` + pullJSON("closed", false, testHeadSHA) + `}`}}})
			state, err := host.GetBoundPRState(context.Background(), &scm.PR{Number: "42", URL: tc.held})
			if state != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("GetBoundPRState() = %q, %v; want %q", state, err, tc.want)
			}
		})
	}
}
