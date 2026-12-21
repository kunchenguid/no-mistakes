package eval

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/types"
)

func TestReplayRefusesScrubbingItsIsolatedRoot(t *testing.T) {
	ctx := context.Background()
	p, database, run, _, _ := setupCapturedRun(t, ctx)
	defer database.Close()
	t.Setenv("NM_HOME", p.Root())
	store, err := Open(p.EvalDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := Capture(ctx, store, p, database, run.ID); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "candidate-started")
	t.Setenv("START_MARKER", marker)
	for _, name := range []string{"claude", "opencode"} {
		bin := name
		script := "#!/bin/sh\ntouch \"$START_MARKER\"\nexit 1\n"
		if runtime.GOOS == "windows" {
			bin += ".cmd"
			script = "@echo off\r\necho started>\"%START_MARKER%\"\r\nexit /b 1\r\n"
		}
		if err := os.WriteFile(filepath.Join(dir, bin), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	variables := []string{"NM_HOME"}
	if runtime.GOOS == "windows" {
		variables = append(variables, "nm_home")
	}
	for _, variable := range variables {
		if err := os.WriteFile(p.ConfigFile(), []byte("agent_env_scrub: {enabled: true, variables: ["+variable+"]}"), 0600); err != nil {
			t.Fatal(err)
		}
		for _, name := range []types.AgentName{types.AgentClaude, types.AgentOpenCode} {
			model := "test"
			if name == types.AgentOpenCode {
				model = "openai/test"
			}
			_, evaluations, err := Replay(ctx, store, ReplayOptions{Set: "all", Candidate: Candidate{Agent: name, Model: model}, Repeats: 2})
			if err == nil || len(evaluations) != 2 {
				t.Fatalf("expected two refused replays: %v", err)
			}
			for _, result := range evaluations {
				if result.Status != "failed" || !strings.Contains(result.Error, "NM_HOME") || !strings.Contains(result.Error, "replay isolation") {
					t.Fatalf("unexpected refusal: %+v", result)
				}
			}
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("candidate launched despite isolation conflict: %v", err)
	}
}
