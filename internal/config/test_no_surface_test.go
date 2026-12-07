package config

import (
	"strings"
	"testing"
)

// test.no_surface is the operator's opt-in: it is read from the global config
// and a matching repository_overrides entry, never from .no-mistakes.yaml.

func TestTestNoSurfaceDefaultsToPark(t *testing.T) {
	t.Parallel()

	global, err := LoadGlobalFromBytes([]byte("log_level: info\n"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := MergeForRemote(global, &RepoConfig{}, "https://github.com/acme/widget.git")
	if cfg.Test.ProceedsOnNoSurface() {
		t.Fatalf("Test.NoSurface = %q with nothing set, want today's park", cfg.Test.NoSurface)
	}
}

func TestTestNoSurfaceComesFromTheOperator(t *testing.T) {
	t.Parallel()

	global, err := LoadGlobalFromBytes([]byte(`test:
  no_surface: proceed
repository_overrides:
  https://github.com/acme/strict.git:
    test:
      no_surface: park
`))
	if err != nil {
		t.Fatalf("LoadGlobalFromBytes() rejected test.no_surface: %v", err)
	}
	if cfg := MergeForRemote(global, &RepoConfig{}, "https://github.com/acme/widget.git"); !cfg.Test.ProceedsOnNoSurface() {
		t.Fatalf("Test.NoSurface = %q, want the global proceed", cfg.Test.NoSurface)
	}
	if cfg := MergeForRemote(global, &RepoConfig{}, "git@github.com:acme/strict.git"); cfg.Test.ProceedsOnNoSurface() {
		t.Fatalf("Test.NoSurface = %q, want the matching entry's park to replace the global proceed", cfg.Test.NoSurface)
	}

	perRepo, err := LoadGlobalFromBytes([]byte(`repository_overrides:
  https://github.com/acme/docs.git:
    test:
      no_surface: proceed
`))
	if err != nil {
		t.Fatalf("LoadGlobalFromBytes() rejected repository_overrides test.no_surface: %v", err)
	}
	if cfg := MergeForRemote(perRepo, &RepoConfig{}, "https://github.com/acme/docs.git"); !cfg.Test.ProceedsOnNoSurface() {
		t.Fatalf("Test.NoSurface = %q, want the matching entry's proceed", cfg.Test.NoSurface)
	}
	if cfg := MergeForRemote(perRepo, &RepoConfig{}, "https://github.com/acme/widget.git"); cfg.Test.ProceedsOnNoSurface() {
		t.Fatalf("Test.NoSurface = %q, want another repository's entry not to apply", cfg.Test.NoSurface)
	}
}

// Neither copy of .no-mistakes.yaml can turn the policy on: not the pushed
// branch, and not the trusted default branch, which would enable it for every
// contributor who never chose it.
func TestTestNoSurfaceIgnoresTheRepositoryConfig(t *testing.T) {
	t.Parallel()

	pushed, err := LoadRepoFromBytes([]byte("test:\n  no_surface: proceed\n"))
	if err != nil {
		t.Fatalf("LoadRepoFromBytes() = %v, want the ignored key to parse", err)
	}
	trusted, err := LoadRepoFromBytes([]byte("test:\n  no_surface: proceed\n"))
	if err != nil {
		t.Fatal(err)
	}
	global, err := LoadGlobalFromBytes([]byte("log_level: info\n"))
	if err != nil {
		t.Fatal(err)
	}
	for name, repo := range map[string]*RepoConfig{
		"pushed branch only":          EffectiveRepoConfig(pushed, &RepoConfig{}, false),
		"pushed branch with commands": EffectiveRepoConfig(pushed, &RepoConfig{}, true),
		"trusted default branch":      EffectiveRepoConfig(&RepoConfig{}, trusted, false),
		"both copies":                 EffectiveRepoConfig(pushed, trusted, true),
	} {
		cfg := MergeForRemote(global, repo, "https://github.com/acme/widget.git")
		if cfg.Test.ProceedsOnNoSurface() || cfg.Test.NoSurface != "" {
			t.Errorf("%s: Test.NoSurface = %q, want a repository value ignored", name, cfg.Test.NoSurface)
		}
	}

	// The repository value is not read in either direction: a repository park
	// leaves the operator's proceed as the operator set it.
	operator, err := LoadGlobalFromBytes([]byte("test:\n  no_surface: proceed\n"))
	if err != nil {
		t.Fatal(err)
	}
	parked := &RepoConfig{Test: TestRaw{NoSurface: TestNoSurfacePark}}
	if cfg := MergeForRemote(operator, parked, "https://github.com/acme/widget.git"); !cfg.Test.ProceedsOnNoSurface() {
		t.Fatalf("Test.NoSurface = %q, want the operator's value", cfg.Test.NoSurface)
	}
}

func TestTestNoSurfaceRejectsUnknownValues(t *testing.T) {
	t.Parallel()

	for name, source := range map[string]string{
		"global":   "test:\n  no_surface: always\n",
		"override": "repository_overrides:\n  https://github.com/acme/widget.git:\n    test:\n      no_surface: yes\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := LoadGlobalFromBytes([]byte(source))
			if err == nil || !strings.Contains(err.Error(), "test.no_surface") {
				t.Fatalf("LoadGlobalFromBytes(%q) error = %v, want a test.no_surface refusal", source, err)
			}
		})
	}
}
