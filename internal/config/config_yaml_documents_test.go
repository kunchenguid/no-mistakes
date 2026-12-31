package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigRejectsTrailingYAMLDocuments(t *testing.T) {
	for _, data := range []string{
		"{}\n---\nagent_env_scrub: {enabled: true}\n",
		"agent: codex\n---\n{}\n",
		"{}\n---\n",
		"---\n---\nagent_env_scrub: {enabled: true}\n",
		"{}\n---\n[\n",
	} {
		t.Run(data, func(t *testing.T) {
			dir := t.TempDir()
			globalFile := filepath.Join(dir, "config.yaml")
			repoFile := filepath.Join(dir, ".no-mistakes.yaml")
			for _, file := range []string{globalFile, repoFile} {
				if err := os.WriteFile(file, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			_, globalBytesErr := LoadGlobalFromBytes([]byte(data))
			_, globalFileErr := LoadGlobal(globalFile)
			_, repoBytesErr := LoadRepoFromBytes([]byte(data))
			_, repoFileErr := LoadRepo(dir)
			for name, err := range map[string]error{"global bytes": globalBytesErr, "global file": globalFileErr, "repo bytes": repoBytesErr, "repo file": repoFileErr} {
				if err == nil || !strings.Contains(err.Error(), "single YAML document") {
					t.Errorf("%s accepted trailing document or returned wrong error: %v", name, err)
				}
			}
		})
	}
}

func TestConfigAcceptsSingleYAMLDocument(t *testing.T) {
	for _, data := range []string{"{}\n", "---\nagent: codex\n...\n# trailing comment\n", "---\n{}\n# trailing comment\n"} {
		global, err := LoadGlobalFromBytes([]byte(data))
		if err != nil || global == nil {
			t.Fatalf("single global document refused: %v", err)
		}
		repo, err := LoadRepoFromBytes([]byte(data))
		if err != nil || repo == nil {
			t.Fatalf("single repo document refused: %v", err)
		}
	}
	for _, data := range []string{"", "# empty repo config\n"} {
		repo, err := LoadRepoFromBytes([]byte(data))
		if err != nil || repo == nil {
			t.Fatalf("empty repo config refused: %v", err)
		}
	}
}
