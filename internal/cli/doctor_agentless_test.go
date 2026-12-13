package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/telemetry"
)

func TestDoctorReportsGateCannotValidateWithoutAgent(t *testing.T) {
	restore := telemetry.SetDefaultForTesting(&telemetryRecorder{})
	defer restore()

	t.Setenv("NM_HOME", t.TempDir())
	binDir := t.TempDir()
	writeDoctorGitBinary(t, binDir)
	t.Setenv("PATH", binDir)

	out, err := executeCmd("doctor")
	if err != nil {
		t.Fatalf("doctor failed: %v\n%s", err, out)
	}
	for _, want := range []string{"gate validation", "no runnable agent", "gate cannot validate", "some checks failed"} {
		if !strings.Contains(out, want) {
			t.Errorf("doctor output should contain %q, got:\n%s", want, out)
		}
	}
}

func TestDoctorAcceptsConfiguredACPBridge(t *testing.T) {
	restore := telemetry.SetDefaultForTesting(&telemetryRecorder{})
	defer restore()

	nmHome := t.TempDir()
	t.Setenv("NM_HOME", nmHome)
	if err := os.WriteFile(filepath.Join(nmHome, "config.yaml"), []byte("agent: acp:gemini\n"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	binDir := t.TempDir()
	writeDoctorGitBinary(t, binDir)
	writeDoctorStubBinary(t, binDir, "acpx")
	t.Setenv("PATH", binDir)

	out, err := executeCmd("doctor")
	if err != nil {
		t.Fatalf("doctor failed: %v\n%s", err, out)
	}
	for _, want := range []string{"acpx", "gate validation", "acp:gemini is runnable"} {
		if !strings.Contains(out, want) {
			t.Errorf("doctor output should contain %q, got:\n%s", want, out)
		}
	}
	if strings.Contains(out, "some checks failed") {
		t.Errorf("doctor should accept configured ACP bridge, got:\n%s", out)
	}
}

func TestDoctorDetectsGHMissingAPISlurpSupport(t *testing.T) {
	restore := telemetry.SetDefaultForTesting(&telemetryRecorder{})
	defer restore()

	t.Setenv("NM_HOME", t.TempDir())
	binDir := t.TempDir()
	writeDoctorGitBinary(t, binDir)
	writeDoctorStubBinary(t, binDir, "gh")
	t.Setenv("PATH", binDir)

	out, err := executeCmd("doctor")
	if err != nil {
		t.Fatalf("doctor failed: %v\n%s", err, out)
	}
	// Assert the specific failure diagnostic, not just "gh"/"--slurp": the
	// success message ("gh ... (api --slurp supported)") contains both of
	// those too, so a broken check that reports success would pass a looser
	// assertion. The stub's path is part of the diagnostic so an operator can
	// tell which binary is too old.
	if !strings.Contains(out, "missing required gh api --slurp support") {
		t.Errorf("doctor output should report gh missing --slurp support, got:\n%s", out)
	}
	stubName := "gh"
	if runtime.GOOS == "windows" {
		stubName += ".cmd"
	}
	if !strings.Contains(out, filepath.Join(binDir, stubName)) {
		t.Errorf("doctor output should name the too-old gh binary %q, got:\n%s",
			filepath.Join(binDir, stubName), out)
	}
}

func writeDoctorGitBinary(t *testing.T, dir string) {
	t.Helper()
	name := "git"
	contents := "#!/bin/sh\necho 'git version test'\n"
	if runtime.GOOS == "windows" {
		name = "git.cmd"
		contents = "@echo off\r\necho git version test\r\n"
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
}

func writeDoctorStubBinary(t *testing.T, dir, base string) {
	t.Helper()
	name := base
	contents := "#!/bin/sh\nexit 0\n"
	if runtime.GOOS == "windows" {
		name += ".cmd"
		contents = "@echo off\r\nexit /b 0\r\n"
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o755); err != nil {
		t.Fatalf("write fake %s: %v", base, err)
	}
}

// A gh that cannot answer `api --help` (a wrapper script, a stub, a broken
// install) proves nothing about --slurp support. Reporting that as a failed
// check made doctor fail on healthy machines, which is what the e2e harness's
// stub gh exposed.
func TestDoctorTreatsUnrunnableGHProbeAsHealthy(t *testing.T) {
	restore := telemetry.SetDefaultForTesting(&telemetryRecorder{})
	defer restore()

	t.Setenv("NM_HOME", t.TempDir())
	binDir := t.TempDir()
	writeDoctorGitBinary(t, binDir)
	writeDoctorFailingProbeBinary(t, binDir, "gh")
	t.Setenv("PATH", binDir)

	out, err := executeCmd("doctor")
	if err != nil {
		t.Fatalf("doctor failed: %v\n%s", err, out)
	}
	// Scope the assertion to the gh row: other checks in this fixture (no
	// runnable agent) are expected to fail, and must not mask the gh verdict.
	if strings.Contains(out, "missing required gh api --slurp support") {
		t.Errorf("an unrunnable gh probe must not be reported as missing --slurp, got:\n%s", out)
	}
	if !strings.Contains(out, "could not verify api --slurp support") {
		t.Errorf("doctor should say the probe could not run, got:\n%s", out)
	}
}

// writeDoctorFailingProbeBinary writes a stub that exits non-zero for every
// invocation, standing in for a gh that does not implement `api --help`.
func writeDoctorFailingProbeBinary(t *testing.T, dir, base string) {
	t.Helper()
	name := base
	contents := "#!/bin/sh\nexit 1\n"
	if runtime.GOOS == "windows" {
		name += ".cmd"
		contents = "@echo off\r\nexit /b 1\r\n"
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o755); err != nil {
		t.Fatalf("write failing fake %s: %v", base, err)
	}
}
