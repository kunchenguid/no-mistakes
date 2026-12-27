//go:build windows

package steps

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func requireWindowsTestPOSIXShell(t *testing.T) string {
	t.Helper()
	shell, err := selectWindowsPOSIXShell(exec.LookPath, os.Getenv("PATH"))
	if err != nil {
		t.Skipf("no Windows POSIX shell available for this integration test: %v", err)
	}
	return shell
}

func TestSelectWindowsPOSIXShell_ContinuesPastWSL(t *testing.T) {
	system32 := filepath.Join(t.TempDir(), "System32")
	if err := os.Mkdir(system32, 0o755); err != nil {
		t.Fatal(err)
	}
	nativeDir := t.TempDir()
	want := filepath.Join(nativeDir, "bash.exe")
	// The selector only resolves paths; neither fixture should be executed.
	for _, path := range []string{filepath.Join(system32, "bash.exe"), want} {
		if err := os.WriteFile(path, nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", strings.Join([]string{system32, nativeDir}, string(os.PathListSeparator)))
	t.Setenv("PATHEXT", ".EXE")
	t.Setenv("NoDefaultCurrentDirectoryInExePath", "1")

	got, err := selectWindowsPOSIXShell(exec.LookPath, os.Getenv("PATH"))
	if err != nil || got != want {
		t.Fatalf("selectWindowsPOSIXShell = %q, %v; want %q", got, err, want)
	}
}

func TestRunShellCommandWithEnv_UsesPosixShellAndIgnoresUserShell(t *testing.T) {
	requireWindowsTestPOSIXShell(t)
	workDir := t.TempDir()
	marker := filepath.Join(t.TempDir(), "user-shell-used")
	shellPath := filepath.Join(t.TempDir(), "fake-shell.cmd")
	script := "@echo off\r\n> \"%USER_SHELL_MARKER%\" echo used\r\nexit /b 99\r\n"
	if err := os.WriteFile(shellPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", shellPath)
	t.Setenv("USER_SHELL_MARKER", marker)

	output, exitCode, err := runShellCommandWithEnv(context.Background(), workDir, []string{"STEP_SPECIAL=from-step"}, `printf '%s' "$STEP_SPECIAL"`)
	if err != nil {
		t.Fatal(err)
	}
	if exitCode != 0 {
		t.Fatalf("exitCode = %d", exitCode)
	}
	if strings.TrimSpace(output) != "from-step" {
		t.Fatalf("output = %q", output)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("expected SHELL and its cmd.exe script to be ignored")
	}
}

func TestRunShellCommandWithEnv_FailsClosedWithoutPosixShell(t *testing.T) {
	// A cmd.exe builtin would pass if we fell back to cmd.exe. Clearing PATH
	// must instead produce guidance, because the trusted command cannot be run
	// through a POSIX shell.
	t.Setenv("PATH", t.TempDir())

	output, exitCode, err := runShellCommandWithEnv(context.Background(), t.TempDir(), nil, "echo should-not-run")
	if err == nil {
		t.Fatal("expected missing POSIX shell to fail closed")
	}
	if exitCode != -1 {
		t.Fatalf("exitCode = %d, want -1 when no shell starts", exitCode)
	}
	if output != "" {
		t.Fatalf("output = %q, want no output when no shell starts", output)
	}
	for _, want := range []string{"no usable POSIX shell", "Git for Windows", "sh or bash", "PATH"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to contain %q", err, want)
		}
	}
}

func TestRunShellCommandWithEnv_RunsTheReportedPosixScriptCommand(t *testing.T) {
	shell := requireWindowsTestPOSIXShell(t)
	dir := t.TempDir()
	for _, name := range []string{"bin", "tests"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "fm-lint.sh"), []byte("#!/bin/sh\necho fm-lint-ran\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tests", "fm-pi-primary-types.test.sh"), []byte("#!/bin/sh\necho types-ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Git for Windows' shell maps the POSIX executable bit through its chmod.
	setup := exec.Command(shell, "-c", "chmod +x bin/fm-lint.sh tests/fm-pi-primary-types.test.sh")
	setup.Dir = dir
	if out, err := setup.CombinedOutput(); err != nil {
		t.Fatalf("set up executable scripts: %v: %s", err, out)
	}

	output, exitCode, err := runShellCommandWithEnv(context.Background(), dir, nil, "bin/fm-lint.sh && bash tests/fm-pi-primary-types.test.sh")
	if err != nil {
		t.Fatal(err)
	}
	if exitCode != 0 {
		t.Fatalf("exitCode = %d, output = %q", exitCode, output)
	}
	for _, want := range []string{"fm-lint-ran", "types-ok"} {
		if !strings.Contains(output, want) {
			t.Errorf("output = %q, want it to contain %q", output, want)
		}
	}
}
