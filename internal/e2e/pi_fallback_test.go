//go:build e2e && !windows

package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/types"
)

// A provider can reject Pi's request while the Pi process exits successfully.
func TestPiReportedFailureFallback(t *testing.T) {
	const badRequest = `400: {"message":"role 'developer' is not allowed","type":"invalid_request_error"}`
	for _, tc := range []struct {
		name, diagnostic           string
		toolRan, aborted, reviewer bool
	}{
		{name: "bad-request", diagnostic: badRequest},
		{name: "usage-limit", diagnostic: "429"},
		{name: "after-tool", diagnostic: badRequest, toolRan: true},
		{name: "after-tool-429", diagnostic: "429", toolRan: true},
		{name: "after-tool-quota", diagnostic: "quota exceeded", toolRan: true, reviewer: true},
		{name: "reviewer-quota", diagnostic: "quota exceeded", reviewer: true},
		{name: "aborted", diagnostic: "429", aborted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := NewHarness(t, SetupOpts{Agent: "pi"})
			pi := filepath.Join(h.BinDir, "pi")
			if err := os.Remove(pi); err != nil {
				t.Fatal(err)
			}
			diagnostic, err := json.Marshal(tc.diagnostic)
			if err != nil {
				t.Fatal(err)
			}
			reason := "error"
			if tc.aborted {
				reason = "aborted"
			}
			message := fmt.Sprintf(`{"role":"assistant","stopReason":"%s","errorMessage":%s}`, reason, diagnostic)
			wire := ""
			if tc.toolRan {
				wire = `{"type":"tool_execution_start","toolCallId":"call-1","toolName":"bash","args":{"command":"git status --short"}}` + "\n"
			}
			wire += `{"type":"message_end","message":` + message + "}\n" +
				`{"type":"agent_end","messages":[` + message + "]}\n"
			script := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo 1.5.2; exit; fi\necho '{\"agent\":\"pi\"}' >> \"$FAKEAGENT_LOG\"\ncat >/dev/null\nprintf '%s' " + shellQuote(wire) + "\n"
			if err := os.WriteFile(pi, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			config := fmt.Sprintf("agent: [pi, codex]\nagent_path_override:\n  pi: %s\n  codex: %s\n", pi, filepath.Join(h.BinDir, "codex"))
			if tc.reviewer {
				config += "review_agents:\n  reviewer:\n    agent: pi\n    fallback: [{agent: codex}]\n"
			}
			if err := os.WriteFile(filepath.Join(h.NMHome, "config.yaml"), []byte(config), 0o600); err != nil {
				t.Fatal(err)
			}
			if out, err := h.Run("init"); err != nil {
				t.Fatalf("init: %v\n%s", err, out)
			}
			const branch = "feature/pi-fallback"
			h.CommitChange(branch, "README.md", "# Pipeline example\n", "describe the example")
			out, err := h.Run("axi", "run", "--skip", "test,document,lint,push,pr,ci", "--intent", "Document the pipeline example")
			t.Logf("axi run:\n%s", out)
			run := h.WaitForRun(branch, 60*time.Second)
			logs, logErr := h.Run("axi", "logs", "--run", run.ID, "--step", "review", "--full")
			if logErr != nil {
				t.Fatalf("review logs: %v\n%s", logErr, logs)
			}
			t.Logf("axi logs (review):\n%s", logs)
			var piCalls, codexCalls int
			for _, inv := range h.AgentInvocations() {
				switch inv.Agent {
				case "pi":
					piCalls++
				case "codex":
					codexCalls++
				default:
					t.Fatalf("unexpected agent %q", inv.Agent)
				}
			}
			if tc.toolRan || tc.aborted {
				if run.Status != types.RunFailed || !strings.Contains(deref(run.Error), tc.diagnostic) || piCalls != 1 || codexCalls != 0 {
					t.Fatalf("expected one failed Pi turn and no replay, got %d Pi and %d Codex calls, %s: %s", piCalls, codexCalls, run.Status, deref(run.Error))
				}
				return
			}
			if piCalls == 0 || codexCalls != 1 {
				t.Fatalf("expected Pi followed by one Codex call, got %d Pi and %d Codex calls", piCalls, codexCalls)
			}
			if err != nil || run.Status != types.RunCompleted {
				t.Fatalf("expected Codex to complete the run, got %s: %s (%v)", run.Status, deref(run.Error), err)
			}
			if !strings.Contains(logs, "falling back to codex") {
				t.Fatalf("review logs did not announce the fallback:\n%s", logs)
			}
		})
	}
}
