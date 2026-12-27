package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/types"
	"github.com/spf13/cobra"
)

// Every case opens its pull request on acme/widget, so a bare number and
// acme/widget#N are one issue and the same number elsewhere is another.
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
		{"feature/plain", "Fixes acme/widget#135", []string{"135"}},
		{"feature/plain", "see https://github.com/acme/widget/issues/135", []string{"135"}},
		{"feature/plain", "see https://gitlab.com/group/sub/app/-/issues/7", []string{"group/sub/app#7"}},
		// The branch repeats what the intent already named.
		{"fix-135", "Fixes acme/widget#135", []string{"135"}},
		// The branch number is not the other project's issue.
		{"fix-135", "Fixes other/project#135", []string{"other/project#135", "135"}},
		// The intent names one issue in two ways.
		{"feature/plain", "Fix #135 (https://github.com/acme/widget/issues/135)", []string{"135"}},
		{"feature/plain", "acme/widget#135 and #135", []string{"135"}},
		{"feature/plain", "#135, also acme/widget#135", []string{"135"}},
		{"feature/plain", "Acme/Widget#135 and acme/widget#135", []string{"135"}},
		{"feature/plain", "Other/Project#135 and other/project#135", []string{"Other/Project#135"}},
		{"feature/plain", "Fix #135, unlike other/project#135", []string{"135", "other/project#135"}},
		{"feature/plain", "Fix #135, unlike https://github.com/other/project/issues/135", []string{"other/project#135", "135"}},
		{"feature/plain", "acme/widget#135 and acme/other#135", []string{"135", "acme/other#135"}},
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
		if got := mentionedIssues(tc.branch, tc.intent, "acme/widget"); !slices.Equal(got, tc.want) {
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
		{"description names the issue in full", remote, "fix-135", "Closes Acme/Widget#135", optedIn, false},
		{"description links the issue", remote, "fix-135", "See https://github.com/acme/widget/issues/135", optedIn, false},
		{"description names the number in another project", remote, "fix-135", "Closes other/project#135", optedIn, true},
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

// A number alone does not identify an issue: the description covers one the
// intent names only when both mean the same repository.
func TestWarnMissingClosesComparesFullReferences(t *testing.T) {
	global, err := config.LoadGlobalFromBytes([]byte(warnMissingClosesConfig +
		"  https://gitlab.com/group/sub/app:\n    pr:\n      warn_missing_closes: true\n"))
	if err != nil {
		t.Fatal(err)
	}
	const github, gitlab = "git@github.com:acme/widget.git", "git@gitlab.com:group/sub/app.git"
	for _, tc := range []struct {
		remote, intent, body string
		want                 string // the issue warned about, empty for none
	}{
		{github, "Fix acme/widget#135", "Closes other/project#135", "135"},
		{github, "Fix acme/widget#135", "Closes #135", ""},
		{github, "Fix #135", "Closes ACME/widget#135", ""},
		{github, "Fix other/project#135", "Closes #135", "other/project#135"},
		{github, "Fix other/project#135", "Closes acme/widget#135", "other/project#135"},
		{github, "Fix other/project#135", "Closes Other/Project#135", ""},
		{gitlab, "Fix group/sub/app#7", "Closes #7", ""},
		{gitlab, "Fix #7", "Closes https://gitlab.com/group/sub/app/-/issues/7", ""},
		{gitlab, "Fix #7", "Closes group/app#7", "7"},
	} {
		var out bytes.Buffer
		warnMissingCloses(context.Background(), &out, global, &db.Repo{UpstreamURL: tc.remote}, "feature/plain", tc.intent, tc.body)
		warned := strings.Contains(out.String(), "mentions issue "+tc.want+",")
		if tc.want == "" {
			warned = out.Len() == 0
		}
		if !warned {
			t.Errorf("%s: intent %q, description %q: want warning about %q, output %q", tc.remote, tc.intent, tc.body, tc.want, out.String())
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

// The daemon applies the repository_overrides entry of the remote selected by
// --base-remote, so the warning and the omit-intent probe must read that entry
// and not the one for origin (acme/widget in the fixture). An issue of the
// selected repository is then the one a bare number names.
func TestAxiRunBaseRemoteSelectsTheRepositoryOverride(t *testing.T) {
	const (
		tooOld   = "too old to honor --no-publish-intent"
		override = "repository_overrides:\n" +
			"  https://github.com/acme/widget:\n    %s\n" +
			"  https://github.com/parent/widget:\n    %s\n"
		warn     = "pr: {warn_missing_closes: true}"
		withhold = "intent: {publish_intent: false}"
		neither  = "pr: {update_text: keep}"
	)
	for _, tc := range []struct {
		name, origin, selected, baseRemote string
		capable                            bool
		wantRefused                        bool
		wantWarn, wantOut                  string
	}{
		{name: "warning set for the selected remote", origin: neither, selected: warn, baseRemote: "custom", wantWarn: "135"},
		{name: "warning set for origin only", origin: warn, selected: neither, baseRemote: "custom"},
		{name: "no base remote reads origin", origin: warn, selected: neither, wantWarn: "parent/widget#135"},
		{name: "no base remote ignores the other entry", origin: neither, selected: warn},
		{name: "intent withheld for the selected remote", origin: neither, selected: withhold, baseRemote: "custom", wantRefused: true},
		{name: "intent withheld for origin only", origin: withhold, selected: neither, baseRemote: "custom"},
		{name: "unknown remote may omit", origin: warn, selected: warn, baseRemote: "missing", wantRefused: true},
		{name: "unknown remote keeps its own error", origin: warn, selected: warn, baseRemote: "missing", capable: true, wantOut: "is not configured"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var probe func() (interface{}, error)
			if tc.capable {
				probe = func() (interface{}, error) { return &ipc.ProbeOmitIntentResult{OK: true}, nil }
			}
			olderDaemonFixture(t, probe, func(srv *ipc.Server) {
				srv.Handle(ipc.MethodProbeBaseRemote, func(context.Context, json.RawMessage) (interface{}, error) {
					return &ipc.ProbeTranscriptHomesResult{OK: true}, nil
				})
			})
			custom := t.TempDir()
			cliGit(t, custom, "init", "--bare", "-b", "main")
			const customURL = "https://github.com/parent/widget.git"
			cliGit(t, ".", "remote", "add", "custom", customURL)
			cliGit(t, ".", "config", "url."+custom+".insteadOf", customURL)
			cliGit(t, ".", "push", "custom", "main")
			writeGlobalConfig(t, fmt.Sprintf(override, tc.origin, tc.selected))

			var out, errOut bytes.Buffer
			cmd := &cobra.Command{}
			cmd.SetContext(context.Background())
			cmd.SetOut(&out)
			cmd.SetErr(&errOut)
			cmd.Flags().String("base-remote", "", "")
			if tc.baseRemote != "" {
				if err := cmd.Flags().Set("base-remote", tc.baseRemote); err != nil {
					t.Fatal(err)
				}
			}
			// The fixture has no gate, so an accepted run fails at the push.
			_ = runAxiRunWithLaunchProof(cmd, false, nil, "Fix parent/widget#135", "", false, "", "", defaultAxiWait)
			if got := strings.Contains(errOut.String(), "mentions issue "+tc.wantWarn+","); got != (tc.wantWarn != "") || (!got && strings.Contains(errOut.String(), "mentions issue")) {
				t.Errorf("want warning about %q\nstderr: %s\nstdout: %s", tc.wantWarn, errOut.String(), out.String())
			}
			if got := strings.Contains(out.String(), tooOld); got != tc.wantRefused {
				t.Errorf("refused = %v, want %v\nstdout: %s", got, tc.wantRefused, out.String())
			}
			if !strings.Contains(out.String(), tc.wantOut) {
				t.Errorf("stdout lacks %q: %s", tc.wantOut, out.String())
			}
		})
	}
}
