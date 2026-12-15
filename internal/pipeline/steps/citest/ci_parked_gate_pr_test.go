package citest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/pipeline/steps"
	"github.com/kunchenguid/no-mistakes/internal/pipeline/steps/internal/stepstest"
	"github.com/kunchenguid/no-mistakes/internal/scm"
	"github.com/kunchenguid/no-mistakes/internal/scm/plugin"
	"github.com/kunchenguid/no-mistakes/internal/scm/plugin/fakeplugin"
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
		{name: "github merged at the run head", provider: "github", state: "MERGED", prHead: func(h string) string { return h }, want: pipeline.ParkedPRObservation{State: scm.PRStateMerged, MergedAtRunHead: true}},
		{name: "github merged at another head", provider: "github", state: "MERGED", prHead: func(string) string { return otherHead }, want: pipeline.ParkedPRObservation{State: scm.PRStateMerged}},
		{name: "github closed", provider: "github", state: "CLOSED", want: pipeline.ParkedPRObservation{State: scm.PRStateClosed}},
		{name: "github open", provider: "github", state: "OPEN", want: pipeline.ParkedPRObservation{State: scm.PRStateOpen}},
		{name: "gitlab merged at the run head", provider: "gitlab", state: "merged", prHead: func(h string) string { return h }, want: pipeline.ParkedPRObservation{State: scm.PRStateMerged, MergedAtRunHead: true}},
		{name: "gitlab merged at another head", provider: "gitlab", state: "merged", prHead: func(string) string { return otherHead }, want: pipeline.ParkedPRObservation{State: scm.PRStateMerged}},
		{name: "gitlab merged with no readable head", provider: "gitlab", state: "merged", prHead: func(string) string { return "" }, wantErr: true},
		{name: "gitlab closed", provider: "gitlab", state: "closed", want: pipeline.ParkedPRObservation{State: scm.PRStateClosed}},
		{name: "gitlab open", provider: "gitlab", state: "opened", want: pipeline.ParkedPRObservation{State: scm.PRStateOpen}},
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

func TestCIStep_ParkedPRPluginContractFailuresAreFatal(t *testing.T) {
	t.Parallel()
	for _, state := range []fakeplugin.State{
		{ProtocolVersion: 2},
		{PRs: []fakeplugin.PR{{Number: "7", URL: "https://git.example.com/team/repo/pull/7", State: "open"}}},
	} {
		sctx, _ := pluginCIContext(t, state)
		if _, err := (&steps.CIStep{}).ObserveParkedGatePR(sctx); !errors.Is(err, pipeline.ErrFatalGateReconciliation) || !errors.Is(err, plugin.ErrProtocol) {
			t.Fatalf("parked plugin read = %v, want fatal protocol failure", err)
		}
		if resolved, err := (&steps.CIStep{}).ReconcileApprovalGate(sctx); resolved || !errors.Is(err, plugin.ErrProtocol) || errors.Is(err, pipeline.ErrFatalGateReconciliation) {
			t.Fatalf("existing CI reconciliation changed its error policy: resolved=%v, error=%v", resolved, err)
		}
	}
}

func TestCIStep_ParkedPRPluginMergeProof(t *testing.T) {
	t.Parallel()
	for _, mismatch := range []bool{false, true} {
		sctx, _ := pluginCIContext(t, fakeplugin.State{PRs: []fakeplugin.PR{{Number: "7", URL: pluginPRURL, State: "merged"}}})
		if mismatch {
			sctx.Run.HeadSHA = "another-head"
		}
		observation, err := (&steps.CIStep{}).ObserveParkedGatePR(sctx)
		if mismatch {
			if !errors.Is(err, scm.ErrHeadChanged) || errors.Is(err, pipeline.ErrFatalGateReconciliation) || observation.State != "" {
				t.Fatalf("unproven merge mismatch = %+v, %v; want a preserving read error", observation, err)
			}
			continue
		}
		if err != nil || observation.State != scm.PRStateMerged || observation.MergedAtRunHead == mismatch {
			t.Fatalf("merge proof mismatch=%v: %+v, %v", mismatch, observation, err)
		}
	}
}

func TestCIStep_ParkedPRRefusesAnotherRepository(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		remote string
		prURL  string
	}{
		{name: "github repository changed", remote: "https://github.com/other/repo.git", prURL: "https://github.com/test/repo/pull/42"},
		{name: "github host changed", remote: "https://github.com/test/repo.git", prURL: "https://other.example/test/repo/pull/42"},
		{name: "gitlab repository changed", remote: "https://gitlab.com/group/other.git", prURL: "https://gitlab.com/group/test/-/merge_requests/42"},
		{name: "gitlab host changed", remote: "https://gitlab.com/group/test.git", prURL: "https://other.example/group/test/-/merge_requests/42"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, base, head := stepstest.SetupGitRepo(t)
			sctx := stepstest.NewTestContext(t, &stepstest.MockAgent{AgentName: "test"}, dir, base, head, config.Commands{})
			sctx.Repo.UpstreamURL = tc.remote
			sctx.Run.PRURL = &tc.prURL
			if strings.Contains(tc.name, "gitlab") {
				sctx.Env = stepstest.FakeCIGlab(t, "closed", "[]", head)
			} else {
				sctx.Env = stepstest.FakeCIGH(t, "CLOSED", "[]")
			}
			observation, err := (&steps.CIStep{}).ObserveParkedGatePR(sctx)
			if err == nil || errors.Is(err, pipeline.ErrFatalGateReconciliation) || observation.State != "" {
				t.Fatalf("unrelated PR settled the gate: %+v, %v", observation, err)
			}
		})
	}
}
