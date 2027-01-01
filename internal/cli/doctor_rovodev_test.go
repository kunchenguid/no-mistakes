package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/telemetry"
)

// TestDoctorFindsRovoDevThroughTheRovoCLI runs `no-mistakes doctor` with only
// the Rovo CLI on PATH: no acli and no other agent. Both the rovodev row and
// gate validation must find Rovo Dev through `rovo`.
func TestDoctorFindsRovoDevThroughTheRovoCLI(t *testing.T) {
	restore := telemetry.SetDefaultForTesting(&telemetryRecorder{})
	defer restore()

	t.Setenv("NM_HOME", t.TempDir())
	binDir := t.TempDir()
	rovoPath := filepath.Join(binDir, "rovo")
	contents := []byte("#!/bin/sh\nexit 0\n")
	if runtime.GOOS == "windows" {
		rovoPath += ".cmd"
		contents = []byte("@echo off\r\nexit /b 0\r\n")
	}
	if err := os.WriteFile(rovoPath, contents, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	// git is not on PATH either, so doctor reports a failed check; only the
	// agent lines matter here.
	out, _ := executeCmd("doctor")
	t.Logf("rendered `no-mistakes doctor` report:\n%s", out)

	var row string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "rovodev ") && !strings.Contains(line, "gate validation") {
			row = line
		}
	}
	if !strings.Contains(row, rovoPath) {
		t.Errorf("rovodev row = %q, want it to show %q", row, rovoPath)
	}
	if !strings.Contains(out, "rovodev is runnable") {
		t.Errorf("gate validation did not resolve rovodev through rovo:\n%s", out)
	}
}
