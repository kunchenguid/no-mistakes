package citest

import (
	"context"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/pipeline/steps"
	"github.com/kunchenguid/no-mistakes/internal/pipeline/steps/internal/stepstest"
	"github.com/kunchenguid/no-mistakes/internal/scm"
)

// TestCIStep_ObserveParkedGatePR covers the PR read the executor makes for a
// gate parked at a step other than CI (issue #1914) on GitHub and GitLab.
func TestCIStep_ObserveParkedGatePR(t *testing.T) {
	t.Parallel()
	cases := []struct {
		provider, state string
		want            scm.PRState
	}{
		{"github", "OPEN", scm.PRStateOpen},
		{"github", "MERGED", scm.PRStateMerged},
		{"github", "CLOSED", scm.PRStateClosed},
		{"gitlab", "opened", scm.PRStateOpen},
		{"gitlab", "merged", scm.PRStateMerged},
		{"gitlab", "closed", scm.PRStateClosed},
	}
	for _, tc := range cases {
		t.Run(tc.provider+"/"+tc.state, func(t *testing.T) {
			t.Parallel()
			dir, baseSHA, headSHA := stepstest.SetupGitRepo(t)
			sctx := stepstest.NewTestContext(t, &stepstest.MockAgent{AgentName: "test"}, dir, baseSHA, headSHA, config.Commands{})
			prURL := "https://github.com/test/repo/pull/42"
			if tc.provider == "gitlab" {
				sctx.Env = stepstest.FakeCIGlab(t, tc.state, "[]", headSHA)
				sctx.Repo.UpstreamURL = "https://gitlab.com/test/repo.git"
				prURL = "https://gitlab.com/test/repo/-/merge_requests/42"
			} else {
				sctx.Env = stepstest.FakeCIGH(t, tc.state, "[]")
			}
			sctx.Run.PRURL = &prURL
			sctx.Ctx = context.Background()

			got, err := (&steps.CIStep{}).ObserveParkedGatePR(sctx)
			if err != nil || got != tc.want {
				t.Fatalf("ObserveParkedGatePR() = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}
