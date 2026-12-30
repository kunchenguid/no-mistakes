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

func TestSelectWindowsPOSIXShell(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		available map[string]string
		want      string
		wantCalls []string
		wantErr   string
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
			name:      "skips the WSL System32 bash launcher",
			available: map[string]string{"bash": `C:\Windows\System32\bash.exe`},
			wantCalls: []string{"sh", "bash"},
			wantErr:   noWindowsPOSIXShellMessage,
		},
		{
			name:      "skips the WSL Sysnative bash launcher",
			available: map[string]string{"bash": `C:\Windows\Sysnative\bash.exe`},
			wantCalls: []string{"sh", "bash"},
			wantErr:   noWindowsPOSIXShellMessage,
		},
		{
			name:      "skips the WSL WindowsApps bash alias",
			available: map[string]string{"bash": `C:\Users\alice\AppData\Local\Microsoft\WindowsApps\bash.exe`},
			wantCalls: []string{"sh", "bash"},
			wantErr:   noWindowsPOSIXShellMessage,
		},
		{
			name:      "fails closed with guidance when neither shell exists",
			available: map[string]string{},
			wantCalls: []string{"sh", "bash"},
			wantErr:   noWindowsPOSIXShellMessage,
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
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("selectWindowsPOSIXShell error = %v, want %q", err, tt.wantErr)
				}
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
