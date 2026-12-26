package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/types"
)

func seedRunScratch(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "home"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "home", "config"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCleanupOrphanRunScratchKeepsOnlyLiveRuns(t *testing.T) {
	f := newRunLogFixture(t)
	statuses := map[string]types.RunStatus{
		"pending":     types.RunPending,
		"running":     types.RunRunning,
		"failed":      types.RunFailed,
		"completed":   types.RunCompleted,
		"interrupted": types.RunCIMonitorInterrupted,
	}
	dirs := map[string]string{"ejected": f.p.RunScratchDir("no-run-row")}
	for branch, status := range statuses {
		dirs[branch] = f.p.RunScratchDir(filepath.Base(f.seed(branch, status, 0)))
	}
	for _, dir := range dirs {
		seedRunScratch(t, dir)
	}

	cleanupOrphanRunScratch(f.db, f.p)

	for branch, dir := range dirs {
		_, err := os.Stat(dir)
		wantKept := branch == "pending" || branch == "running"
		if wantKept && err != nil {
			t.Errorf("%s run lost its scratch directory: %v", branch, err)
		}
		if !wantKept && !os.IsNotExist(err) {
			t.Errorf("%s run's scratch directory survived (stat err = %v)", branch, err)
		}
	}
}

// A Go module cache in an isolated home is written read-only, which makes a
// plain os.RemoveAll fail and would leave the directory behind for good.
func TestRemoveRunScratchHandlesReadOnlyTrees(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "run-1")
	module := filepath.Join(dir, "home", "go", "pkg", "mod", "example")
	if err := os.MkdirAll(module, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(module, "a.go"), []byte("package a"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(module, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(module, 0o755) })

	removeRunScratch(dir, "run-1")

	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("read-only scratch directory survived (stat err = %v)", err)
	}
}
