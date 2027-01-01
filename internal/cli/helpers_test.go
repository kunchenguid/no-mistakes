package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/daemon"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/paths"
)

func init() {
	if os.Getenv("NM_FAKE_BIN") == "1" {
		name := filepath.Base(os.Args[0])
		if ext := filepath.Ext(name); ext != "" {
			name = strings.TrimSuffix(name, ext)
		}
		switch name {
		case "git":
			if len(os.Args) > 1 && os.Args[1] == "--version" {
				fmt.Fprintln(os.Stdout, "git version 9.9.9")
				os.Exit(0)
			}
			os.Exit(1)
		case "gh", "claude":
			os.Exit(0)
		default:
			os.Exit(1)
		}
	}
	if os.Getenv("NM_HOOK_HELPER") == "1" {
		if err := newRootCmd().Execute(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if os.Getenv("NM_DAEMON_HELPER_PROCESS") == "bootstrap-sink" {
		root, ok := explicitDaemonLogSinkRootFromArgs(os.Args[1:])
		if !ok {
			os.Exit(1)
		}
		_ = os.Setenv("NM_HOME", root)
		if err := daemon.RunBootstrapLogSink(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if os.Getenv("NM_TEST_START_DAEMON") != "1" {
		return
	}
	if root, ok := explicitDaemonRunRootFromArgs(os.Args[1:]); ok && root != "" {
		_ = os.Setenv("NM_HOME", root)
	} else if os.Getenv("NM_DAEMON") != "1" {
		return
	}
	if err := daemon.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestMain(m *testing.M) {
	base := os.TempDir()
	if runtime.GOOS != "windows" {
		base = "/tmp"
	}
	root, err := os.MkdirTemp(base, "nm-cli-test-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create test NM_HOME: %v\n", err)
		os.Exit(1)
	}
	home, err := os.MkdirTemp(base, "nm-cli-home-")
	if err != nil {
		_ = os.RemoveAll(root)
		fmt.Fprintf(os.Stderr, "create test HOME: %v\n", err)
		os.Exit(1)
	}
	_ = os.Setenv("NM_HOME", root)
	_ = os.Setenv("HOME", home)
	_ = os.Setenv("USERPROFILE", home)
	_ = os.Setenv("CLAUDE_CONFIG_DIR", "")
	_ = os.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	// Git ranks these above the user.* a fixture writes to its repository.
	for _, key := range []string{
		"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL",
		"GIT_CONFIG_COUNT", "GIT_CONFIG_PARAMETERS",
	} {
		_ = os.Unsetenv(key)
	}
	_ = os.Setenv("NO_MISTAKES_TELEMETRY", "off")
	_ = os.Setenv("NO_MISTAKES_NO_UPDATE_CHECK", "1")

	code := m.Run()

	_ = daemon.Stop(paths.WithRoot(root))
	for _, dir := range []string{root, home} {
		if err := removeTestDir(dir); err != nil {
			fmt.Fprintf(os.Stderr, "remove test dir %s: %v\n", dir, err)
		}
	}
	os.Exit(code)
}

// removeTestDir removes dir even when it holds read-only directories. Child
// go commands run with the test HOME and write their module cache under it
// read-only, which a plain os.RemoveAll cannot delete.
func removeTestDir(dir string) error {
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(path, 0o700)
		}
		return nil
	})
	return os.RemoveAll(dir)
}

func explicitDaemonRunRootFromArgs(args []string) (string, bool) {
	if len(args) < 2 || args[0] != "daemon" || args[1] != "run" {
		return "", false
	}
	if len(args) == 2 {
		return "", true
	}
	if len(args) == 3 {
		if value, ok := strings.CutPrefix(args[2], "--root="); ok {
			return value, true
		}
		return "", false
	}
	if len(args) == 4 && args[2] == "--root" {
		return args[3], true
	}
	return "", false
}

func explicitDaemonLogSinkRootFromArgs(args []string) (string, bool) {
	if len(args) != 4 || args[0] != "daemon" || args[1] != "log-sink" || args[2] != "--root" || args[3] == "" {
		return "", false
	}
	return args[3], true
}

// setupTestRepo creates a git repo with an origin remote in a temp dir and
// sets NM_HOME to an isolated temp dir. Returns the repo path and a cleanup
// function that restores the original working directory and NM_HOME.
func setupTestRepo(t *testing.T) string {
	t.Helper()

	// Keep NM_HOME under a short temp root so the daemon socket path fits.
	repoDir := t.TempDir()
	nmHome := makeSocketSafeTempDir(t)
	t.Setenv("NM_HOME", nmHome)
	t.Setenv("NM_TEST_START_DAEMON", "1")

	// Create a bare "origin" to use as the upstream.
	originDir := filepath.Join(t.TempDir(), "origin.git")
	run(t, "", "git", "init", "--bare", originDir)

	// Init repo and add origin.
	run(t, repoDir, "git", "init")
	run(t, repoDir, "git", "config", "user.email", "test@test.com")
	run(t, repoDir, "git", "config", "user.name", "Test")
	run(t, repoDir, "git", "remote", "add", "origin", originDir)

	// Create an initial commit so HEAD exists.
	run(t, repoDir, "git", "commit", "--allow-empty", "-m", "initial")

	// Save and change to the repo dir.
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repoDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(origDir) })
	t.Cleanup(func() {
		p := paths.WithRoot(nmHome)
		_, _ = daemon.IsRunning(p)
		_ = daemon.Stop(p)
		// On Windows, the daemon may hold file locks briefly after stopping.
		if runtime.GOOS == "windows" {
			time.Sleep(500 * time.Millisecond)
		}
	})

	return repoDir
}

func writeMockClaude(t *testing.T, dir string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		path := filepath.Join(dir, "claude.bat")
		script := "@echo off\r\necho {\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"structured_output\":{\"findings\":[],\"summary\":\"clean\"}}\r\n"
		if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	path := filepath.Join(dir, "claude")
	script := `#!/bin/sh
printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"structured_output":{"findings":[],"summary":"clean"}}'
`
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func run(t *testing.T, dir string, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v failed: %v\n%s", name, args, err, out)
	}
}

func waitForDaemonRunning(t *testing.T, p *paths.Paths) {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if alive, _ := daemon.IsRunning(p); alive {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatal("daemon did not become responsive")
}

// chdir changes to the given directory and restores the original on cleanup.
func chdir(t *testing.T, dir string) {
	t.Helper()
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(origDir) })
}

func executeCmd(args ...string) (string, error) {
	cmd := newRootCmd()
	buf := new(bytes.Buffer)
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return buf.String(), err
}

func executeCmdWithContext(ctx context.Context, args ...string) (string, error) {
	cmd := newRootCmd()
	buf := new(bytes.Buffer)
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	cmd.SetArgs(args)
	cmd.SetContext(ctx)
	err := cmd.Execute()
	return buf.String(), err
}

func linkTestBinary(t *testing.T, binDir, name string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		dst := filepath.Join(binDir, name+".cmd")
		content := "@echo off\r\n" +
			"if /I \"%~n0\"==\"git\" (\r\n" +
			"  if \"%1\"==\"--version\" (\r\n" +
			"    echo git version 9.9.9\r\n" +
			"    exit /b 0\r\n" +
			"  )\r\n" +
			"  exit /b 1\r\n" +
			")\r\n" +
			"if /I \"%~n0\"==\"gh\" exit /b 0\r\n" +
			"if /I \"%~n0\"==\"claude\" exit /b 0\r\n" +
			"exit /b 1\r\n"
		if err := os.WriteFile(dst, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
		return dst
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(binDir, name)
	if err := os.Link(exe, dst); err == nil {
		return dst
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, 0o755); err != nil {
		t.Fatal(err)
	}
	return dst
}

func cleanupWorktree(t *testing.T, repoDir, wtDir string) {
	t.Helper()

	t.Cleanup(func() {
		_ = os.Chdir(repoDir)
		p := paths.WithRoot(os.Getenv("NM_HOME"))
		_ = daemon.Stop(p)
		if runtime.GOOS == "windows" {
			time.Sleep(500 * time.Millisecond)
		}
		if resolved, err := filepath.EvalSymlinks(wtDir); err == nil {
			wtDir = resolved
		}

		ctx := context.Background()
		var err error
		for attempt := 0; attempt < 5; attempt++ {
			err = git.WorktreeRemove(ctx, repoDir, wtDir)
			if err == nil || isMissingWorktreeError(err) {
				return
			}
			if runtime.GOOS != "windows" {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Fatalf("remove worktree %q: %v", wtDir, err)
	})
}

func isMissingWorktreeError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "is not a working tree")
}

func TestIsMissingWorktreeError(t *testing.T) {
	t.Parallel()

	if isMissingWorktreeError(nil) {
		t.Fatal("nil should not be treated as a missing worktree error")
	}

	err := errors.New("git worktree remove --force C:\\temp\\worktree: exit status 128: fatal: 'C:\\temp\\worktree' is not a working tree")
	if !isMissingWorktreeError(err) {
		t.Fatal("expected missing worktree error to be ignored during cleanup")
	}

	err = errors.New("git worktree remove failed: permission denied")
	if isMissingWorktreeError(err) {
		t.Fatal("unexpected error should not be treated as a missing worktree error")
	}
}

func makeSocketSafeTempDir(t *testing.T) string {
	t.Helper()

	base := os.TempDir()
	if runtime.GOOS != "windows" {
		base = "/tmp"
	}
	dir, err := os.MkdirTemp(base, "nmh-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// startTestDaemon starts an in-process daemon for integration tests.
func startTestDaemon(t *testing.T, p *paths.Paths, d *db.DB) {
	t.Helper()

	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}

	errCh := make(chan error, 1)

	go func() {
		errCh <- daemon.RunWithResources(p, d)
	}()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if alive, _ := daemon.IsRunning(p); alive {
			break
		}
		select {
		case err := <-errCh:
			t.Fatalf("daemon exited before becoming responsive: %v", err)
		default:
		}
		time.Sleep(10 * time.Millisecond)
	}
	if alive, _ := daemon.IsRunning(p); !alive {
		t.Fatal("daemon did not become responsive")
	}

	t.Cleanup(func() {
		_ = daemon.Stop(p)
		select {
		case <-errCh:
		case <-time.After(3 * time.Second):
			t.Error("daemon did not stop within 3s")
		}
	})
}
