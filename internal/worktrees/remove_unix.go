//go:build !windows

package worktrees

import "syscall"

const directoryOnly = syscall.O_DIRECTORY
