package citest

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/forgecontext"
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
		{"gitlab", "locked", ""},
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
			if tc.want == "" {
				// GitLab's transient locked state is not terminal for the
				// observer, although the CI gate's read maps it to closed.
				if err == nil || err.Error() != "read PR state: unresolved PR state" {
					t.Fatalf("ObserveParkedGatePR() = %q, %v; want unresolved", got, err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("ObserveParkedGatePR() = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

// TestCIStep_ObserveParkedGatePRErrorNamesOnlyTheOperation: the provider's own
// error text never leaves the observer.
func TestCIStep_ObserveParkedGatePRErrorNamesOnlyTheOperation(t *testing.T) {
	t.Parallel()
	dir, baseSHA, headSHA := stepstest.SetupGitRepo(t)
	sctx := stepstest.NewTestContext(t, &stepstest.MockAgent{AgentName: "test"}, dir, baseSHA, headSHA, config.Commands{})
	sctx.Env = stepstest.FakeCIGlabMRReadFails(t, "opened", "[]", headSHA)
	sctx.Repo.UpstreamURL = "https://gitlab.com/test/repo.git"
	prURL := "https://gitlab.com/test/repo/-/merge_requests/42"
	sctx.Run.PRURL = &prURL
	sctx.Ctx = context.Background()

	_, err := (&steps.CIStep{}).ObserveParkedGatePR(sctx)
	if err == nil || err.Error() != "read PR state: provider error" {
		t.Fatalf("ObserveParkedGatePR() error = %v, want only the operation and class", err)
	}
	if strings.Contains(err.Error(), "merge request read failed") {
		t.Fatalf("provider text leaked: %v", err)
	}
}

// TestCIStep_ObserveParkedGatePRIsBoundToTheHeldPR: the registered upstream
// changed while the run was parked, and the new repository has a closed PR with
// the same number. That PR must never end this run.
func TestCIStep_ObserveParkedGatePRIsBoundToTheHeldPR(t *testing.T) {
	t.Parallel()
	dir, baseSHA, headSHA := stepstest.SetupGitRepo(t)
	sctx := stepstest.NewTestContext(t, &stepstest.MockAgent{AgentName: "test"}, dir, baseSHA, headSHA, config.Commands{})
	sctx.Env = append(stepstest.FakeCIGH(t, "OPEN", "[]"), "FAKE_CLI_OTHER_REPO_STATE=CLOSED")
	sctx.Repo.UpstreamURL = "https://github.com/moved/repo"
	prURL := "https://github.com/test/repo/pull/42"
	sctx.Run.PRURL = &prURL
	sctx.Ctx = context.Background()

	state, err := (&steps.CIStep{}).ObserveParkedGatePR(sctx)
	if err != nil || state != scm.PRStateOpen {
		t.Fatalf("ObserveParkedGatePR() = %q, %v; want the held PR's own state OPEN", state, err)
	}
}

func TestCIStep_ObserveParkedGatePRRespectsProfileScope(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		profile, host string
		allow         bool
	}{
		{"github.com/test", "github.com", true},
		{"github.com/TEST", "github.com", true},
		{"github.com/moved", "github.com", false},
		{"github.com", "github.com", true},
		{"github-alias/test", "github.com", true},
		{"github.com/test", "other.example", false},
	} {
		t.Run(tc.profile+"/"+tc.host, func(t *testing.T) {
			t.Parallel()
			dir, baseSHA, headSHA := stepstest.SetupGitRepo(t)
			sctx := stepstest.NewTestContext(t, &stepstest.MockAgent{AgentName: "test"}, dir, baseSHA, headSHA, config.Commands{})
			sctx.Env = stepstest.FakeCIGH(t, "CLOSED", "[]")
			logPath := filepath.Join(t.TempDir(), "provider-commands")
			sctx.Env = append(sctx.Env, "FAKE_CLI_LOG="+logPath)
			sctx.Repo.UpstreamURL = "https://github.com/moved/repo"
			prURL := "https://github.com/test/repo/pull/42"
			sctx.Run.PRURL = &prURL
			sctx.Ctx = context.Background()
			sctx.ForgeContext = &forgecontext.Context{Provider: scm.ProviderGitHub, ProfileHost: tc.profile, Host: tc.host}
			state, err := (&steps.CIStep{}).ObserveParkedGatePR(sctx)
			if tc.allow {
				if err != nil || state != scm.PRStateClosed {
					t.Fatalf("allowed held read: state=%q err=%v", state, err)
				}
			} else if err == nil || state != "" || !strings.HasPrefix(err.Error(), "bind PR URL to forge profile:") {
				t.Fatalf("out-of-scope read: state=%q err=%v", state, err)
			} else if data, readErr := os.ReadFile(logPath); !os.IsNotExist(readErr) {
				t.Fatalf("out-of-scope profile launched a provider command: %s (%v)", data, readErr)
			}
		})
	}
}

func TestCIStep_ObserveParkedGatePRForkProfileCanReadOnlyRegisteredParent(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		parent, held string
		allow        bool
	}{
		{"https://github.com/test/repo.git", "https://github.com/test/repo/pull/42", true},
		{"https://github.com/test/another.git", "https://github.com/test/repo/pull/42", false},
		{"https://other.example/test/repo.git", "https://github.com/test/repo/pull/42", false},
	} {
		t.Run(tc.parent, func(t *testing.T) {
			t.Parallel()
			dir, baseSHA, headSHA := stepstest.SetupGitRepo(t)
			sctx := stepstest.NewTestContext(t, &stepstest.MockAgent{AgentName: "test"}, dir, baseSHA, headSHA, config.Commands{})
			sctx.Env = stepstest.FakeCIGH(t, "CLOSED", "[]")
			logPath := filepath.Join(t.TempDir(), "provider-commands")
			sctx.Env = append(sctx.Env, "FAKE_CLI_LOG="+logPath)
			sctx.Repo.UpstreamURL, sctx.Repo.ForkURL = tc.parent, "https://github.com/fork-owner/repo.git"
			sctx.Run.PRURL = &tc.held
			sctx.ForgeContext = &forgecontext.Context{Provider: scm.ProviderGitHub, ProfileHost: "github.com/fork-owner", Host: "github.com"}
			state, err := (&steps.CIStep{}).ObserveParkedGatePR(sctx)
			if tc.allow {
				if err != nil || state != scm.PRStateClosed {
					t.Fatalf("registered parent read: state=%q err=%v", state, err)
				}
			} else {
				if err == nil || state != "" {
					t.Fatalf("unrelated parent read: state=%q err=%v", state, err)
				}
				if data, readErr := os.ReadFile(logPath); !os.IsNotExist(readErr) {
					t.Fatalf("unrelated parent launched provider command: %s (%v)", data, readErr)
				}
			}
		})
	}
}
