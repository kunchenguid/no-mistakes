package steps

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/config"
)

// TestTestStep_DisposableSetupStaysOutOfTheBranch reproduces issue #1874 on
// both Test turns. The agent builds a disposable home where its prompt says and
// never cleans it up, so the only thing keeping it out of the branch is that the
// named directory is outside the worktree. The fix turn commits with
// `git add -A`, which is how the reported scratch was staged.
func TestTestStep_DisposableSetupStaysOutOfTheBranch(t *testing.T) {
	t.Parallel()
	dir, baseSHA, headSHA := setupGitRepo(t)

	var scratch string
	calls := 0
	ag := &mockAgent{
		name: "test",
		runFn: func(_ context.Context, opts agent.RunOpts) (*agent.Result, error) {
			calls++
			for _, want := range []string{
				"in this run's scratch directory, never in the worktree: " + scratch,
				"disposable files under this run's scratch directory " + scratch,
			} {
				if !strings.Contains(opts.Prompt, want) {
					t.Errorf("turn %d prompt missing %q:\n%s", calls, want, opts.Prompt)
				}
			}
			if info, err := os.Stat(scratch); err != nil || !info.IsDir() {
				t.Errorf("turn %d started without its scratch directory: %v", calls, err)
			}
			if calls == 1 {
				// The fix turn leaves a real fix, and tears its scratch down, so
				// the next turn must get the directory back.
				if err := os.WriteFile(filepath.Join(dir, "fix.txt"), []byte("fixed"), 0o644); err != nil {
					t.Error(err)
				}
				if err := os.RemoveAll(scratch); err != nil {
					t.Error(err)
				}
				return &agent.Result{Output: json.RawMessage(`{"summary":"fix it"}`)}, nil
			}
			home := filepath.Join(scratch, "home")
			if err := os.MkdirAll(home, 0o755); err != nil {
				t.Error(err)
			}
			if err := os.WriteFile(filepath.Join(home, "driver.sh"), []byte("#!/bin/sh"), 0o755); err != nil {
				t.Error(err)
			}
			return &agent.Result{Output: json.RawMessage(passingScenarioFindingsJSON)}, nil
		},
	}
	sctx := newTestContextWithDBRecords(t, ag, dir, baseSHA, headSHA, config.Commands{})
	sctx.Agent = agent.WithSteering(ag, sctx.EvidenceDir)
	scratch = sctx.ScratchDir
	sctx.Fixing = true
	sctx.PreviousFindings = `{"findings":[{"id":"test-1","severity":"error","description":"FAIL: TestFoo"}],"summary":"failed"}`

	if _, err := (&TestStep{}).Execute(sctx); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("agent turns = %d, want the fix turn and the evidence turn", calls)
	}
	if status := gitStatusPorcelain(t, dir); status != "" {
		t.Errorf("disposable setup reached the worktree: %q", status)
	}
	if files := gitCmd(t, dir, "diff", "--name-only", headSHA, "HEAD"); strings.TrimSpace(files) != "fix.txt" {
		t.Errorf("fix commit holds %q, want only fix.txt", files)
	}
}

func TestTestStep_RefusesToRunWithoutAScratchDir(t *testing.T) {
	t.Parallel()
	dir, baseSHA, headSHA := setupGitRepo(t)
	ag := &mockAgent{name: "test"}
	sctx := newTestContextWithDBRecords(t, ag, dir, baseSHA, headSHA, config.Commands{})
	sctx.ScratchDir = ""

	if _, err := (&TestStep{}).Execute(sctx); err == nil || !strings.Contains(err.Error(), "scratch dir is not configured") {
		t.Fatalf("err = %v, want a missing scratch dir error", err)
	}
	if len(ag.calls) != 0 {
		t.Fatalf("agent ran %d times with nowhere to put disposable setups", len(ag.calls))
	}
}
