package origin

import (
	"context"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/scm"
)

// TestGetBoundPRState: a closed PR that is not the held one must be refused,
// also when it has the same number in the repository registered now.
func TestGetBoundPRState(t *testing.T) {
	t.Parallel()
	const live = "https://cursor.com/codebase/owner/repo/pull/42"
	for _, tc := range []struct {
		name, held string
		want       scm.PRState
	}{
		{"held PR", live, scm.PRStateClosed},
		{"same number in another repository", "https://cursor.com/codebase/old/repo/pull/42", ""},
		{"no held URL", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			host := New(originTestCmdFactory(map[string]originTestResponse{
				"origin pr view 42 --repo owner/repo --json " + viewJSONFields: {stdout: `{"number":42,"status":"closed","url":"` + live + `"}`},
			}), nil, "owner/repo", false)
			state, err := host.GetBoundPRState(context.Background(), &scm.PR{Number: "42", URL: tc.held})
			if state != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("GetBoundPRState() = %q, %v; want %q", state, err, tc.want)
			}
		})
	}
}
