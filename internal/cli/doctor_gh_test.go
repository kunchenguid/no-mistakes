package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/telemetry"
)

func TestDoctorChecksGitHubPaginationOnPath(t *testing.T) {
	restore := telemetry.SetDefaultForTesting(&telemetryRecorder{})
	defer restore()

	t.Setenv("NM_HOME", t.TempDir())
	bin := t.TempDir()
	writeDoctorGitBinary(t, bin)
	writeDoctorStubBinary(t, bin, "codex")
	capable := t.TempDir()
	gh := "gh"
	// Only the local help invocation may succeed. A request with an endpoint fails.
	script := "#!/bin/sh\n[ \"$*\" = 'api --paginate --slurp --help' ] || exit 1\n"
	if runtime.GOOS == "windows" {
		gh += ".cmd"
		script = "@echo off\r\nif not \"%*\"==\"api --paginate --slurp --help\" exit /b 1\r\nexit /b 0\r\n"
	}
	path := filepath.Join(capable, gh)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	older := t.TempDir()
	writeDoctorFailingBinary(t, older, "gh")

	for _, tt := range []struct {
		name   string
		dirs   []string
		want   []string
		failed bool
	}{
		{"missing", nil, []string{"optional, needed for PR/CI"}, false},
		{"older shadows capable", []string{older, capable}, []string{filepath.Join(older, gh), "--slurp", "PATH"}, true},
		{"capable first", []string{capable, older}, []string{path}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("PATH", strings.Join(append([]string{bin}, tt.dirs...), string(os.PathListSeparator)))
			out, err := executeCmd("doctor")
			if err != nil {
				t.Fatalf("doctor failed: %v\n%s", err, out)
			}
			for _, want := range tt.want {
				if !strings.Contains(out, want) {
					t.Errorf("missing %q in doctor output:\n%s", want, out)
				}
			}
			if strings.Contains(out, "some checks failed") != tt.failed {
				t.Errorf("unexpected health result:\n%s", out)
			}
		})
	}
}
