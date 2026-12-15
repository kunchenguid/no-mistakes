package citest

import (
	"context"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/pipeline/steps"
	"github.com/kunchenguid/no-mistakes/internal/pipeline/steps/internal/stepstest"
)

// TestCIStep_ObserveParkedGatePR covers the read the executor makes for a gate
// parked at a step other than CI (issue #1914) on both forges whose adapters
// declare no merged proof: the merged head is the PR's live head, so a merge
// counts as the run's own only when that head is the run's head.
func TestCIStep_ObserveParkedGatePR(t *testing.T) {
	t.Parallel()
	const otherHead = "0123456789abcdef0123456789abcdef01234567"
	cases := []struct {
		name     string
		provider string
		state    string
		prHead   func(runHead string) string
		want     pipeline.ParkedPRObservation
		wantErr  bool
	}{
		{name: "github merged at the run head", provider: "github", state: "MERGED", prHead: func(h string) string { return h }, want: pipeline.ParkedPRObservation{State: pipeline.ParkedPRMerged, MergedAtRunHead: true}},
		{name: "github merged at another head", provider: "github", state: "MERGED", prHead: func(string) string { return otherHead }, want: pipeline.ParkedPRObservation{State: pipeline.ParkedPRMerged}},
		{name: "github closed", provider: "github", state: "CLOSED", want: pipeline.ParkedPRObservation{State: pipeline.ParkedPRClosed}},
		{name: "github open", provider: "github", state: "OPEN", want: pipeline.ParkedPRObservation{State: pipeline.ParkedPROpen}},
		{name: "gitlab merged at the run head", provider: "gitlab", state: "merged", prHead: func(h string) string { return h }, want: pipeline.ParkedPRObservation{State: pipeline.ParkedPRMerged, MergedAtRunHead: true}},
		{name: "gitlab merged at another head", provider: "gitlab", state: "merged", prHead: func(string) string { return otherHead }, want: pipeline.ParkedPRObservation{State: pipeline.ParkedPRMerged}},
		{name: "gitlab merged with no readable head", provider: "gitlab", state: "merged", prHead: func(string) string { return "" }, wantErr: true},
		{name: "gitlab closed", provider: "gitlab", state: "closed", want: pipeline.ParkedPRObservation{State: pipeline.ParkedPRClosed}},
		{name: "gitlab open", provider: "gitlab", state: "opened", want: pipeline.ParkedPRObservation{State: pipeline.ParkedPROpen}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, baseSHA, headSHA := stepstest.SetupGitRepo(t)
			prHead := headSHA
			if tc.prHead != nil {
				prHead = tc.prHead(headSHA)
			}
			sctx := stepstest.NewTestContext(t, &stepstest.MockAgent{AgentName: "test"}, dir, baseSHA, headSHA, config.Commands{})
			var prURL string
			switch tc.provider {
			case "github":
				sctx.Env = withEnvValue(stepstest.FakeCIGH(t, tc.state, "[]"), "FAKE_CLI_PR_HEAD_SHA", prHead)
				prURL = "https://github.com/test/repo/pull/42"
			case "gitlab":
				sctx.Env = stepstest.FakeCIGlab(t, tc.state, "[]", prHead)
				sctx.Repo.UpstreamURL = "https://gitlab.com/test/repo.git"
				prURL = "https://gitlab.com/test/repo/-/merge_requests/42"
			}
			sctx.Run.PRURL = &prURL
			sctx.Ctx = context.Background()

			got, err := (&steps.CIStep{}).ObserveParkedGatePR(sctx)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ObserveParkedGatePR() = %+v, want an error that keeps the gate parked", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ObserveParkedGatePR() error = %v", err)
			}
			if got != tc.want {
				t.Fatalf("ObserveParkedGatePR() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func withEnvValue(env []string, key, value string) []string {
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if len(entry) <= len(key) || entry[:len(key)+1] != key+"=" {
			out = append(out, entry)
		}
	}
	return append(out, key+"="+value)
}
