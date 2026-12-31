package bitbucket

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/scm"
)

func TestGetBoundPRState(t *testing.T) {
	const held = "https://bitbucket.org/original/repo/pull-requests/42"
	for _, tc := range []struct {
		name, requestURL, responseURL, state string
		responseID                           int
		want                                 scm.PRState
		calls                                int
	}{
		{"held repository after move", held, held, "OPEN", 42, scm.PRStateOpen, 1},
		{"closed", held, held, "DECLINED", 42, scm.PRStateClosed, 1},
		{"merged", held, held, "MERGED", 42, scm.PRStateMerged, 1},
		{"wrong repository", held, "https://bitbucket.org/moved/repo/pull-requests/42", "DECLINED", 42, "", 1},
		{"wrong number", held, held, "DECLINED", 43, "", 1},
		{"wrong host", "https://other.example/original/repo/pull-requests/42", held, "DECLINED", 42, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.URL.Path != "/2.0/repositories/original/repo/pullrequests/42" {
					t.Errorf("queried another PR: %s", r.URL.Path)
				}
				fmt.Fprintf(w, `{"id":%d,"state":%q,"links":{"html":{"href":%q}}}`, tc.responseID, tc.state, tc.responseURL)
			}))
			defer srv.Close()
			h := NewHost(&Client{baseURL: srv.URL, httpClient: srv.Client()}, RepoRef{Workspace: "moved", RepoSlug: "repo"}, false)
			state, err := h.GetBoundPRState(context.Background(), &scm.PR{Number: "42", URL: tc.requestURL})
			if state != tc.want || (err != nil) != (tc.want == "") || calls != tc.calls {
				t.Fatalf("state=%q, err=%v, calls=%d; want %q and %d calls", state, err, calls, tc.want, tc.calls)
			}
		})
	}
}
