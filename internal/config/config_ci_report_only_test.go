package config

import (
	"slices"
	"strings"
	"testing"
)

// Intent (issue #1794): ci.report_only_checks is opt-in and read only from the
// trusted default branch, so a pushed branch cannot exempt its own checks.
func TestEffectiveRepoConfig_CIReportOnlyChecksTrustedOnly(t *testing.T) {
	pushed := &RepoConfig{CI: CIRaw{ReportOnlyChecks: []string{"test"}}}
	trusted := &RepoConfig{CI: CIRaw{ReportOnlyChecks: []string{"preview-deploy"}}}

	for _, allowRepoCommands := range []bool{false, true} {
		got := EffectiveRepoConfig(pushed, trusted, allowRepoCommands).CI.ReportOnlyChecks
		if !slices.Equal(got, []string{"preview-deploy"}) {
			t.Fatalf("allow_repo_commands=%v: list = %v, want the trusted one", allowRepoCommands, got)
		}
	}
	if got := EffectiveRepoConfig(pushed, nil, false).CI.ReportOnlyChecks; len(got) != 0 {
		t.Fatalf("without a trusted copy the pushed list must be dropped, got %v", got)
	}
}

func TestMerge_CIReportOnlyChecks(t *testing.T) {
	repo, err := LoadRepoFromBytes([]byte("ci:\n  report_only_checks:\n    - \" preview-deploy \"\n    - \"\"\n    - Full suite\n"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got := Merge(&GlobalConfig{}, repo).CI.ReportOnlyChecks; !slices.Equal(got, []string{"preview-deploy", "Full suite"}) {
		t.Fatalf("list = %v, want trimmed names", got)
	}
	if got := Merge(&GlobalConfig{}, &RepoConfig{}).CI.ReportOnlyChecks; len(got) != 0 {
		t.Fatalf("list = %v, want off by default", got)
	}
}

func TestLoadGlobal_RejectsCIReportOnlyChecks(t *testing.T) {
	_, err := LoadGlobalFromBytes([]byte("ci:\n  report_only_checks: [preview-deploy]\n"))
	if err == nil || !strings.Contains(err.Error(), "repository-only") {
		t.Fatalf("err = %v, want a repository-only refusal", err)
	}
}
