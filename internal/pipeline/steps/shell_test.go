package steps

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRunShellCommandWithEnv_UsesShAndIgnoresUserShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX SHELL-variable coverage; Windows coverage is in shell_windows_test.go")
	}
	workDir := t.TempDir()
	marker := filepath.Join(t.TempDir(), "user-shell-used")
	shellPath := filepath.Join(t.TempDir(), "bash")
	script := "#!/bin/sh\nprintf used > \"$USER_SHELL_MARKER\"\nexit 99\n"
	if err := os.WriteFile(shellPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", shellPath)
	t.Setenv("USER_SHELL_MARKER", marker)

	output, exitCode, err := runShellCommandWithEnv(context.Background(), workDir, []string{"STEP_SPECIAL=from-step"}, "printf %s \"$STEP_SPECIAL\"")
	if err != nil {
		t.Fatal(err)
	}
	if exitCode != 0 {
		t.Fatalf("exitCode = %d", exitCode)
	}
	if output != "from-step" {
		t.Fatalf("output = %q", output)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("expected custom user shell to be ignored")
	}
}

func requireWindowsPOSIXShellGuidance(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected no usable Windows POSIX shell error")
	}
	if strings.TrimSpace(err.Error()) == "" {
		t.Fatal("expected non-empty Windows POSIX shell guidance")
	}
	for _, want := range []string{"Git for Windows", "sh.exe", "bash", "PATH"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want actionable guidance containing %q", err, want)
		}
	}
}

func TestSelectWindowsPOSIXShell(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		available map[string]string
		want      string
		wantCalls []string
		wantErr   bool
	}{
		{
			name:      "prefers sh over bash",
			available: map[string]string{"sh": `D:\Git\bin\sh.exe`, "bash": `D:\Git\bin\bash.exe`},
			want:      `D:\Git\bin\sh.exe`,
			wantCalls: []string{"sh"},
		},
		{
			name:      "falls back to bash when sh is missing",
			available: map[string]string{"bash": `D:\Git\bin\bash.exe`},
			want:      `D:\Git\bin\bash.exe`,
			wantCalls: []string{"sh", "bash"},
		},
		{
			name:      "skips a sh script shim and falls back to bash",
			available: map[string]string{"sh": `C:\tools\sh.cmd`, "bash": `D:\Git\bin\bash.exe`},
			want:      `D:\Git\bin\bash.exe`,
			wantCalls: []string{"sh", "bash"},
		},
		{
			name:      "skips a bash batch shim",
			available: map[string]string{"bash": `C:\tools\bash.bat`},
			wantCalls: []string{"sh", "bash"},
			wantErr:   true,
		},
		{
			name:      "skips the WSL System32 bash launcher",
			available: map[string]string{"bash": `C:\Windows\System32\bash.exe`},
			wantCalls: []string{"sh", "bash"},
			wantErr:   true,
		},
		{
			name:      "skips the WSL Sysnative bash launcher",
			available: map[string]string{"bash": `C:\Windows\Sysnative\bash.exe`},
			wantCalls: []string{"sh", "bash"},
			wantErr:   true,
		},
		{
			name:      "skips the WSL WindowsApps bash alias",
			available: map[string]string{"bash": `C:\Users\alice\AppData\Local\Microsoft\WindowsApps\bash.exe`},
			wantCalls: []string{"sh", "bash"},
			wantErr:   true,
		},
		{
			name:      "fails closed with guidance when neither shell exists",
			available: map[string]string{},
			wantCalls: []string{"sh", "bash"},
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls []string
			lookup := func(name string) (string, error) {
				calls = append(calls, name)
				if path, ok := tt.available[name]; ok {
					return path, nil
				}
				return "", os.ErrNotExist
			}

			got, err := selectWindowsPOSIXShell(lookup, "")
			if strings.Join(calls, ",") != strings.Join(tt.wantCalls, ",") {
				t.Fatalf("lookup calls = %v, want %v", calls, tt.wantCalls)
			}
			if tt.wantErr {
				requireWindowsPOSIXShellGuidance(t, err)
				if got != "" {
					t.Fatalf("selectWindowsPOSIXShell path = %q, want empty on error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("selectWindowsPOSIXShell error = %v", err)
			}
			if got != tt.want {
				t.Fatalf("selectWindowsPOSIXShell = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSelectWindowsPOSIXShell_ContinuesPastRejectedPathCandidates(t *testing.T) {
	shimDir := t.TempDir()
	wslDir := filepath.Join(t.TempDir(), "Microsoft", "WindowsApps")
	nativeDir := t.TempDir()
	pathEnv := strings.Join([]string{shimDir, wslDir, nativeDir}, string(os.PathListSeparator))
	shimPath := filepath.Join(shimDir, "bash.cmd")
	wslPath := filepath.Join(wslDir, "bash.exe")
	nativePath := filepath.Join(nativeDir, "bash.exe")
	lookup := func(name string) (string, error) {
		switch name {
		case "bash":
			return shimPath, nil
		case filepath.Join(wslDir, "bash.exe"):
			return wslPath, nil
		case filepath.Join(nativeDir, "bash.exe"):
			return nativePath, nil
		default:
			return "", os.ErrNotExist
		}
	}

	got, err := selectWindowsPOSIXShell(lookup, pathEnv)
	if err != nil || got != nativePath {
		t.Fatalf("selectWindowsPOSIXShell = %q, %v; want %q", got, err, nativePath)
	}
}
