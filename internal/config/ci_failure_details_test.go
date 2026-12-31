package config

import "testing"

func resolveCIFailureDetails(t *testing.T, globalYAML, trustedRepoYAML, pushedRepoYAML string) bool {
	t.Helper()
	global, err := LoadGlobalFromBytes([]byte(globalYAML))
	if err != nil {
		t.Fatalf("LoadGlobalFromBytes(%q): %v", globalYAML, err)
	}
	trusted, err := LoadRepoFromBytes([]byte(trustedRepoYAML))
	if err != nil {
		t.Fatalf("LoadRepoFromBytes(trusted %q): %v", trustedRepoYAML, err)
	}
	pushed, err := LoadRepoFromBytes([]byte(pushedRepoYAML))
	if err != nil {
		t.Fatalf("LoadRepoFromBytes(pushed %q): %v", pushedRepoYAML, err)
	}
	return Merge(global, EffectiveRepoConfig(pushed, trusted, false)).CI.FailureDetails
}

func TestCIFailureDetails_DefaultPrecedenceAndTrust(t *testing.T) {
	t.Parallel()
	const on = "ci:\n  failure_details: true\n"
	const off = "ci:\n  failure_details: false\n"
	const unset = "{}\n"
	for _, tc := range []struct {
		name, global, trusted, pushed string
		want                          bool
	}{
		{name: "unset everywhere is off", global: unset, trusted: unset, pushed: unset, want: false},
		{name: "global opt-in", global: on, trusted: unset, pushed: unset, want: true},
		{name: "trusted repository opt-in", global: unset, trusted: on, pushed: unset, want: true},
		{name: "trusted repository opts out of global", global: on, trusted: off, pushed: unset, want: false},
		{name: "pushed branch cannot opt itself in", global: unset, trusted: unset, pushed: on, want: false},
		{name: "pushed branch cannot opt itself out", global: unset, trusted: on, pushed: off, want: true},
	} {
		if got := resolveCIFailureDetails(t, tc.global, tc.trusted, tc.pushed); got != tc.want {
			t.Errorf("%s: CI.FailureDetails = %t, want %t", tc.name, got, tc.want)
		}
	}
}
