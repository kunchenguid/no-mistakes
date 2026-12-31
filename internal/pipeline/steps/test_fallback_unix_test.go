//go:build !windows

package steps

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// codexTestProvider runs the real codex adapter over a fixture that reports
// first and exits 1 with stderr, then answers every later call with next.
func codexTestProvider(t *testing.T, first, stderr, next string) agent.Agent {
	t.Helper()
	dir := t.TempDir()
	event := func(name, report string) string {
		line, err := json.Marshal(map[string]any{
			"type": "item.completed",
			"item": map[string]string{"type": "agent_message", "text": report},
		})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, append(line, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	called := filepath.Join(dir, "called")
	script := "#!/bin/sh\ncat >/dev/null\nif [ -e '" + called + "' ]; then cat '" + event("next", next) + "'; exit 0; fi\n" +
		": > '" + called + "'\ncat '" + event("first", first) + "'\necho '" + stderr + "' >&2\nexit 1\n"
	bin := filepath.Join(dir, "codex")
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	ag, err := agent.New(types.AgentCodex, bin, nil)
	if err != nil {
		t.Fatal(err)
	}
	return ag
}

func TestTestAnalyzerFallbackKeepsNativeReportThatBreaksTheSchema(t *testing.T) {
	graded := fallbackReport("go", oracle, "")
	for name, first := range map[string]string{
		"scenario without reason": fallbackReport("inconclusive", strings.Replace(nativeGap, `,"reason":"missing account"`, "", 1), question),
		"finding without action":  fallbackReport("inconclusive", nativeGap, strings.Replace(question, `"action":"ask-user",`, "", 1)),
	} {
		t.Run(name, func(t *testing.T) {
			ag := agent.NewFallback([]agent.Agent{
				codexTestProvider(t, first, "agent exited with active owned children", graded),
				testProvider("replacement", graded, nil),
			})
			got, err := runTestAnalyzer(&pipeline.StepContext{Ctx: t.Context(), Agent: ag}, "gather evidence")
			if err != nil {
				t.Fatal(err)
			}
			if got.Verdict != "inconclusive" || !hasAskUserFinding(got, "codex attempt 1", "Should native launch require consent?") {
				t.Fatalf("schema slip hid the question: %+v", got)
			}
		})
	}
}

func TestTestAnalyzerSameProviderRetryCarriesNothing(t *testing.T) {
	ag := codexTestProvider(t, fallbackReport("inconclusive", nativeGap, question), "connection reset", fallbackReport("go", oracle, ""))
	attempts := 0
	counted := &mockAgent{name: "codex", runFn: func(ctx context.Context, opts agent.RunOpts) (*agent.Result, error) {
		observe := opts.OnAttempt
		opts.OnAttempt = func(a agent.Attempt) { attempts++; observe(a) }
		return ag.Run(ctx, opts)
	}}
	got, err := runTestAnalyzer(&pipeline.StepContext{Ctx: t.Context(), Agent: counted}, "gather evidence")
	if err != nil || attempts != 2 {
		t.Fatalf("attempts = %d, err %v", attempts, err)
	}
	if got.Verdict != "go" || len(got.Items) != 0 || len(got.Scenarios) != 1 {
		t.Fatalf("a single provider's retry changed the accepted report: %+v", got)
	}
}
