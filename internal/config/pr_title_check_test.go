package config

import (
	"strings"
	"testing"
)

func TestPRTitleCheckIsTrustedOnlyEvenWithCommandsOptIn(t *testing.T) {
	t.Parallel()
	pushed, err := LoadRepoFromBytes([]byte("pr:\n  title_check: \"true\"\n  title_check_attempts: 5\n"))
	if err != nil {
		t.Fatal(err)
	}
	trusted, err := LoadRepoFromBytes([]byte("pr:\n  title_check: \"npx --no -- commitlint\"\n  title_check_attempts: 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, allow := range []bool{false, true} {
		got := Merge(DefaultGlobalConfig(), EffectiveRepoConfig(pushed, trusted, allow)).PR
		if got.TitleCheck != "npx --no -- commitlint" || got.TitleCheckAttempts != 1 {
			t.Fatalf("allow_repo_commands=%v: title check = %q/%d, want the trusted copy", allow, got.TitleCheck, got.TitleCheckAttempts)
		}
	}

	// A pushed branch can neither disable the trusted check nor add one.
	unset, err := LoadRepoFromBytes([]byte("pr:\n  base_branch: main\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, allow := range []bool{false, true} {
		if got := Merge(DefaultGlobalConfig(), EffectiveRepoConfig(unset, trusted, allow)).PR.TitleCheck; got != "npx --no -- commitlint" {
			t.Fatalf("allow_repo_commands=%v: pushed branch disabled the trusted check: %q", allow, got)
		}
		if got := Merge(DefaultGlobalConfig(), EffectiveRepoConfig(pushed, nil, allow)).PR.TitleCheck; got != "" {
			t.Fatalf("allow_repo_commands=%v: pushed-branch title_check took effect: %q", allow, got)
		}
		if got := Merge(DefaultGlobalConfig(), EffectiveRepoConfig(pushed, unset, allow)).PR.TitleCheck; got != "" {
			t.Fatalf("allow_repo_commands=%v: pushed-branch title_check took effect over a trusted copy without one: %q", allow, got)
		}
	}
}

func TestPRTitleCheckAttemptsDefaultAndBounds(t *testing.T) {
	t.Parallel()
	repo, err := LoadRepoFromBytes([]byte("pr:\n  title_check: commitlint\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := Merge(DefaultGlobalConfig(), repo).PR.TitleCheckAttempts; got != DefaultPRTitleCheckAttempts {
		t.Fatalf("default attempts = %d, want %d", got, DefaultPRTitleCheckAttempts)
	}
	zero, err := LoadRepoFromBytes([]byte("pr:\n  title_check: commitlint\n  title_check_attempts: 0\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := Merge(DefaultGlobalConfig(), zero).PR.TitleCheckAttempts; got != 0 {
		t.Fatalf("explicit zero attempts = %d", got)
	}
	for name, data := range map[string]string{
		"negative attempts":      "pr:\n  title_check: commitlint\n  title_check_attempts: -1\n",
		"too many attempts":      "pr:\n  title_check: commitlint\n  title_check_attempts: 6\n",
		"attempts without check": "pr:\n  title_check_attempts: 1\n",
		"whitespace check":       "pr:\n  title_check: \"   \"\n",
		"oversized check":        "pr:\n  title_check: " + strings.Repeat("x", maxPRTitleCheckBytes+1) + "\n",
	} {
		if _, err := LoadRepoFromBytes([]byte(data)); err == nil {
			t.Errorf("%s: invalid pr.title_check config loaded", name)
		}
	}
}
