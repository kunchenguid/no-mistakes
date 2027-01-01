//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The agent and the forge answer at once here, so this run's wall time is what
// no-mistakes itself adds to a blocking `axi run`. The forge reports a new PR's
// mergeability as unknown on the first read, as GitHub does.
func TestAxiRunOverheadWait(t *testing.T) {
	h := NewHarness(t, SetupOpts{Agent: "claude"})
	setupStatefulGitHub(t, h)
	t.Setenv("FAKEAGENT_GH_LAZY_MERGEABILITY", filepath.Join(filepath.Dir(h.AgentLog), "mergeability-read"))

	git := func(args ...string) {
		if out, err := h.runGit(t.Context(), h.WorkDir, args...); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	for i := range 2000 {
		path := filepath.Join(h.WorkDir, "src", fmt.Sprint(i%50), fmt.Sprintf("%d.txt", i))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(fmt.Sprintf("file %d\n", i)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(h.WorkDir, ".no-mistakes.yaml"), []byte("no_ci: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-m", "fixture sources")
	git("push", "origin", "main")
	if out, err := h.Run("init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	h.CommitChange("feature/wait", "feature.txt", "feature\n", "add feature")
	wt := h.AddWorktree("feature/wait")

	start := time.Now()
	out, err := h.RunInDir(wt, "axi", "run", "--intent", "add a feature")
	wait := time.Since(start)
	if err != nil || !strings.Contains(out, "outcome: checks-passed") {
		t.Fatalf("axi run: %v\n%s", err, out)
	}
	t.Logf("axi run blocked for %s", wait.Round(10*time.Millisecond))
	// One ordinary poll interval alone is 30s.
	if wait >= 30*time.Second {
		t.Fatalf("axi run blocked for %s with an instant agent and forge", wait)
	}
}
