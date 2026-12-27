package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/types"
	"github.com/spf13/cobra"
)

func TestMentionedIssues(t *testing.T) {
	for _, tc := range []struct {
		branch, intent string
		want           []string
	}{
		{"fix-135", "", []string{"135"}},
		{"fix/135", "", []string{"135"}},
		{"feature/issue-135-title", "", []string{"135"}},
		{"135-title-from-the-forge", "", []string{"135"}},
		{"user/135-title", "", []string{"135"}},
		{"bugfix/135", "", []string{"135"}},
		{"bugfix-135", "", []string{"135"}},
		{"hotfix-135", "", []string{"135"}},
		{"hotfix/135-title", "", []string{"135"}},
		{"feature/135", "", []string{"135"}},
		{"feature/plain", "Fix #135", []string{"135"}},
		{"feature/plain", "(#135), then issue 136.", []string{"135", "136"}},
		{"feature/plain", "Fixes acme/widget#135", []string{"acme/widget#135"}},
		{"feature/plain", "see https://github.com/acme/widget/issues/135", []string{"acme/widget#135"}},
		{"feature/plain", "see https://gitlab.com/group/sub/app/-/issues/7", []string{"group/sub/app#7"}},
		// The branch repeats what the intent already named.
		{"fix-135", "Fixes acme/widget#135", []string{"acme/widget#135"}},
		// The intent names one issue in two ways.
		{"feature/plain", "Fix #135 (https://github.com/acme/widget/issues/135)", []string{"acme/widget#135"}},
		{"feature/plain", "acme/widget#135 and #135", []string{"acme/widget#135"}},
		{"feature/plain", "#135, also acme/widget#135", []string{"acme/widget#135"}},
		{"feature/plain", "Acme/Widget#135 and acme/widget#135", []string{"Acme/Widget#135"}},
		{"feature/plain", "acme/widget#135 and acme/other#135", []string{"acme/widget#135", "acme/other#135"}},
		// A pull request number does not hide the issue beside it.
		{"feature/plain", "After PR #12, #135 is still open", []string{"135"}},
		{"feature/plain", "PRs #12 and #13 left issue #135", []string{"135"}},
		{"feature/plain", "Fixes projects/app#135", []string{"projects/app#135"}},

		{"release-2026", "", nil},
		{"upgrade-go-1.25", "", nil},
		{"2026-12-27-notes", "", nil},
		{"fix/2026-12-27-notes", "", nil},
		{"feature/2026-12-27", "", nil},
		{"feature/plain", "Follow up to PR #12", nil},
		{"feature/plain", "PR #12", nil},
		{"feature/plain", "PR (#12)", nil},
		{"feature/plain", "PRs #12 and #13", nil},
		{"feature/plain", "pull requests #12, #13, and acme/widget#14", nil},
		{"feature/plain", "Escape &#39; and colour #000000", nil},
		{"feature/plain", "Support 135 users", nil},
		{"feature/plain", "https://github.com/acme/widget/pull/12", nil},
	} {
		if got := mentionedIssues(tc.branch, tc.intent); !slices.Equal(got, tc.want) {
			t.Errorf("mentionedIssues(%q, %q) = %q, want %q", tc.branch, tc.intent, got, tc.want)
		}
	}
}

const warnMissingClosesConfig = "repository_overrides:\n  https://github.com/acme/widget:\n    pr:\n      warn_missing_closes: true\n"

func TestWarnMissingClosesIsOptInPerRepository(t *testing.T) {
	optedIn, err := config.LoadGlobalFromBytes([]byte(warnMissingClosesConfig))
	if err != nil {
		t.Fatal(err)
	}
	otherForges, err := config.LoadGlobalFromBytes([]byte(`
provider_plugins:
  internal:
    command: internal-axi
    hosts: [gitlab.internal.example]
repository_overrides:
  https://gitlab.com/acme/widget: {pr: {warn_missing_closes: true}}
  https://bitbucket.org/acme/widget: {pr: {warn_missing_closes: true}}
  https://codeberg.org/acme/widget: {pr: {warn_missing_closes: true}}
  https://gitlab.internal.example/acme/widget: {pr: {warn_missing_closes: true}}
`))
	if err != nil {
		t.Fatal(err)
	}
	const remote = "git@github.com:acme/widget.git"
	for _, tc := range []struct {
		name, remote, branch, body string
		global                     *config.GlobalConfig
		want                       bool
	}{
		{"opted in", remote, "fix-135", "", optedIn, true},
		{"default off", remote, "fix-135", "", config.DefaultGlobalConfig(), false},
		{"unreadable config", remote, "fix-135", "", nil, false},
		{"another repository", "git@github.com:acme/other.git", "fix-135", "", optedIn, false},
		{"no issue mentioned", remote, "feature/plain", "", optedIn, false},
		{"description names the issue", remote, "fix-135", "Closes #135", optedIn, false},
		{"description names another issue", remote, "fix-135", "Closes #136", optedIn, true},
		{"GitLab", "https://gitlab.com/acme/widget.git", "fix-135", "", otherForges, true},
		{"Bitbucket has no --closes", "https://bitbucket.org/acme/widget.git", "fix-135", "", otherForges, false},
		{"Forgejo has no --closes", "https://codeberg.org/acme/widget.git", "fix-135", "", otherForges, false},
		{"plugin host has no --closes", "https://gitlab.internal.example/acme/widget.git", "fix-135", "", otherForges, false},
	} {
		var out bytes.Buffer
		warnMissingCloses(context.Background(), &out, tc.global, &db.Repo{UpstreamURL: tc.remote}, tc.branch, "goal", tc.body)
		if got := strings.Contains(out.String(), "issue 135,"); got != tc.want || (!tc.want && out.Len() != 0) {
			t.Errorf("%s: warned = %v, want %v, output %q", tc.name, got, tc.want, out.String())
		}
	}
}

// The warning goes to stderr, so the structured stdout document is unchanged,
// and a run that names the issue or skips the PR step never sees it.
func TestAxiRunWarnsAboutMissingCloses(t *testing.T) {
	for _, tc := range []struct {
		name   string
		closes string
		skip   []types.StepName
		want   bool
	}{
		{name: "missing", want: true},
		{name: "passed", closes: "135"},
		{name: "pr skipped", skip: []types.StepName{types.StepPR}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			olderDaemonFixture(t, nil, func(srv *ipc.Server) {
				srv.Handle(ipc.MethodUpdateRunClosingIssueRefs, func(context.Context, json.RawMessage) (interface{}, error) {
					return &ipc.UpdateRunClosingIssueRefsResult{OK: true}, nil
				})
			})
			writeGlobalConfig(t, warnMissingClosesConfig)
			var out, errOut bytes.Buffer
			cmd := &cobra.Command{}
			cmd.SetContext(context.Background())
			cmd.SetOut(&out)
			cmd.SetErr(&errOut)
			cmd.Flags().StringArray("closes", nil, "")
			if tc.closes != "" {
				if err := cmd.Flags().Set("closes", tc.closes); err != nil {
					t.Fatal(err)
				}
			}
			// The fixture has no gate, so the run fails at the push that follows.
			_ = runAxiRunWithLaunchProof(cmd, false, tc.skip, "Fix #135", "", false, "", "", defaultAxiWait)
			if got := strings.Contains(errOut.String(), "mentions issue 135"); got != tc.want {
				t.Fatalf("warned = %v, want %v\nstderr: %s\nstdout: %s", got, tc.want, errOut.String(), out.String())
			}
			if strings.Contains(out.String(), "mentions issue") {
				t.Fatalf("warning reached stdout: %s", out.String())
			}
		})
	}
}
