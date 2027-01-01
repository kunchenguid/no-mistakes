package main

import (
	"encoding/json"
	"go/version"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// minBuildToolchain is the oldest Go release that may build published binaries.
// go.mod's go line stays lower on purpose: it is only the oldest version that
// can compile the source (issue #1977).
const minBuildToolchain = "go1.27.5"

func TestGoModSelectsPatchedBuildToolchain(t *testing.T) {
	out, err := exec.Command("go", "mod", "edit", "-json").Output()
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	var mod struct {
		Go        string
		Toolchain string
	}
	if err := json.Unmarshal(out, &mod); err != nil {
		t.Fatalf("parse go.mod: %v", err)
	}
	// Without a toolchain line, builds fall back to the go line.
	selected := mod.Toolchain
	if selected == "" {
		selected = "go" + mod.Go
	}
	if version.Compare(selected, minBuildToolchain) < 0 {
		t.Fatalf("go.mod builds with %s, want %s or newer", selected, minBuildToolchain)
	}
}

// Every workflow must take its Go version from go.mod's toolchain line.
// actions/setup-go reads that line only from v6 on, and ignores it when
// GOTOOLCHAIN=local is already set.
func TestWorkflowsBuildWithGoModToolchain(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join(".github", "workflows", "*.y*ml"))
	if err != nil {
		t.Fatal(err)
	}
	setups := map[string]int{}
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		var wf wfDoc
		if err := yaml.Unmarshal(raw, &wf); err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for name, job := range wf.Jobs {
			for _, step := range job.Steps {
				ref, ok := strings.CutPrefix(step.Uses, "actions/setup-go@")
				if !ok {
					continue
				}
				where := filepath.Base(path) + "/" + name
				setups[where]++
				major, _, _ := strings.Cut(strings.TrimPrefix(ref, "v"), ".")
				if n, err := strconv.Atoi(major); err != nil || n < 6 {
					t.Errorf("%s uses setup-go@%s, want v6 or newer", where, ref)
				}
				if got := step.With["go-version-file"]; got != "go.mod" {
					t.Errorf("%s has go-version-file %q, want go.mod", where, got)
				}
				if got := step.With["go-version"]; got != "" {
					t.Errorf("%s sets go-version %q, which overrides go.mod", where, got)
				}
			}
		}
		for _, where := range goToolchainOverrides(t, raw) {
			t.Errorf("%s sets GOTOOLCHAIN in %s env, which can bypass go.mod's toolchain line", path, where)
		}
	}
	for _, want := range []string{
		"release.yml/build-darwin",
		"release.yml/build-and-upload",
		"publish-channels.yml/publish-channels",
		"ci.yml/check",
		"ci.yml/test",
		"ci.yml/e2e",
	} {
		if setups[want] == 0 {
			t.Errorf("%s does not set up Go from go.mod", want)
		}
	}
}

// goToolchainOverrides names each workflow, job, or step env that sets
// GOTOOLCHAIN.
func goToolchainOverrides(t *testing.T, raw []byte) []string {
	t.Helper()
	type scope struct {
		Env map[string]string `yaml:"env"`
	}
	var wf struct {
		scope `yaml:",inline"`
		Jobs  map[string]struct {
			scope `yaml:",inline"`
			Steps []scope `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(raw, &wf); err != nil {
		t.Fatalf("parse workflow env: %v", err)
	}
	var found []string
	check := func(where string, s scope) {
		if _, ok := s.Env["GOTOOLCHAIN"]; ok {
			found = append(found, where)
		}
	}
	check("workflow", wf.scope)
	for name, job := range wf.Jobs {
		check("job "+name, job.scope)
		for i, step := range job.Steps {
			check("job "+name+" step "+strconv.Itoa(i+1), step)
		}
	}
	return found
}
