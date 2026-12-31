//go:build !unix

package shellenv

// groupGone is always true: outside Unix no process group is recorded, and on
// Windows a job object ends the whole tree.
func groupGone(int) bool { return true }
