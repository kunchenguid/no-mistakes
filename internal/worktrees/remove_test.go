//go:build !windows

package worktrees

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

const readOnlyDir fs.FileMode = 0o555

func makeReadOnlyModule(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "godotenv.go"), []byte("package godotenv\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	setMode(t, dir, readOnlyDir)
}

func setMode(t *testing.T, dir string, mode fs.FileMode) {
	t.Helper()
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
}

// makeForeignTree builds a directory that shows both ways a cleanup can reach
// it: a permission change on its read-only top, and a deletion in its writable
// pkg, a name every run worktree here has too.
func makeForeignTree(t *testing.T, dir string) {
	t.Helper()
	makeReadOnlyModule(t, filepath.Join(dir, "pkg"))
	setMode(t, filepath.Join(dir, "pkg"), 0o755)
	makeReadOnlyModule(t, dir)
}

func requireForeignTree(t *testing.T, dir string) {
	t.Helper()
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != readOnlyDir {
		t.Fatalf("mode of the foreign directory became %o, want %o", info.Mode().Perm(), readOnlyDir)
	}
	for _, file := range []string{"godotenv.go", "pkg/godotenv.go"} {
		if _, err := os.Stat(filepath.Join(dir, file)); err != nil {
			t.Fatalf("foreign file: %v", err)
		}
	}
}

// makeReplacement puts what a process can swap in for a directory at path, and
// returns a check that it is still as it was made.
func makeReplacement(t *testing.T, kind, path string) (requireUntouched func()) {
	t.Helper()
	var err error
	untouched := func() { requireForeignTree(t, path) }
	switch kind {
	case "link":
		outside := filepath.Join(t.TempDir(), "outside")
		makeForeignTree(t, outside)
		err = os.Symlink(outside, path)
	case "directory":
		makeForeignTree(t, path)
	case "pipe":
		err = syscall.Mkfifo(path, 0o600)
		untouched = func() {
			if info, err := os.Lstat(path); err != nil || info.Mode() != fs.ModeNamedPipe|0o600 {
				t.Errorf("the pipe became %v, %v", info, err)
			}
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	return untouched
}

func requireNoWaitOnPipe(t *testing.T, pipe string, act func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		act()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		// A writer releases the blocked open, so no goroutine outlives the test.
		if writer, err := os.OpenFile(pipe, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			writer.Close()
			<-done
		}
		t.Fatal("cleanup waited for a writer of a named pipe")
	}
}

func moveAway(t *testing.T, path string) (moved string) {
	t.Helper()
	moved = filepath.Join(t.TempDir(), "moved")
	if err := os.Rename(path, moved); err != nil {
		t.Fatal(err)
	}
	return moved
}

func openWorktree(t *testing.T) (string, *os.Root) {
	t.Helper()
	worktree := filepath.Join(t.TempDir(), "run")
	if err := os.MkdirAll(filepath.Join(worktree, "pkg", "mod", "godotenv@v1.5.1"), 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(worktree)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return worktree, root
}

func TestRemoveAllDeletesEveryReadablePermissionCombination(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside")
	makeForeignTree(t, outside)

	base := t.TempDir()
	for combination := range 4 * 4 * 4 {
		worktree := filepath.Join(base, strconv.Itoa(combination))
		top := filepath.Join(worktree, "pkg")
		middle := filepath.Join(top, "mod")
		bottom := filepath.Join(middle, "godotenv@v1.5.1")
		makeReadOnlyModule(t, bottom)
		if err := os.Symlink(outside, filepath.Join(middle, "link")); err != nil {
			t.Fatal(err)
		}
		topMode := 0o400 | fs.FileMode(combination>>4&3)<<6
		middleMode := 0o400 | fs.FileMode(combination>>2&3)<<6
		bottomMode := 0o400 | fs.FileMode(combination&3)<<6
		setMode(t, bottom, bottomMode)
		setMode(t, middle, middleMode)
		setMode(t, top, topMode)
		setMode(t, worktree, readOnlyDir)

		if err := RemoveAll(worktree); err != nil {
			t.Errorf("modes %o/%o/%o: %v", topMode, middleMode, bottomMode, err)
		}
		if _, err := os.Lstat(worktree); !os.IsNotExist(err) {
			t.Errorf("modes %o/%o/%o: directory still exists: %v", topMode, middleMode, bottomMode, err)
		}
		requireForeignTree(t, outside)
	}
}

func TestRemoveAllKeepsSharingPermissionsOfASurvivingDirectory(t *testing.T) {
	parent := t.TempDir()
	worktree := filepath.Join(parent, "run")
	makeReadOnlyModule(t, filepath.Join(worktree, "godotenv@v1.5.1"))
	// A directory accepts the setgid bit only from a member of its group.
	if err := os.Chown(worktree, -1, os.Getgid()); err != nil {
		t.Fatal(err)
	}
	setMode(t, worktree, 0o570|fs.ModeSetgid)
	setMode(t, parent, readOnlyDir)

	if err := RemoveAll(worktree); err == nil {
		t.Fatal("RemoveAll reported success for a directory its read-only parent keeps")
	}

	info, err := os.Stat(worktree)
	if err != nil {
		t.Fatal(err)
	}
	if want := fs.ModeDir | fs.ModeSetgid | 0o770; info.Mode() != want {
		t.Errorf("mode of the surviving directory = %v, want %v", info.Mode(), want)
	}
}

func TestRemoveInspectedRefusesAReplacedWorktree(t *testing.T) {
	for _, replacement := range []string{"link", "directory", "pipe"} {
		t.Run(replacement, func(t *testing.T) {
			worktree := filepath.Join(t.TempDir(), "run")
			if err := os.Mkdir(worktree, 0o755); err != nil {
				t.Fatal(err)
			}
			inspected, err := os.Lstat(worktree)
			if err != nil {
				t.Fatal(err)
			}
			moveAway(t, worktree)
			requireUntouched := makeReplacement(t, replacement, worktree)

			requireNoWaitOnPipe(t, worktree, func() { err = removeInspected(worktree, inspected) })

			if err == nil {
				t.Error("removeInspected reported success for something it never inspected")
			}
			requireUntouched()
		})
	}
}

func TestAllowUnlinkLeavesAReplacedDirectoryAlone(t *testing.T) {
	for _, name := range []string{"pkg", "pkg/mod", "pkg/mod/godotenv@v1.5.1"} {
		for _, replacement := range []string{"link", "pipe"} {
			t.Run(name+" "+replacement, func(t *testing.T) {
				worktree, root := openWorktree(t)
				replaced := filepath.Join(worktree, name)
				moveAway(t, replaced)
				requireUntouched := makeReplacement(t, replacement, replaced)

				requireNoWaitOnPipe(t, replaced, func() { allowUnlink(root, name) })

				requireUntouched()
			})
		}
	}
}

func TestEmptyStaysInTheOpenedWorktree(t *testing.T) {
	worktree, root := openWorktree(t)
	moved := moveAway(t, worktree)
	requireUntouched := makeReplacement(t, "directory", worktree)

	if err := empty(root); err != nil {
		t.Errorf("empty: %v", err)
	}

	requireUntouched()
	if left, err := os.ReadDir(moved); err != nil || len(left) != 0 {
		t.Errorf("the opened worktree still holds %v, %v", left, err)
	}
}

func TestUnlinkRefusesAnEmptyReplacement(t *testing.T) {
	worktree, root := openWorktree(t)
	moveAway(t, worktree)
	if err := os.Mkdir(worktree, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := unlink(worktree, root); !errors.Is(err, errReplaced) {
		t.Errorf("unlink = %v, want %v", err, errReplaced)
	}

	if _, err := os.Lstat(worktree); err != nil {
		t.Errorf("the replacement is gone: %v", err)
	}
}
