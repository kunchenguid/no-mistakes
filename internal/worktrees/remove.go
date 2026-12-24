package worktrees

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

const ownerUnlink fs.FileMode = 0o300

// RemoveAll deletes a run worktree directory, including one that holds
// read-only directories. Go's module cache is written that way, so a toolchain
// that keeps it inside the checkout leaves a tree os.RemoveAll cannot empty.
// A non-empty directory its owner cannot read stays, and RemoveAll returns the
// error. Nothing outside dir changes, and a directory that survives keeps every
// permission it had.
func RemoveAll(dir string) error {
	inspected, statErr := os.Lstat(dir)
	err := os.RemoveAll(dir)
	if err == nil || statErr != nil || !inspected.IsDir() {
		return err
	}
	err = removeInspected(dir, inspected)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// removeInspected deletes dir only while it is still the directory inspected
// describes. dir may lie beside the operator's own files, and a process may
// still replace paths in it. So its contents change through a handle on that
// directory, never through a path that is resolved again, and the last step can
// remove nothing but an empty directory.
func removeInspected(dir string, inspected fs.FileInfo) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	opened, err := root.Stat(".")
	if err != nil {
		return err
	}
	if !os.SameFile(inspected, opened) {
		return fmt.Errorf("%s was replaced while it was being removed", dir)
	}
	if err := empty(root, root.FS()); err != nil {
		return err
	}
	// Windows does not remove a directory that is still open.
	root.Close()
	if err := syscall.Rmdir(dir); err != nil {
		return &fs.PathError{Op: "rmdir", Path: dir, Err: err}
	}
	return nil
}

func empty(root *os.Root, tree fs.FS) error {
	_ = fs.WalkDir(tree, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return nil
		}
		// On Linux before Go 1.25.9 and 1.26.2, root.Chmod can follow a link that
		// replaces path during the call and change a directory outside root
		// (CVE-2026-32282). An open handle cannot be redirected.
		dir, err := root.Open(path)
		if err != nil {
			return nil
		}
		defer dir.Close()
		info, err := dir.Stat()
		if err == nil && info.IsDir() && info.Mode()&ownerUnlink != ownerUnlink {
			_ = dir.Chmod(info.Mode() | ownerUnlink)
		}
		return nil
	})
	entries, err := fs.ReadDir(root.FS(), ".")
	for _, entry := range entries {
		if removeErr := root.RemoveAll(entry.Name()); err == nil {
			err = removeErr
		}
	}
	return err
}
