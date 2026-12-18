package config

import (
	"strings"

	"gopkg.in/yaml.v3"
	"testing"
)

func TestCopilotReviewRequestsConfiguration(t *testing.T) {
	loadRepo := func(value string) *RepoConfig {
		t.Helper()
		repo, err := LoadRepoFromBytes([]byte("ci:\n  copilot_review_requests: " + value + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		return repo
	}
	if got := Merge(DefaultGlobalConfig(), &RepoConfig{}).CI.CopilotReviewRequests; got != 0 {
		t.Fatalf("default budget = %d, want 0", got)
	}
	global, err := LoadGlobalFromBytes([]byte("ci:\n  copilot_review_requests: 2\n"))
	if err != nil {
		t.Fatal(err)
	}
	pushed, trusted := loadRepo("3"), loadRepo("0")
	for _, allow := range []bool{false, true} {
		if got := Merge(global, EffectiveRepoConfig(pushed, trusted, allow)).CI.CopilotReviewRequests; got != 0 {
			t.Fatalf("trusted explicit zero with allow_repo_commands=%v: budget = %d", allow, got)
		}
		if got := Merge(global, EffectiveRepoConfig(pushed, &RepoConfig{}, allow)).CI.CopilotReviewRequests; got != 2 {
			t.Fatalf("global fallback with allow_repo_commands=%v: budget = %d", allow, got)
		}
	}
	for _, value := range []string{"-1", "1.5", "\"1\"", "true"} {
		raw := []byte("ci:\n  copilot_review_requests: " + value + "\n")
		_, globalErr := LoadGlobalFromBytes(raw)
		_, repoErr := LoadRepoFromBytes(raw)
		for _, err := range []error{globalErr, repoErr} {
			if err == nil || !strings.Contains(err.Error(), "ci.copilot_review_requests must be a non-negative integer") {
				t.Fatalf("invalid %s: err=%v", value, err)
			}
		}
	}
}

func TestRequiredReviewsConfiguration(t *testing.T) {
	t.Parallel()
	const on = "ci:\n  required_reviews: [coderabbit]\n"
	const pinned = "ci:\n  required_reviews: [coderabbit]\n  required_review_app_id: 987\n  required_review_bot_id: '987654321'\n"
	const off = "ci:\n  required_reviews: []\n"
	for _, tc := range []struct {
		name, global, trusted, pushed string
		want                          int
	}{
		{"default", "{}", "{}", "{}", 0}, {"global", on, "{}", "{}", 1}, {"trusted", "{}", on, off, 1},
		{"trusted opt out", on, off, on, 0}, {"pushed cannot enable", "{}", "{}", on, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			global, err := LoadGlobalFromBytes([]byte(tc.global))
			if err != nil {
				t.Fatal(err)
			}
			trusted, err := LoadRepoFromBytes([]byte(tc.trusted))
			if err != nil {
				t.Fatal(err)
			}
			pushed, err := LoadRepoFromBytes([]byte(tc.pushed))
			if err != nil {
				t.Fatal(err)
			}
			for _, optin := range []bool{false, true} {
				got := Merge(global, EffectiveRepoConfig(pushed, trusted, optin)).CI.RequiredReviews
				if len(got) != tc.want {
					t.Fatalf("optin=%v got %v, want %d requirements", optin, got, tc.want)
				}
			}
		})
	}
	global, _ := LoadGlobalFromBytes([]byte("{}"))
	trusted, _ := LoadRepoFromBytes([]byte(pinned))
	pushed, _ := LoadRepoFromBytes([]byte("{}"))
	effective := Merge(global, EffectiveRepoConfig(pushed, trusted, false)).CI
	if effective.RequiredReviewAppID != 987 || effective.RequiredReviewBotID != "987654321" {
		t.Fatalf("trusted review identity=%d/%q", effective.RequiredReviewAppID, effective.RequiredReviewBotID)
	}
	for _, bad := range []string{"[other]", "[coderabbit, coderabbit]", "[CodeRabbit]", "[123]", "coderabbit"} {
		data := []byte("ci:\n  required_reviews: " + bad + "\n")
		if _, err := LoadGlobalFromBytes(data); err == nil {
			t.Errorf("global accepted %s", bad)
		}
		if _, err := LoadRepoFromBytes(data); err == nil {
			t.Errorf("repo accepted %s", bad)
		}
	}
	for _, invalidID := range []string{"''", "0", "-1", "azure-user-guid", "1.2"} {
		if _, err := LoadRepoFromBytes([]byte("ci:\n  required_review_bot_id: " + invalidID + "\n")); err == nil {
			t.Errorf("repo accepted bot ID %s", invalidID)
		}
	}
	for _, invalidID := range []string{"0", "-1"} {
		data := []byte("ci:\n  required_review_app_id: " + invalidID + "\n")
		if _, err := LoadRepoFromBytes(data); err == nil {
			t.Errorf("repo accepted app ID %s", invalidID)
		}
	}
}

func TestRequiredReviewsAcceptsCopilot(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		value string
		want  []string
	}{
		{"[copilot]", []string{"copilot"}},
		{"[coderabbit, copilot]", []string{"coderabbit", "copilot"}},
		{"[copilot, coderabbit]", []string{"copilot", "coderabbit"}},
	} {
		data := []byte("ci:\n  required_reviews: " + tc.value + "\n")
		trusted, err := LoadRepoFromBytes(data)
		if err != nil {
			t.Fatalf("%s: %v", tc.value, err)
		}
		if _, err := LoadGlobalFromBytes(data); err != nil {
			t.Fatalf("global %s: %v", tc.value, err)
		}
		global, _ := LoadGlobalFromBytes([]byte("{}"))
		for _, optin := range []bool{false, true} {
			// A pushed branch can neither add nor remove Copilot; only the
			// trusted default-branch list counts.
			pushedOff, _ := LoadRepoFromBytes([]byte("ci:\n  required_reviews: []\n"))
			got := Merge(global, EffectiveRepoConfig(pushedOff, trusted, optin)).CI.RequiredReviews
			if len(got) != len(tc.want) {
				t.Fatalf("%s optin=%v: got %v, want %v", tc.value, optin, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("%s optin=%v: got %v, want %v", tc.value, optin, got, tc.want)
				}
			}
			empty, _ := LoadRepoFromBytes([]byte("{}"))
			if got := Merge(global, EffectiveRepoConfig(trusted, empty, optin)).CI.RequiredReviews; len(got) != 0 {
				t.Fatalf("pushed %s enabled a requirement: %v", tc.value, got)
			}
		}
	}
	// A trusted explicit empty list replaces a global Copilot requirement.
	global, _ := LoadGlobalFromBytes([]byte("ci:\n  required_reviews: [copilot]\n"))
	off, _ := LoadRepoFromBytes([]byte("ci:\n  required_reviews: []\n"))
	pushed, _ := LoadRepoFromBytes([]byte("{}"))
	if got := Merge(global, EffectiveRepoConfig(pushed, off, false)).CI.RequiredReviews; len(got) != 0 {
		t.Fatalf("trusted opt-out kept %v", got)
	}
	if got := Merge(global, EffectiveRepoConfig(pushed, pushed, false)).CI.RequiredReviews; len(got) != 1 || got[0] != "copilot" {
		t.Fatalf("omitted repository list did not inherit the global list: %v", got)
	}
	for _, bad := range []string{"[copilot, copilot]", "[Copilot]", "[COPILOT]", "[github-copilot]", "[copilot-pull-request-reviewer]"} {
		data := []byte("ci:\n  required_reviews: " + bad + "\n")
		if _, err := LoadRepoFromBytes(data); err == nil {
			t.Errorf("repo accepted %s", bad)
		}
	}
}

// An unset cap must keep the pre-upgrade snapshot shape (no key at all) so a
// saved run still compares equal; an explicit 0 must stay recorded.
func TestCopilotReviewRequestsSnapshotShape(t *testing.T) {
	marshal := func(cfg *RepoConfig) string {
		out, err := yaml.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	if got := marshal(&RepoConfig{}); strings.Contains(got, "copilot_review_requests") {
		t.Fatalf("unset cap leaked into the snapshot:\n%s", got)
	}
	repo, err := LoadRepoFromBytes([]byte("ci:\n  copilot_review_requests: 0\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := marshal(repo); !strings.Contains(got, "copilot_review_requests: 0") {
		t.Fatalf("explicit zero not recorded:\n%s", got)
	}
}
