package worktrees

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

const ownerUnlink fs.FileMode = 0o300

var errReplaced = errors.New("replaced by something else while it was being removed")

// RemoveAll deletes a run worktree directory, including one that holds
// read-only directories. Go's module cache is written that way, so a toolchain
// that keeps it inside the checkout leaves a tree os.RemoveAll cannot empty.
// A non-empty directory its owner cannot read stays, and RemoveAll returns the
// error. A directory that survives keeps every permission it had.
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
// directory, never through a path that is resolved again.
func removeInspected(dir string, inspected fs.FileInfo) error {
	// The trailing separator makes the open fail on a named pipe that replaced
	// dir. Without it the open waits for a writer.
	root, err := os.OpenRoot(dir + string(filepath.Separator))
	if err != nil {
		return err
	}
	defer root.Close()
	opened, err := root.Stat(".")
	if err != nil {
		return err
	}
	if !os.SameFile(inspected, opened) {
		return &fs.PathError{Op: "remove", Path: dir, Err: errReplaced}
	}
	if err := empty(root); err != nil {
		return err
	}
	return unlink(dir, root)
}

func empty(root *os.Root) error {
	allowUnlink(root, ".")
	entries, err := fs.ReadDir(root.FS(), ".")
	for _, entry := range entries {
		if removeErr := root.RemoveAll(entry.Name()); err == nil {
			err = removeErr
		}
	}
	return err
}

// allowUnlink adds the permissions their owner needs to empty the directory
// name and every directory below it. What cannot be opened stays as it is.
func allowUnlink(root *os.Root, name string) {
	// On Linux before Go 1.25.9 and 1.26.2, root.Chmod can follow a link that
	// replaces name during the call and change a directory outside root
	// (CVE-2026-32282). An open handle cannot be redirected.
	dir, err := root.OpenFile(name, os.O_RDONLY|directoryOnly, 0)
	if err != nil {
		return
	}
	info, err := dir.Stat()
	if err == nil && info.IsDir() && info.Mode()&ownerUnlink != ownerUnlink {
		_ = dir.Chmod(info.Mode() | ownerUnlink)
	}
	entries, _ := dir.ReadDir(-1)
	dir.Close()
	for _, entry := range entries {
		if entry.IsDir() {
			allowUnlink(root, filepath.Join(name, entry.Name()))
		}
	}
}

// unlink deletes dir, which root has emptied. No portable call deletes a
// directory through its handle, so this step resolves dir again: a directory
// that takes its place after the check here is deleted too if it is empty.
func unlink(dir string, root *os.Root) error {
	emptied, err := root.Stat(".")
	if err != nil {
		return err
	}
	current, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !os.SameFile(emptied, current) {
		return &fs.PathError{Op: "remove", Path: dir, Err: errReplaced}
	}
	// Windows does not remove a directory that is still open.
	root.Close()
	if err := syscall.Rmdir(dir); err != nil {
		return &fs.PathError{Op: "rmdir", Path: dir, Err: err}
	}
	return nil
}
