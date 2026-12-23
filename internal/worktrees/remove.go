package worktrees

import (
	"io/fs"
	"os"
)

const ownerAccess fs.FileMode = 0o700

// RemoveAll deletes a run worktree directory, including one that holds
// read-only directories. Go's module cache is written that way, so a toolchain
// that keeps it inside the checkout leaves a tree os.RemoveAll cannot empty.
// Nothing outside dir changes, and a directory that survives keeps every
// permission it had.
func RemoveAll(dir string) error {
	inspected, statErr := os.Lstat(dir)
	err := os.RemoveAll(dir)
	if err == nil || statErr != nil || !inspected.IsDir() {
		return err
	}
	addOwnerAccess(dir, inspected)
	return os.RemoveAll(dir)
}

// addOwnerAccess opens up the directories in dir so that they can be emptied.
// dir may lie beside the operator's own files, and a process may still replace
// paths in it. So every change goes through a handle on the directory that was
// inspected, never through a path that is resolved again.
func addOwnerAccess(dir string, inspected fs.FileInfo) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return
	}
	defer root.Close()
	if opened, err := root.Stat("."); err != nil || !os.SameFile(inspected, opened) {
		return
	}
	addOwnerAccessWithin(root, root.FS())
}

func addOwnerAccessWithin(root *os.Root, tree fs.FS) {
	_ = fs.WalkDir(tree, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return nil
		}
		info, err := root.Lstat(path)
		if err == nil && info.IsDir() && info.Mode()&ownerAccess != ownerAccess {
			_ = root.Chmod(path, info.Mode()|ownerAccess)
		}
		return nil
	})
}
