package shellenv

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

// Under go test a refusing gh goes first on PATH, so a test that forgot its
// fake fails instead of running the installed gh with the developer's sign-in.
// SHELL names a shell that reads no profile, so a daemon that a test starts
// keeps the test's PATH. A test's own fake still wins by going in front.
// The PATH augmentation opt-out is unset: with it the probe replaces PATH.
//
// Every package that runs gh links this one, so none has to opt in. A child
// test binary keeps the PATH and SHELL that its parent test arranged.
func init() {
	if !testing.Testing() {
		return
	}
	_, file, _, _ := runtime.Caller(0)
	dir := filepath.Join(filepath.Dir(file), "testguard")
	path := os.Getenv("PATH")
	if slices.Contains(filepath.SplitList(path), dir) {
		return
	}
	if _, err := os.Stat(filepath.Join(dir, "gh")); err != nil {
		panic("no guard against the installed gh (go test -trimpath hides it): " + err.Error())
	}
	_ = os.Setenv("PATH", dir+string(os.PathListSeparator)+path)
	_ = os.Setenv("SHELL", filepath.Join(dir, "loginshell"))
	_ = os.Unsetenv("NO_MISTAKES_PATH_AUGMENT")
}
