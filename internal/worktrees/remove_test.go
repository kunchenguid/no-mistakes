package worktrees

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

const readOnlyDir fs.FileMode = 0o555

func skipWithoutPermissionBits(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("directory permission bits do not block removal the same way on windows")
	}
}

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

func TestRemoveAllDeletesEveryReadablePermissionCombination(t *testing.T) {
	skipWithoutPermissionBits(t)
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
	skipWithoutPermissionBits(t)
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
	skipWithoutPermissionBits(t)
	for _, replacement := range []string{"link", "directory"} {
		t.Run(replacement, func(t *testing.T) {
			worktree := filepath.Join(t.TempDir(), "run")
			if err := os.Mkdir(worktree, 0o755); err != nil {
				t.Fatal(err)
			}
			inspected, err := os.Lstat(worktree)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(worktree, filepath.Join(t.TempDir(), "moved")); err != nil {
				t.Fatal(err)
			}
			if replacement == "link" {
				outside := filepath.Join(t.TempDir(), "outside")
				makeForeignTree(t, outside)
				if err := os.Symlink(outside, worktree); err != nil {
					t.Fatal(err)
				}
			} else {
				makeForeignTree(t, worktree)
			}

			if err := removeInspected(worktree, inspected); err == nil {
				t.Error("removeInspected reported success for a directory it never inspected")
			}

			requireForeignTree(t, worktree)
		})
	}
}

// listedThen runs replace right after the walk has listed parent, which is when
// the walk still takes a replaced entry for the directory it was.
type listedThen struct {
	fs.FS
	parent  string
	replace func()
}

func (l listedThen) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(l.FS, name)
	if name == l.parent {
		l.replace()
	}
	return entries, err
}

func TestEmptyLeavesTheTargetOfAReplacedDirectoryAlone(t *testing.T) {
	skipWithoutPermissionBits(t)
	const nested = "pkg/mod/godotenv@v1.5.1"
	for _, tt := range []struct{ replaced, after string }{
		{".", "."},
		{"pkg", "."},
		{"pkg/mod", "pkg"},
		{nested, "pkg/mod"},
	} {
		t.Run(tt.replaced, func(t *testing.T) {
			outside := filepath.Join(t.TempDir(), "outside")
			makeForeignTree(t, outside)
			worktree := filepath.Join(t.TempDir(), "run")
			if err := os.MkdirAll(filepath.Join(worktree, nested), 0o755); err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(worktree)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			swapped := false
			tree := listedThen{FS: root.FS(), parent: tt.after, replace: func() {
				replaced := filepath.Join(worktree, tt.replaced)
				if err := os.Rename(replaced, filepath.Join(t.TempDir(), "moved")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, replaced); err != nil {
					t.Fatal(err)
				}
				swapped = true
			}}

			if err := empty(root, tree); err != nil {
				t.Errorf("empty: %v", err)
			}

			if !swapped {
				t.Fatal("the walk never listed the directory after which the replacement happens")
			}
			requireForeignTree(t, outside)
			if left, err := fs.ReadDir(root.FS(), "."); err != nil || len(left) != 0 {
				t.Errorf("the inspected directory still holds %v, %v", left, err)
			}
		})
	}
}
