package steps

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/runenv"
	"github.com/kunchenguid/no-mistakes/internal/shellenv"
)

func TestStepShellCommandRegistersTheRunGroup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("job objects contain the process tree")
	}
	t.Setenv(runenv.RunIDVar, "outer-run")
	dir := t.TempDir()
	ready := filepath.Join(dir, "shell-pid")
	ctx, cancel := context.WithCancel(context.Background())
	sctx := &pipeline.StepContext{Ctx: ctx, WorkDir: dir, Run: &db.Run{ID: "this-run"}, Env: []string{"NM_TEST_GROUP_READY=" + ready}}
	done := make(chan struct{})
	go func() {
		_, _, _ = runStepShellCommand(sctx, `printf '%s' $$ > "$NM_TEST_GROUP_READY"; while :; do sleep 1; done`)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("configured command did not stop")
		}
	})
	pid := 0
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(ready); err == nil {
			pid, _ = strconv.Atoi(string(data))
			if pid > 0 && slices.Contains(shellenv.RunGroups("this-run"), pid) {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid == 0 {
		t.Fatal("configured shell did not become ready")
	}
	if groups := shellenv.RunGroups("this-run"); !slices.Contains(groups, pid) {
		t.Fatalf("run groups=%v; want configured shell %d", groups, pid)
	}
	if groups := shellenv.RunGroups("outer-run"); slices.Contains(groups, pid) {
		t.Fatalf("configured shell %d was assigned to the inherited run", pid)
	}
}

func TestStepRawCommandKeepsTheAmbientRunMarker(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a Unix shell")
	}
	t.Setenv(runenv.RunIDVar, "outer-run")
	sctx := &pipeline.StepContext{Ctx: context.Background(), WorkDir: t.TempDir(), Run: &db.Run{ID: "this-run"}}
	out, err := stepCmd(sctx, "sh", "-c", `printf '%s' "$NO_MISTAKES_RUN_ID"`).Output()
	if err != nil || string(out) != "outer-run" {
		t.Fatalf("raw command replaced its ambient marker: %q, %v", out, err)
	}
}

func TestStepGitTreeRegistersTheRunGroup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("job objects contain the process tree")
	}
	t.Setenv(runenv.RunIDVar, "outer-run")
	remote := hangingGitRemote(t)
	ctx, cancel := context.WithCancel(context.Background())
	sctx := &pipeline.StepContext{Ctx: ctx, WorkDir: t.TempDir(), Run: &db.Run{ID: "git-tree-run"}}
	done := make(chan struct{})
	go func() {
		_, _ = stepGitRunTree(sctx, "ls-remote", remote)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("tree-managed Git did not stop")
		}
	})
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if groups := shellenv.RunGroups("git-tree-run"); len(groups) == 1 {
			return
		}
		select {
		case <-done:
			t.Fatal("tree-managed Git exited before registering its run group")
		default:
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("tree-managed Git did not register its run group")
}
