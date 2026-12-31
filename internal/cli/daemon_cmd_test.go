package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/types"
)

func TestParseSkipPushOptions(t *testing.T) {
	got, err := parseSkipPushOptions([]string{
		"ci.skip",
		"no-mistakes.skip=test,lint",
	})
	if err != nil {
		t.Fatalf("parseSkipPushOptions() error = %v", err)
	}
	want := []types.StepName{types.StepTest, types.StepLint}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseSkipPushOptions() = %v, want %v", got, want)
	}
}

func TestParseSkipValues(t *testing.T) {
	for _, tc := range []struct {
		name    string
		values  []string
		want    []types.StepName
		wantErr bool
	}{
		{name: "none"},
		{name: "blank", values: []string{""}},
		{name: "repeated", values: []string{"push", "pr", "ci"}, want: []types.StepName{types.StepPush, types.StepPR, types.StepCI}},
		{name: "mixed with duplicates", values: []string{"push, pr", "", "pr,ci"}, want: []types.StepName{types.StepPush, types.StepPR, types.StepCI}},
		{name: "unknown in an earlier value", values: []string{"deploy", "ci"}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseSkipValues(tc.values)
			if (err != nil) != tc.wantErr {
				t.Fatalf("parseSkipValues(%q) error = %v, want error %v", tc.values, err, tc.wantErr)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("parseSkipValues(%q) = %v, want %v", tc.values, got, tc.want)
			}
		})
	}
}

func TestParseSkipPushOptionsRejectsUnknownStep(t *testing.T) {
	_, err := parseSkipPushOptions([]string{"no-mistakes.skip=test,deploy"})
	if err == nil {
		t.Fatal("expected unknown step to fail")
	}
}

func TestNormalizeNotifyGatePathResolvesLegacyDotGate(t *testing.T) {
	bare := filepath.Join(t.TempDir(), "repo123.git")
	if err := os.MkdirAll(bare, 0o755); err != nil {
		t.Fatal(err)
	}
	oldDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(bare); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Chdir(oldDir); err != nil {
			t.Fatalf("restore cwd: %v", err)
		}
	}()
	t.Setenv("PWD", ".")

	got, err := normalizeNotifyGatePath(".")
	if err != nil {
		t.Fatalf("normalizeNotifyGatePath: %v", err)
	}
	if got == "." || !filepath.IsAbs(got) {
		t.Fatalf("normalizeNotifyGatePath(.) = %q, want absolute path", got)
	}
	want, err := filepath.EvalSymlinks(bare)
	if err != nil {
		want = bare
	}
	gotResolved, err := filepath.EvalSymlinks(got)
	if err != nil {
		gotResolved = got
	}
	if gotResolved != want {
		t.Fatalf("normalizeNotifyGatePath(.) = %q (resolved %q), want %q", got, gotResolved, want)
	}
}

func TestFormatSkipPushOptions(t *testing.T) {
	got := formatSkipPushOptions([]types.StepName{types.StepTest, types.StepLint})
	want := []string{"no-mistakes.skip=test,lint"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("formatSkipPushOptions() = %v, want %v", got, want)
	}
}

func TestIntentPushOptionRoundTrip(t *testing.T) {
	// Multi-line, comma- and colon-bearing intent must survive the
	// line-oriented push-option transport intact.
	intent := "add retry to the uploader\n\nwhy: flaky network, commas, colons: ok"
	opt := formatIntentPushOption(intent)
	if opt == "" {
		t.Fatal("formatIntentPushOption returned empty for a non-empty intent")
	}
	got, err := parseIntentPushOptions([]string{"no-mistakes.skip=test", opt})
	if err != nil {
		t.Fatalf("parseIntentPushOptions() error = %v", err)
	}
	if got != intent {
		t.Fatalf("round-trip mismatch:\n got %q\nwant %q", got, intent)
	}
}

func TestFormatIntentPushOptionEmpty(t *testing.T) {
	if got := formatIntentPushOption("   "); got != "" {
		t.Fatalf("formatIntentPushOption(blank) = %q, want empty", got)
	}
}

func TestParseIntentPushOptionsNone(t *testing.T) {
	got, err := parseIntentPushOptions([]string{"no-mistakes.skip=test", "ci.skip"})
	if err != nil {
		t.Fatalf("parseIntentPushOptions() error = %v", err)
	}
	if got != "" {
		t.Fatalf("parseIntentPushOptions(no intent) = %q, want empty", got)
	}
}

func TestProofAndPRBaseBranchPushOptionsRoundTrip(t *testing.T) {
	nonce := "request-7f3"
	generation := "generation-7"
	nonceOpt := formatLaunchNoncePushOption(nonce)
	generationOpt := formatValidationGenerationPushOption(generation)
	baseBranchOpt := formatPRBaseBranchPushOption("epic/feature")
	gotNonce, err := parseLaunchNoncePushOptions([]string{nonceOpt, baseBranchOpt})
	if err != nil {
		t.Fatal(err)
	}
	gotGeneration, err := parseValidationGenerationPushOptions([]string{generationOpt, baseBranchOpt})
	if err != nil {
		t.Fatal(err)
	}
	gotBaseBranch, err := parsePRBaseBranchPushOptions([]string{nonceOpt, generationOpt, baseBranchOpt})
	if err != nil {
		t.Fatal(err)
	}
	if gotNonce != nonce || gotGeneration != generation || gotBaseBranch != "epic/feature" {
		t.Fatalf("push options = nonce %q generation %q base branch %q", gotNonce, gotGeneration, gotBaseBranch)
	}
	if _, err := parseValidationGenerationPushOptions([]string{generationOpt, formatValidationGenerationPushOption("generation-8")}); err == nil {
		t.Fatal("conflicting validation generations were accepted")
	}
}

func TestReconciledPreviousHeadPushOptionRoundTrip(t *testing.T) {
	head := "1234567890abcdef1234567890abcdef12345678"
	opt := formatReconciledPreviousHeadPushOption(head)
	if opt == "" {
		t.Fatal("reconciled previous head produced no push option")
	}
	got, err := parseReconciledPreviousHeadPushOptions([]string{"no-mistakes.skip=review", opt})
	if err != nil {
		t.Fatal(err)
	}
	if got != head {
		t.Fatalf("parsed previous head = %q, want %q", got, head)
	}
	if formatReconciledPreviousHeadPushOption("   ") != "" {
		t.Fatal("an empty previous head produced a push option")
	}
	if got, err := parseReconciledPreviousHeadPushOptions(nil); err != nil || got != "" {
		t.Fatalf("absent option = %q, %v", got, err)
	}
	if _, err := parseReconciledPreviousHeadPushOptions([]string{"no-mistakes.reconciled-previous-head=refs/heads/main"}); err == nil {
		t.Fatal("a non-SHA previous head claim was accepted")
	}
}

func TestClosingIssueRefsPushOptionsRoundTrip(t *testing.T) {
	options := formatClosingIssueRefsPushOptions([]string{"42", "owner/repo#9"})
	got, err := parseClosingIssueRefsPushOptions(append([]string{"ci.skip"}, options...))
	if err != nil {
		t.Fatalf("parseClosingIssueRefsPushOptions() error = %v", err)
	}
	if refs := strings.Join(got, ","); refs != "42,owner/repo#9" {
		t.Fatalf("parseClosingIssueRefsPushOptions() = %q, want both references", refs)
	}
}

func TestParseClosingIssueRefsPushOptionsRejectsInvalidValue(t *testing.T) {
	_, err := parseClosingIssueRefsPushOptions([]string{"no-mistakes.closes=42 Fixes #99"})
	if err == nil {
		t.Fatal("expected invalid closing issue references push option to fail")
	}
}
