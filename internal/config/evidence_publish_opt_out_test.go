package config

import (
	"encoding/json"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

// TestEvidencePublishOptOutIsGlobalOnlyAndTightenOnly pins issue #1177: the
// operator of the machine can refuse evidence publication a repository opted
// in to, and nothing on either side can use the same key to start one.
func TestEvidencePublishOptOutIsGlobalOnlyAndTightenOnly(t *testing.T) {
	t.Parallel()
	const repoPublishes = "test:\n  evidence:\n    store_in_repo: true\n    attach_media: true\n"
	for _, tc := range []struct {
		name, global, repo string
		wantDisabled       bool
		wantStoreInRepo    bool
		wantRepoPublishKey bool
	}{
		{name: "global false refuses a repository that publishes", global: "test:\n  evidence:\n    publish: false\n", repo: repoPublishes, wantDisabled: true, wantStoreInRepo: true},
		{name: "a repository cannot lift it", global: "test:\n  evidence:\n    publish: false\n", repo: repoPublishes + "    publish: true\n", wantDisabled: true, wantStoreInRepo: true, wantRepoPublishKey: true},
		{name: "a repository cannot set it", global: "test: {}\n", repo: repoPublishes + "    publish: false\n", wantStoreInRepo: true, wantRepoPublishKey: true},
		{name: "global true publishes nothing by itself", global: "test:\n  evidence:\n    publish: true\n", repo: "test:\n  evidence:\n    store_in_repo: false\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			global, err := LoadGlobalFromBytes([]byte(tc.global))
			if err != nil {
				t.Fatal(err)
			}
			repo, err := LoadRepoFromBytes([]byte(tc.repo))
			if err != nil {
				t.Fatal(err)
			}
			recorded, err := yaml.Marshal(repo.Test.Evidence)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]any
			if err := yaml.Unmarshal(recorded, &fields); err != nil {
				t.Fatal(err)
			}
			if _, present := fields["publish"]; present != tc.wantRepoPublishKey {
				t.Errorf("unexpected publish key presence in recorded repository evidence: %s", recorded)
			}
			saved, err := yaml.Marshal(map[string]TestRaw{"test": global.Test})
			if err != nil {
				t.Fatal(err)
			}
			global, err = LoadGlobalFromBytes(saved)
			if err != nil {
				t.Fatal(err)
			}
			got := Merge(global, EffectiveRepoConfig(repo, repo, true)).Test.Evidence
			if got.PublishDisabled != tc.wantDisabled || got.StoreInRepo != tc.wantStoreInRepo {
				t.Fatalf("PublishDisabled = %v, StoreInRepo = %v, want %v and %v", got.PublishDisabled, got.StoreInRepo, tc.wantDisabled, tc.wantStoreInRepo)
			}
			resolved, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			var digestFields map[string]any
			if err := json.Unmarshal(resolved, &digestFields); err != nil {
				t.Fatal(err)
			}
			if disabled, present := digestFields["PublishDisabled"]; present != tc.wantDisabled || present && disabled != true {
				t.Errorf("unexpected PublishDisabled in validation config: %s", resolved)
			}
		})
	}
}

// TestEvidencePublishOptOutKeepsLocalStorage: the opt-out decides what leaves
// the machine, never where evidence is kept or for how long (issue #1177).
func TestEvidencePublishOptOutKeepsLocalStorage(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	global, err := LoadGlobalFromBytes([]byte("test:\n  evidence:\n    publish: false\n    local_root: '" + root + "'\n    retention: 720h\n    max_runs: 50\n"))
	if err != nil {
		t.Fatal(err)
	}
	got := Merge(global, &RepoConfig{}).Test.Evidence
	if got.LocalRoot != root || got.Retention != 720*time.Hour || got.MaxRuns != 50 {
		t.Fatalf("local storage = %q, %v, %d, want %q, 720h, 50", got.LocalRoot, got.Retention, got.MaxRuns, root)
	}
}
