package worktrees

import "os"

// RemoveAll deletes a run worktree directory. It has no second attempt as on
// other systems: os.Lstat reads no directory identity on Windows, so a retry
// could not tell a replaced directory from the one it was asked to delete.
func RemoveAll(dir string) error {
	return os.RemoveAll(dir)
}
