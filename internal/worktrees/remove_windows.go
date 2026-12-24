package worktrees

// Windows has no such open flag, and its named pipes live outside the file
// system.
const directoryOnly = 0
