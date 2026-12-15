package gitlab

import (
	"context"
	"os/exec"
	"reflect"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/scm"
)

// TestGetBoundPRState covers the parked-gate observer's GitLab read: it is
// bound to the held MR's project, it refuses a response for another MR, and
// it never reads the transient locked state as closed.
func TestGetBoundPRState(t *testing.T) {
	t.Parallel()
	const held = "https://gitlab.example.com/group/project/-/merge_requests/42"
	cases := []struct {
		name, stdout string
		want         scm.PRState
		wantErr      bool
	}{
		{"opened", `{"iid":42,"web_url":"` + held + `","state":"opened"}`, scm.PRStateOpen, false},
		{"merged", `{"iid":42,"web_url":"` + held + `","state":"merged"}`, scm.PRStateMerged, false},
		{"closed", `{"iid":42,"web_url":"` + held + `","state":"closed"}`, scm.PRStateClosed, false},
		{"locked is not terminal", `{"iid":42,"web_url":"` + held + `","state":"locked"}`, scm.PRState("LOCKED"), false},
		{"same IID in another project", `{"iid":42,"web_url":"https://gitlab.example.com/other/project/-/merge_requests/42","state":"closed"}`, "", true},
		{"other IID", `{"iid":43,"web_url":"https://gitlab.example.com/group/project/-/merge_requests/43","state":"closed"}`, "", true},
		{"no web_url", `{"iid":42,"state":"closed"}`, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var got []string
			host := New(func(ctx context.Context, name string, args ...string) *exec.Cmd {
				got = append([]string(nil), args...)
				return gitlabTestHelperCmd(ctx, name, gitlabTestResponse{stdout: tc.stdout})
			}, nil, "gitlab.example.com", "group/project")
			state, err := host.GetBoundPRState(context.Background(), &scm.PR{Number: "42", URL: held})
			if tc.wantErr {
				if err == nil {
					t.Fatalf("GetBoundPRState() = %q, want an identity error", state)
				}
				return
			}
			if err != nil || state != tc.want {
				t.Fatalf("GetBoundPRState() = %q, %v; want %q", state, err, tc.want)
			}
			want := []string{"mr", "view", "42", "--output", "json", "--repo", "https://gitlab.example.com/group/project"}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("argv = %q, want %q", got, want)
			}
		})
	}
}

func TestGetPRStateStillMapsLockedToClosed(t *testing.T) {
	t.Parallel()
	host := New(func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return gitlabTestHelperCmd(ctx, name, gitlabTestResponse{stdout: `{"iid":42,"state":"locked"}`})
	}, nil, "gitlab.example.com", "group/project")
	state, err := host.GetPRState(context.Background(), &scm.PR{Number: "42"})
	if err != nil || state != scm.PRStateClosed {
		t.Fatalf("GetPRState() = %q, %v; the CI reconciler's read must stay unchanged", state, err)
	}
}
