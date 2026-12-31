package steps

import (
	"context"
	"runtime"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/runenv"
)

// TestStepSubprocessesCarryTheRunMarker: the daemon attributes a detached child
// of these commands to its run by the marker.
func TestStepSubprocessesCarryTheRunMarker(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("job objects contain the process tree")
	}
	t.Setenv(runenv.RunIDVar, "outer-run")
	sctx := &pipeline.StepContext{Ctx: context.Background(), WorkDir: t.TempDir(), Run: &db.Run{ID: "this-run"}}
	const script = "sh -c 'printf %s \"$" + runenv.RunIDVar + "\"'"
	if out, code, err := runStepShellCommand(sctx, script); err != nil || code != 0 || out != "this-run" {
		t.Fatalf("configured command marker = %q (exit %d, %v), want this-run", out, code, err)
	}
	out, err := stepCmd(sctx, "sh", "-c", script).Output()
	if err != nil || strings.TrimSpace(string(out)) != "this-run" {
		t.Fatalf("step command marker = %q (%v), want this-run", out, err)
	}
}
