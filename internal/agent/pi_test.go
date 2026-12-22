package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/runenv"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

func TestPiAgent_BuildArgs(t *testing.T) {
	pa := &piAgent{bin: "pi"}
	args := pa.buildArgs(nil)

	expected := []string{"--mode", "json", "--no-session"}

	if len(args) != len(expected) {
		t.Fatalf("expected %d args, got %d: %v", len(expected), len(args), args)
	}
	for i, want := range expected {
		if args[i] != want {
			t.Errorf("arg[%d]: expected %q, got %q", i, want, args[i])
		}
	}
}

func TestPiAgent_BuildArgs_DurableSession(t *testing.T) {
	pa := &piAgent{bin: "pi"}
	started := pa.buildArgs(&SessionRef{})
	if got, want := strings.Join(started, " "), "--mode json"; got != want {
		t.Fatalf("durable-session args = %q, want %q", got, want)
	}

	const sessionID = "019ff2f3-5f31-744b-90b8-679074ff7686"
	resumed := pa.buildArgs(&SessionRef{ID: sessionID})
	if got, want := strings.Join(resumed, " "), "--mode json --session "+sessionID; got != want {
		t.Fatalf("resume args = %q, want %q", got, want)
	}
}

func TestPiAgent_BuildArgs_PrependsExtraArgs(t *testing.T) {
	pa := &piAgent{bin: "pi", extraArgs: []string{"--provider", "google"}}
	args := pa.buildArgs(nil)

	expected := []string{"--provider", "google", "--mode", "json", "--no-session"}

	if len(args) != len(expected) {
		t.Fatalf("expected %d args, got %d: %v", len(expected), len(args), args)
	}
	for i, want := range expected {
		if args[i] != want {
			t.Errorf("arg[%d]: expected %q, got %q", i, want, args[i])
		}
	}
}

func TestPiAgent_BuildArgs_OptOutAddsNoContextFiles(t *testing.T) {
	pa := &piAgent{bin: "pi", extraArgs: []string{"--system-prompt"}, disableProjectSettings: true}
	args := pa.buildArgs(nil)
	expected := []string{"--no-context-files", "--system-prompt", "--mode", "json", "--no-session"}
	if len(args) != len(expected) {
		t.Fatalf("expected %d args, got %d: %v", len(expected), len(args), args)
	}
	for i, want := range expected {
		if args[i] != want {
			t.Errorf("arg[%d]: expected %q, got %q", i, want, args[i])
		}
	}
}

func TestPiAgent_BuildArgs_OptOutDoesNotDuplicateNoContextFiles(t *testing.T) {
	pa := &piAgent{bin: "pi", extraArgs: []string{"--provider", "google", "-nc"}, disableProjectSettings: true}
	args := pa.buildArgs(nil)
	expected := []string{"-nc", "--provider", "google", "--mode", "json", "--no-session"}
	if len(args) != len(expected) {
		t.Fatalf("expected %d args, got %d: %v", len(expected), len(args), args)
	}
	for i, want := range expected {
		if args[i] != want {
			t.Errorf("arg[%d]: expected %q, got %q", i, want, args[i])
		}
	}
}

func TestPiAgent_BuildArgs_OptOutPreservesNoContextFilesOptionValue(t *testing.T) {
	pa := &piAgent{bin: "pi", extraArgs: []string{"--system-prompt", "-nc"}, disableProjectSettings: true}
	args := pa.buildArgs(nil)
	expected := []string{"--no-context-files", "--system-prompt", "-nc", "--mode", "json", "--no-session"}
	if len(args) != len(expected) {
		t.Fatalf("expected %d args, got %d: %v", len(expected), len(args), args)
	}
	for i, want := range expected {
		if args[i] != want {
			t.Errorf("arg[%d]: expected %q, got %q", i, want, args[i])
		}
	}
}

func TestPiAgent_NeutralizesGateInstructions(t *testing.T) {
	if NeutralizesGateInstructions(&piAgent{bin: "pi"}) {
		t.Error("pi must not report neutralized without the opt-out")
	}
	if !NeutralizesGateInstructions(&piAgent{bin: "pi", disableProjectSettings: true}) {
		t.Error("pi must report neutralized under the opt-out")
	}
}

func TestNewWithOptions_PiCombinesNeutralizationAndRunEnvironment(t *testing.T) {
	t.Setenv("GH_TOKEN", "ambient-token")

	created, err := NewWithOptions(types.AgentPi, "pi", nil, Options{
		DisableProjectSettings: true,
		Environment: runenv.Overlay{
			Set:   map[string]string{"GH_CONFIG_DIR": "/profiles/personal"},
			Unset: []string{"GH_TOKEN"},
		},
	})
	if err != nil {
		t.Fatalf("NewWithOptions: %v", err)
	}
	pa, ok := created.(*piAgent)
	if !ok {
		t.Fatalf("agent type = %T, want *piAgent", created)
	}
	if !pa.NeutralizesGateInstructions() {
		t.Fatal("Pi lost project-instruction neutralization")
	}

	resolved := resolveAgentEnv(pa.gitSafeEnv("/work/dir"))
	if got := resolved["GH_CONFIG_DIR"]; got != "/profiles/personal" {
		t.Fatalf("GH_CONFIG_DIR = %q, want /profiles/personal", got)
	}
	if _, ok := resolved["GH_TOKEN"]; ok {
		t.Fatal("GH_TOKEN remained in Pi environment")
	}
}

func TestPiAgent_BuildPromptNamesOutputTool(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"summary":{"type":"string"}},"required":["summary"]}`)
	prompt := buildPiPrompt("do a thing", schema, true)
	if !strings.Contains(prompt, "do a thing") {
		t.Errorf("prompt missing user prompt: %s", prompt)
	}
	if !strings.Contains(prompt, "no-mistakes final output contract") {
		t.Errorf("prompt missing contract header: %s", prompt)
	}
	if !strings.Contains(prompt, "calling no_mistakes_output") {
		t.Errorf("prompt missing output tool: %s", prompt)
	}
	if strings.Contains(prompt, `"properties"`) {
		t.Errorf("schema must be a tool declaration, not prompt-only: %s", prompt)
	}
}

func TestPiAgent_BuildPromptInlinesSchemaWithoutStrictOutput(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"summary":{"type":"string"}},"required":["summary"]}`)
	prompt := buildPiPrompt("do a thing", schema, false)
	if !strings.Contains(prompt, "no-mistakes final output contract") || !strings.Contains(prompt, `"summary"`) {
		t.Errorf("prompt path must inline the schema: %s", prompt)
	}
	if strings.Contains(prompt, "no_mistakes_output") {
		t.Errorf("prompt path must not name the absent output tool: %s", prompt)
	}
}

func TestPiAgent_BuildPromptOmitsContractWhenSchemaEmpty(t *testing.T) {
	for _, strict := range []bool{true, false} {
		if prompt := buildPiPrompt("do a thing", nil, strict); prompt != "do a thing" {
			t.Errorf("expected raw prompt when no schema, got: %q", prompt)
		}
	}
}

func writeFakePi(t *testing.T, dir, posixScript, windowsScript string) string {
	t.Helper()

	name := "pi"
	script := posixScript
	if runtime.GOOS == "windows" {
		name = "pi.cmd"
		script = windowsScript
	}

	bin := filepath.Join(dir, name)
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake pi: %v", err)
	}
	return bin
}

func TestPiAgent_RunOptOutPassesNoContextFilesToCLI(t *testing.T) {
	workDir := t.TempDir()
	bin := writeFakePi(t, t.TempDir(), `#!/bin/sh
printf '%s\n' "$*" > pi-argv.txt
cat > /dev/null
printf '%s\n' '{"type":"agent_end","messages":[{"role":"assistant","content":[{"type":"text","text":"ok"}]}]}'
`, strings.Join([]string{
		"@echo off",
		"echo %* > pi-argv.txt",
		"more > nul",
		"echo {\"type\":\"agent_end\",\"messages\":[{\"role\":\"assistant\",\"content\":[{\"type\":\"text\",\"text\":\"ok\"}]}]}",
	}, "\r\n"))

	pa := &piAgent{
		bin:                    bin,
		extraArgs:              []string{"--provider", "google"},
		disableProjectSettings: true,
	}
	if _, err := pa.Run(context.Background(), RunOpts{Prompt: "review", CWD: workDir}); err != nil {
		t.Fatalf("run pi: %v", err)
	}

	argv, err := os.ReadFile(filepath.Join(workDir, "pi-argv.txt"))
	if err != nil {
		t.Fatalf("read captured pi argv: %v", err)
	}
	got := strings.TrimSpace(string(argv))
	want := "--no-context-files --provider google --mode json --no-session"
	if got != want {
		t.Fatalf("pi argv = %q, want %q", got, want)
	}
	t.Logf("pi received argv: %s", got)
}

func TestPiAgent_RunParsesAssistantContentAndUsage(t *testing.T) {
	dir := t.TempDir()
	// Fake pi that emits a streaming text_delta plus a final message_end with
	// content blocks and a usage record. Mirrors the live JSONL shape.
	bin := writeFakePi(t, dir, `#!/bin/sh
cat > /dev/null
printf '%s\n' '{"type":"message_update","usage":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0},"assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"{\"ok"}}'
printf '%s\n' '{"type":"message_update","usage":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0},"assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"\":true}"}}'
printf '%s\n' '{"type":"message_end","message":{"role":"assistant","responseId":"r1","provider":"openai-codex","model":"gpt-5.6-luna","content":[{"type":"text","text":"{\"ok\":true}"}],"usage":{"input":11,"output":7,"cacheRead":3,"cacheWrite":1}}}'
printf '%s\n' '{"type":"agent_end","messages":[]}'
`, strings.Join([]string{
		"@echo off",
		"more > nul",
		"echo {\"type\":\"message_update\",\"usage\":{\"input\":0,\"output\":0,\"cacheRead\":0,\"cacheWrite\":0},\"assistantMessageEvent\":{\"type\":\"text_delta\",\"contentIndex\":0,\"delta\":\"{\\\"ok\"}}",
		"echo {\"type\":\"message_update\",\"usage\":{\"input\":0,\"output\":0,\"cacheRead\":0,\"cacheWrite\":0},\"assistantMessageEvent\":{\"type\":\"text_delta\",\"contentIndex\":0,\"delta\":\"\\\":true}\"}}",
		"echo {\"type\":\"message_end\",\"message\":{\"role\":\"assistant\",\"responseId\":\"r1\",\"provider\":\"openai-codex\",\"model\":\"gpt-5.6-luna\",\"content\":[{\"type\":\"text\",\"text\":\"{\\\"ok\\\":true}\"}],\"usage\":{\"input\":11,\"output\":7,\"cacheRead\":3,\"cacheWrite\":1}}}",
		"echo {\"type\":\"agent_end\",\"messages\":[]}",
	}, "\r\n"))

	pa := &piAgent{bin: bin}

	var chunks []string
	result, err := pa.Run(context.Background(), RunOpts{
		Prompt:  "review",
		CWD:     t.TempDir(),
		OnChunk: func(s string) { chunks = append(chunks, s) },
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Text != `{"ok":true}` {
		t.Fatalf("unexpected text: %s", result.Text)
	}
	if result.Usage.InputTokens != 15 || result.Usage.OutputTokens != 7 ||
		result.Usage.CacheReadTokens != 3 || result.Usage.CacheCreationTokens != 1 {
		t.Fatalf("unexpected usage: %+v", result.Usage)
	}
	if result.Model != "gpt-5.6-luna" || result.ModelProvider != "openai-codex" {
		t.Fatalf("unexpected model telemetry: model=%q provider=%q", result.Model, result.ModelProvider)
	}
	if len(chunks) == 0 {
		t.Fatal("expected onChunk to receive streaming text")
	}
	// OnChunk must receive the incremental deltas, not cumulative state.
	// Otherwise the TUI log buffer (which appends each chunk) duplicates
	// the running prefix.
	wantChunks := []string{`{"ok`, `":true}`}
	if len(chunks) != len(wantChunks) {
		t.Fatalf("expected %d delta chunks, got %d: %v", len(wantChunks), len(chunks), chunks)
	}
	for i, want := range wantChunks {
		if chunks[i] != want {
			t.Errorf("chunk[%d] = %q, want %q", i, chunks[i], want)
		}
	}
}

func TestPiAgent_RunFallsBackToAgentEndMessages(t *testing.T) {
	dir := t.TempDir()
	bin := writeFakePi(t, dir, `#!/bin/sh
cat > /dev/null
printf '%s\n' '{"type":"agent_end","messages":[{"role":"user","content":"prompt"},{"role":"assistant","content":[{"type":"text","text":"{\"ok\":true}"}]}]}'
`, strings.Join([]string{
		"@echo off",
		"more > nul",
		"echo {\"type\":\"agent_end\",\"messages\":[{\"role\":\"user\",\"content\":\"prompt\"},{\"role\":\"assistant\",\"content\":[{\"type\":\"text\",\"text\":\"{\\\"ok\\\":true}\"}]}]}",
	}, "\r\n"))

	pa := &piAgent{bin: bin}
	result, err := pa.Run(context.Background(), RunOpts{
		Prompt: "review",
		CWD:    t.TempDir(),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Text != `{"ok":true}` {
		t.Fatalf("unexpected text: %s", result.Text)
	}
}

func TestPiAgent_RunResumesPersistedSession(t *testing.T) {
	const sessionID = "019ff2f3-5f31-744b-90b8-679074ff7686"
	workDir := t.TempDir()
	bin := writeFakePi(t, t.TempDir(), `#!/bin/sh
set -eu
cat > /dev/null
printf '%s\n' "$*" >> pi-argv.txt
if [ -f pi-session-id ]; then
	id=$(cat pi-session-id)
	[ "$*" = "--mode json --session $id" ] || { echo "unexpected resume args: $*" >&2; exit 1; }
	input=22
else
	[ "$*" = "--mode json" ] || { echo "unexpected start args: $*" >&2; exit 1; }
	id=019ff2f3-5f31-744b-90b8-679074ff7686
	printf '%s\n' "$id" > pi-session-id
	input=11
fi
printf '%s\n' "{\"type\":\"session\",\"version\":3,\"id\":\"$id\",\"timestamp\":\"2026-08-21T00:00:00.000Z\"}"
printf '%s\n' "{\"type\":\"message_end\",\"message\":{\"role\":\"assistant\",\"responseId\":\"r$input\",\"stopReason\":\"stop\",\"content\":[{\"type\":\"text\",\"text\":\"{\\\"ok\\\":true}\"}],\"usage\":{\"input\":$input,\"output\":7,\"cacheRead\":3,\"cacheWrite\":1}}}"
printf '%s\n' "{\"type\":\"agent_end\",\"messages\":[{\"role\":\"user\",\"content\":\"fix\"},{\"role\":\"assistant\",\"responseId\":\"r$input\",\"stopReason\":\"stop\",\"content\":[{\"type\":\"text\",\"text\":\"{\\\"ok\\\":true}\"}],\"usage\":{\"input\":$input,\"output\":7,\"cacheRead\":3,\"cacheWrite\":1}}]}"
`, strings.Join([]string{
		"@echo off",
		"setlocal EnableDelayedExpansion",
		"more > nul",
		// The space before >> matters: %* ends in a hex digit, and cmd.exe
		// parses a digit immediately preceding a redirect as a file-descriptor
		// number (6>> would append handle 6, leaving the file empty).
		"echo %* >> pi-argv.txt",
		"if exist pi-session-id (",
		"  set /p id=<pi-session-id",
		"  echo %*| findstr /x /c:\"--mode json --session !id!\" >nul",
		"  if errorlevel 1 (echo unexpected resume args: %* 1>&2 & exit /b 1)",
		"  set input=22",
		") else (",
		"  echo %*| findstr /x /c:\"--mode json\" >nul",
		"  if errorlevel 1 (echo unexpected start args: %* 1>&2 & exit /b 1)",
		"  set id=019ff2f3-5f31-744b-90b8-679074ff7686",
		"  echo !id!>pi-session-id",
		"  set input=11",
		")",
		"echo {\"type\":\"session\",\"version\":3,\"id\":\"!id!\",\"timestamp\":\"2026-08-21T00:00:00.000Z\"}",
		"echo {\"type\":\"message_end\",\"message\":{\"role\":\"assistant\",\"responseId\":\"r!input!\",\"stopReason\":\"stop\",\"content\":[{\"type\":\"text\",\"text\":\"{\\\"ok\\\":true}\"}],\"usage\":{\"input\":!input!,\"output\":7,\"cacheRead\":3,\"cacheWrite\":1}}}",
		"echo {\"type\":\"agent_end\",\"messages\":[{\"role\":\"user\",\"content\":\"fix\"},{\"role\":\"assistant\",\"responseId\":\"r!input!\",\"stopReason\":\"stop\",\"content\":[{\"type\":\"text\",\"text\":\"{\\\"ok\\\":true}\"}],\"usage\":{\"input\":!input!,\"output\":7,\"cacheRead\":3,\"cacheWrite\":1}}]}",
	}, "\r\n"))

	pa := &piAgent{bin: bin}
	started, err := pa.Run(context.Background(), RunOpts{Prompt: "fix", CWD: workDir, Session: &SessionRef{}})
	if err != nil {
		t.Fatalf("start durable Pi session: %v", err)
	}
	if started.SessionID != sessionID || started.Resumed {
		t.Fatalf("started session = %+v, want id=%q and Resumed=false", started, sessionID)
	}
	if started.Usage.InputTokens != 15 || started.SessionUsageCumulative {
		t.Fatalf("started usage = %+v, want invocation-only input 15", started.Usage)
	}
	if got, err := os.ReadFile(filepath.Join(workDir, "pi-session-id")); err != nil || strings.TrimSpace(string(got)) != sessionID {
		t.Fatalf("persisted session ID = %q, %v; want %q", got, err, sessionID)
	}

	resumed, err := pa.Run(context.Background(), RunOpts{Prompt: "fix", CWD: workDir, Session: &SessionRef{ID: started.SessionID}})
	if err != nil {
		t.Fatalf("resume durable Pi session: %v", err)
	}
	if resumed.SessionID != sessionID || !resumed.Resumed {
		t.Fatalf("resumed session = %+v, want id=%q and Resumed=true", resumed, sessionID)
	}
	if resumed.Usage.InputTokens != 26 || resumed.SessionUsageCumulative {
		t.Fatalf("resumed usage = %+v, want invocation-only input 26", resumed.Usage)
	}

	argv, err := os.ReadFile(filepath.Join(workDir, "pi-argv.txt"))
	if err != nil {
		t.Fatalf("read captured pi argv: %v", err)
	}
	if got, want := strings.Fields(string(argv)), []string{"--mode", "json", "--mode", "json", "--session", sessionID}; strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("pi argv = %q, want %q", got, want)
	}
}

func TestPiAgent_SchemaRejectedOutputStillReportsUsage(t *testing.T) {
	bin := writePiOutputFixture(t, piStrictVersion, piOutputEvents(`{"ok":"not a boolean"}`), nil, "")

	result, err := (&piAgent{bin: bin}).Run(context.Background(), RunOpts{
		Prompt:     "review",
		CWD:        t.TempDir(),
		JSONSchema: json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}`),
	})
	if err == nil {
		t.Fatal("expected schema rejection")
	}
	if !IsStructuredOutputRejected(err) {
		t.Fatalf("want structured-output rejection, got %v", err)
	}
	if result == nil {
		t.Fatal("schema rejection must still return parsed usage")
	}
	if result.Usage.InputTokens != 22 || result.Usage.OutputTokens != 7 ||
		result.Usage.CacheReadTokens != 9 || result.Usage.CacheCreationTokens != 2 ||
		!result.UsageReported {
		t.Fatalf("usage = %+v reported=%v", result.Usage, result.UsageReported)
	}
}

func TestPiAgent_ExitFailureStillReportsParsedUsage(t *testing.T) {
	bin := writeFakePi(t, t.TempDir(), `#!/bin/sh
cat > /dev/null
printf '%s\n' '{"type":"message_end","message":{"role":"assistant","model":"reported-model","provider":"reported-provider","content":[{"type":"text","text":"{\"ok\":true}"}],"usage":{"input":11,"output":7,"cacheRead":9,"cacheWrite":2}}}'
printf '%s\n' '{"type":"agent_end","messages":[]}'
exit 1
`, strings.Join([]string{
		"@echo off",
		"more > nul",
		"echo {\"type\":\"message_end\",\"message\":{\"role\":\"assistant\",\"model\":\"reported-model\",\"provider\":\"reported-provider\",\"content\":[{\"type\":\"text\",\"text\":\"{\\\"ok\\\":true}\"}],\"usage\":{\"input\":11,\"output\":7,\"cacheRead\":9,\"cacheWrite\":2}}}",
		"echo {\"type\":\"agent_end\",\"messages\":[]}",
		"exit /b 1",
	}, "\r\n"))

	result, err := (&piAgent{bin: bin}).Run(context.Background(), RunOpts{
		Prompt: "review",
		CWD:    t.TempDir(),
	})
	if err == nil {
		t.Fatal("expected process exit error")
	}
	if result == nil {
		t.Fatal("exit failure must still return parsed usage")
	}
	if result.Model != "reported-model" || result.ModelProvider != "reported-provider" {
		t.Fatalf("exit failure lost served identity: %+v", result)
	}
	if result.Usage.InputTokens != 22 || result.Usage.OutputTokens != 7 ||
		result.Usage.CacheReadTokens != 9 || !result.UsageReported {
		t.Fatalf("usage = %+v reported=%v", result.Usage, result.UsageReported)
	}
}

func TestPiAgent_RunFailsWhenStartingDurableSessionWithoutHeader(t *testing.T) {
	bin := writeFakePi(t, t.TempDir(), `#!/bin/sh
cat > /dev/null
printf '%s\n' '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"ok"}]}}'
printf '%s\n' '{"type":"agent_end","messages":[]}'
`, strings.Join([]string{
		"@echo off",
		"more > nul",
		"echo {\"type\":\"message_end\",\"message\":{\"role\":\"assistant\",\"content\":[{\"type\":\"text\",\"text\":\"ok\"}]}}",
		"echo {\"type\":\"agent_end\",\"messages\":[]}",
	}, "\r\n"))

	_, err := (&piAgent{bin: bin}).Run(context.Background(), RunOpts{
		Prompt:  "fix",
		CWD:     t.TempDir(),
		Session: &SessionRef{},
	})
	if err == nil || !strings.Contains(err.Error(), "did not report a session identity") {
		t.Fatalf("missing-session-header error = %v", err)
	}
}

func TestPiAgent_RunRejectsUnconfirmedResume(t *testing.T) {
	bin := writeFakePi(t, t.TempDir(), `#!/bin/sh
cat > /dev/null
printf '%s\n' '{"type":"session","id":"019ff2f3-5f31-744b-90b8-679074ff7686"}'
printf '%s\n' '{"type":"agent_end","messages":[{"role":"assistant","content":"ok"}]}'
`, strings.Join([]string{
		"@echo off",
		"more > nul",
		"echo {\"type\":\"session\",\"id\":\"019ff2f3-5f31-744b-90b8-679074ff7686\"}",
		"echo {\"type\":\"agent_end\",\"messages\":[{\"role\":\"assistant\",\"content\":\"ok\"}]}",
	}, "\r\n"))

	const (
		requested = "019ff2f3-5f31-744b-90b8-679074ff7687"
		served    = "019ff2f3-5f31-744b-90b8-679074ff7686"
	)
	result, err := (&piAgent{bin: bin}).Run(context.Background(), RunOpts{
		Prompt:  "fix",
		CWD:     t.TempDir(),
		Session: &SessionRef{ID: requested},
	})
	if err == nil || !strings.Contains(err.Error(), "did not confirm") {
		t.Fatalf("resume mismatch error = %v", err)
	}
	// The replacement identity is the evidence the resume did not happen, so
	// the refused turn must still report which session it actually ran in.
	if result == nil {
		t.Fatal("a refused resume must still report the session Pi served")
	}
	if result.SessionID != served {
		t.Fatalf("session id = %q, want the session Pi actually served %q", result.SessionID, served)
	}
	if result.Resumed {
		t.Fatal("a refused resume must not claim it resumed")
	}
}

func TestPiAgent_RunRejectsInvalidResumeID(t *testing.T) {
	_, err := (&piAgent{bin: "unused"}).Run(context.Background(), RunOpts{
		Prompt:  "fix",
		CWD:     t.TempDir(),
		Session: &SessionRef{ID: "/tmp/not-a-pi-session"},
	})
	if err == nil || !strings.Contains(err.Error(), "invalid pi session identity") {
		t.Fatalf("invalid session error = %v", err)
	}
}

func TestPiParser_CapturesFirstValidSessionHeader(t *testing.T) {
	const sessionID = "019ff2f3-5f31-744b-90b8-679074ff7686"
	stream := strings.Join([]string{
		`{"type":"session","id":"not-a-uuid"}`,
		`{"type":"session","id":"019ff2f3-5f31-744b-90b8-679074ff7686"}`,
		`{"type":"session","id":"019ff2f3-5f31-744b-90b8-679074ff7687"}`,
	}, "\n")
	pp := &piParser{}
	if err := pp.parse(context.Background(), strings.NewReader(stream)); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if pp.sessionID != sessionID {
		t.Fatalf("session ID = %q, want first valid %q", pp.sessionID, sessionID)
	}
}

func TestPiParser_ClearsPriorAssistantErrorAfterSuccessfulRetry(t *testing.T) {
	stream := strings.Join([]string{
		`{"type":"message_end","message":{"role":"assistant","responseId":"r1","stopReason":"error","errorMessage":"transient failure"}}`,
		`{"type":"message_end","message":{"role":"assistant","responseId":"r2","stopReason":"stop","content":[{"type":"text","text":"success"}]}}`,
		`{"type":"agent_end","messages":[{"role":"assistant","responseId":"r1","stopReason":"error","errorMessage":"transient failure"},{"role":"assistant","responseId":"r2","stopReason":"stop","content":[{"type":"text","text":"success"}]}]}`,
	}, "\n")

	pp := &piParser{}
	if err := pp.parse(context.Background(), strings.NewReader(stream)); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if pp.assistantError != "" {
		t.Fatalf("expected successful retry to clear assistant error, got %q", pp.assistantError)
	}
	if got := pp.finalText(); got != "success" {
		t.Fatalf("expected final retry text, got %q", got)
	}
}

func TestPiParser_SumsUniqueAssistantUsageAcrossTurns(t *testing.T) {
	stream := strings.Join([]string{
		`{"type":"message_end","message":{"role":"assistant","responseId":"r1","stopReason":"toolUse","content":[{"type":"toolCall","name":"bash"}],"usage":{"input":10,"output":2,"cacheRead":3,"cacheWrite":4}}}`,
		`{"type":"turn_end","message":{"role":"assistant","responseId":"r1","stopReason":"toolUse","content":[{"type":"toolCall","name":"bash"}],"usage":{"input":10,"output":2,"cacheRead":3,"cacheWrite":4}}}`,
		`{"type":"message_end","message":{"role":"assistant","responseId":"r2","stopReason":"stop","content":[{"type":"text","text":"done"}],"usage":{"input":1,"output":5,"cacheRead":6,"cacheWrite":7}}}`,
		`{"type":"turn_end","message":{"role":"assistant","responseId":"r2","stopReason":"stop","content":[{"type":"text","text":"done"}],"usage":{"input":1,"output":5,"cacheRead":6,"cacheWrite":7}}}`,
		`{"type":"agent_end","messages":[{"role":"assistant","responseId":"r1","stopReason":"toolUse","content":[{"type":"toolCall","name":"bash"}],"usage":{"input":10,"output":2,"cacheRead":3,"cacheWrite":4}},{"role":"toolResult","content":[{"type":"text","text":"ok"}]},{"role":"assistant","responseId":"r2","stopReason":"stop","content":[{"type":"text","text":"done"}],"usage":{"input":1,"output":5,"cacheRead":6,"cacheWrite":7}}]}`,
	}, "\n")

	pp := &piParser{}
	if err := pp.parse(context.Background(), strings.NewReader(stream)); err != nil {
		t.Fatalf("parse: %v", err)
	}
	want := TokenUsage{InputTokens: 31, OutputTokens: 7, CacheReadTokens: 9, CacheCreationTokens: 11, Reported: true, CacheCreationReported: true}
	if pp.usage != want {
		t.Fatalf("usage = %+v, want %+v", pp.usage, want)
	}
}

func TestPiAgent_RunRejectsAssistantError(t *testing.T) {
	dir := t.TempDir()
	bin := writeFakePi(t, dir, `#!/bin/sh
cat > /dev/null
printf '%s\n' '{"type":"message_end","message":{"role":"assistant","stopReason":"error","errorMessage":"auth failed","content":[{"type":"text","text":"{\"ok\":true}"}]}}'
`, strings.Join([]string{
		"@echo off",
		"more > nul",
		"echo {\"type\":\"message_end\",\"message\":{\"role\":\"assistant\",\"stopReason\":\"error\",\"errorMessage\":\"auth failed\",\"content\":[{\"type\":\"text\",\"text\":\"{\\\"ok\\\":true}\"}]}}",
	}, "\r\n"))

	pa := &piAgent{bin: bin}
	_, err := pa.Run(context.Background(), RunOpts{
		Prompt:     "review",
		CWD:        t.TempDir(),
		JSONSchema: json.RawMessage(`{"type":"object"}`),
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "auth failed") {
		t.Errorf("expected error to mention 'auth failed', got: %v", err)
	}
}

func TestPiAgent_RunReportsCodexUsageLimitAsQuotaExhaustion(t *testing.T) {
	dir := t.TempDir()
	bin := writeFakePi(t, dir, `#!/bin/sh
cat > /dev/null
printf '%s\n' '{"type":"message_end","message":{"role":"assistant","stopReason":"error","errorMessage":"Codex error: The usage limit has been reached"}}'
`, strings.Join([]string{
		"@echo off",
		"more > nul",
		"echo {\"type\":\"message_end\",\"message\":{\"role\":\"assistant\",\"stopReason\":\"error\",\"errorMessage\":\"Codex error: The usage limit has been reached\"}}",
	}, "\r\n"))

	pa := &piAgent{bin: bin}
	_, err := pa.Run(context.Background(), RunOpts{Prompt: "review", CWD: t.TempDir()})
	if err == nil {
		t.Fatal("expected error")
	}
	if !IsQuotaExhaustionError(err) {
		t.Fatalf("IsQuotaExhaustionError(%v) = false, want true", err)
	}
}

func TestPiAgent_RunRejectsEmptyOutput(t *testing.T) {
	dir := t.TempDir()
	bin := writeFakePi(t, dir, `#!/bin/sh
cat > /dev/null
printf '%s\n' '{"type":"message_end","message":{"role":"assistant","model":"reported-model","provider":"reported-provider","content":[{"type":"text","text":"   "}]}}'
`, strings.Join([]string{
		"@echo off",
		"more > nul",
		"echo {\"type\":\"message_end\",\"message\":{\"role\":\"assistant\",\"model\":\"reported-model\",\"provider\":\"reported-provider\",\"content\":[{\"type\":\"text\",\"text\":\"   \"}]}}",
	}, "\r\n"))

	pa := &piAgent{bin: bin}
	result, err := pa.Run(context.Background(), RunOpts{
		Prompt: "review",
		CWD:    t.TempDir(),
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if result == nil || result.Model != "reported-model" || result.ModelProvider != "reported-provider" {
		t.Fatalf("empty output lost served identity: %+v", result)
	}
	if !strings.Contains(err.Error(), "no text output") {
		t.Errorf("expected 'no text output', got: %v", err)
	}
}

func TestPiAgent_RunRetriesRealFetchFailure(t *testing.T) {
	previous := transientBackoff
	transientBackoff = func(ctx context.Context, _ int) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			return nil
		}
	}
	t.Cleanup(func() { transientBackoff = previous })

	cwd := t.TempDir()
	bin := writeFakePi(t, t.TempDir(), `#!/bin/sh
set -eu
cat > /dev/null
printf '%s\n' attempt >> pi-attempts.txt
if [ ! -f pi-first-attempt ]; then
	: > pi-first-attempt
	printf '%s\n' 'fetch failed' >&2
	exit 1
fi
printf '%s\n' '{"type":"agent_end","messages":[{"role":"assistant","content":[{"type":"text","text":"ok"}]}]}'
`, strings.Join([]string{
		"@echo off",
		"more > nul",
		"echo attempt>> pi-attempts.txt",
		"if exist pi-first-attempt goto success",
		"echo.> pi-first-attempt",
		"echo fetch failed 1>&2",
		"exit /b 1",
		":success",
		"echo {\"type\":\"agent_end\",\"messages\":[{\"role\":\"assistant\",\"content\":[{\"type\":\"text\",\"text\":\"ok\"}]}]}",
	}, "\r\n"))

	var attempts []Attempt
	result, err := (&piAgent{bin: bin}).Run(context.Background(), RunOpts{
		Prompt: "review",
		CWD:    cwd,
		OnAttempt: func(attempt Attempt) {
			attempts = append(attempts, attempt)
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result == nil || result.Text != "ok" {
		t.Fatalf("result = %+v, want successful second invocation", result)
	}
	if len(attempts) != 2 {
		t.Fatalf("attempts = %d, want first failure and second success", len(attempts))
	}
	if attempts[0].Err == nil || !strings.Contains(attempts[0].Err.Error(), "pi exited: ") || !strings.Contains(attempts[0].Err.Error(), "fetch failed") {
		t.Fatalf("first attempt error = %v, want Pi's wrapped fetch failure", attempts[0].Err)
	}
	if attempts[1].Err != nil {
		t.Fatalf("second attempt error = %v", attempts[1].Err)
	}
	data, err := os.ReadFile(filepath.Join(cwd, "pi-attempts.txt"))
	if err != nil {
		t.Fatalf("read attempt marker: %v", err)
	}
	if got := len(strings.Fields(string(data))); got != 2 {
		t.Fatalf("Pi invocations = %d, want 2", got)
	}
}

func TestPiAgent_RunSurfacesNonZeroExit(t *testing.T) {
	dir := t.TempDir()
	bin := writeFakePi(t, dir, `#!/bin/sh
cat > /dev/null
echo "boom" >&2
exit 2
`, strings.Join([]string{
		"@echo off",
		"more > nul",
		"echo boom 1>&2",
		"exit /b 2",
	}, "\r\n"))

	pa := &piAgent{bin: bin}
	_, err := pa.Run(context.Background(), RunOpts{
		Prompt: "review",
		CWD:    t.TempDir(),
	})
	if err == nil {
		t.Fatal("expected non-zero exit error")
	}
	if !strings.Contains(err.Error(), "boom") {
		t.Errorf("expected stderr in error message, got: %v", err)
	}
}

func TestPiAgent_RunSurfacesStdinWriteFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture relies on a child exiting without reading stdin")
	}
	dir := t.TempDir()
	bin := writeFakePi(t, dir, `#!/bin/sh
printf '%s\n' '{"type":"agent_end","messages":[{"role":"assistant","content":"early reply"}]}'
printf 'pi rejected the prompt\n' >&2
`, "")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pa := &piAgent{bin: bin}
	_, err := pa.Run(ctx, RunOpts{Prompt: strings.Repeat("x", 2*1024*1024), CWD: dir})
	if err == nil || !strings.Contains(err.Error(), "pi stdin") {
		t.Fatalf("Run error = %v, want pi stdin write failure", err)
	}
	if !strings.Contains(err.Error(), "pi rejected the prompt") {
		t.Fatalf("Run error = %v, want child stderr in stdin write failure", err)
	}
}

func TestPiAgent_RunCancelledByContext(t *testing.T) {
	dir := t.TempDir()
	bin := writeFakePi(t, dir, `#!/bin/sh
cat > /dev/null
sleep 30
`, strings.Join([]string{
		"@echo off",
		"more > nul",
		"timeout /t 30 /nobreak > nul",
	}, "\r\n"))

	pa := &piAgent{bin: bin}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := pa.Run(ctx, RunOpts{
		Prompt: "review",
		CWD:    t.TempDir(),
	})
	if err == nil {
		t.Fatal("expected error from cancelled context")
	}
	if !errors.Is(err, context.Canceled) && !strings.Contains(err.Error(), "context canceled") {
		t.Logf("got error: %v", err)
	}
}

// TestPiAgent_ToolOnlyStreamStillReportsSubprocessLiveness pins the proof of
// life that separates a working native agent from a wedged one.
//
// Verified against pi 0.84.3: a turn that uses tools emits tool_execution_start
// / tool_execution_update / tool_execution_end and toolcall_* assistant events,
// and no text_delta at all until the very end. Every adapter forwards only
// assistant prose to OnChunk, so for the whole tool-using stretch - which is
// most of a fix round - the pipeline saw nothing and could not tell the agent
// was alive. Subprocess byte liveness is that missing signal.
func TestPiAgent_ToolOnlyStreamStillReportsSubprocessLiveness(t *testing.T) {
	dir := t.TempDir()
	bin := writeFakePi(t, dir, `#!/bin/sh
cat > /dev/null
printf '%s\n' '{"type":"tool_execution_start","tool":"bash"}'
printf '%s\n' '{"type":"tool_execution_update","tool":"bash"}'
printf '%s\n' '{"type":"tool_execution_end","tool":"bash"}'
printf '%s\n' '{"type":"agent_end","messages":[{"role":"assistant","content":[{"type":"text","text":"done"}]}]}'
`, strings.Join([]string{
		"@echo off",
		"more > nul",
		"echo {\"type\":\"tool_execution_start\",\"tool\":\"bash\"}",
		"echo {\"type\":\"tool_execution_update\",\"tool\":\"bash\"}",
		"echo {\"type\":\"tool_execution_end\",\"tool\":\"bash\"}",
		"echo {\"type\":\"agent_end\",\"messages\":[{\"role\":\"assistant\",\"content\":[{\"type\":\"text\",\"text\":\"done\"}]}]}",
	}, "\r\n"))

	var chunks []string
	var phases []string
	pa := &piAgent{bin: bin}
	if _, err := pa.Run(context.Background(), RunOpts{
		Prompt:      "fix ci",
		CWD:         t.TempDir(),
		OnChunk:     func(s string) { chunks = append(chunks, s) },
		OnLifecycle: func(e LifecycleEvent) { phases = append(phases, e.Phase) },
	}); err != nil {
		t.Fatalf("run pi: %v", err)
	}

	if len(chunks) != 0 {
		t.Fatalf("OnChunk = %q, want a tool-only turn to stream no assistant prose", chunks)
	}
	activityAt := -1
	exitAt := -1
	for i, phase := range phases {
		if phase == LifecyclePhaseActivity && activityAt < 0 {
			activityAt = i
		}
		if phase == LifecyclePhaseExit {
			exitAt = i
		}
	}
	if activityAt < 0 {
		t.Fatalf("lifecycle phases = %v, want subprocess liveness reported for a tool-only turn", phases)
	}
	if exitAt < 0 || activityAt > exitAt {
		t.Fatalf("lifecycle phases = %v, want liveness reported while the agent was still running", phases)
	}
}

// TestPiAgent_SilentSubprocessReportsNoLiveness is the counter-test: an agent
// that produces no bytes must produce no liveness, or the signal would say
// every agent is fine and the wedge would stay invisible.
func TestPiAgent_SilentSubprocessReportsNoLiveness(t *testing.T) {
	dir := t.TempDir()
	bin := writeFakePi(t, dir, `#!/bin/sh
cat > /dev/null
exit 0
`, strings.Join([]string{
		"@echo off",
		"more > nul",
		"exit 0",
	}, "\r\n"))

	var phases []string
	pa := &piAgent{bin: bin}
	// A pi run with no events yields no text; the error is expected and is not
	// what this test is about.
	_, _ = pa.Run(context.Background(), RunOpts{
		Prompt:      "fix ci",
		CWD:         t.TempDir(),
		OnLifecycle: func(e LifecycleEvent) { phases = append(phases, e.Phase) },
	})

	for _, phase := range phases {
		if phase == LifecyclePhaseActivity {
			t.Fatalf("lifecycle phases = %v, want no liveness from a subprocess that emitted nothing", phases)
		}
	}
	if len(phases) == 0 {
		t.Fatal("expected start and exit lifecycle events even for a silent subprocess")
	}
}

// TestPiAgent_FailedTurnReportsTheSessionPiServed covers the case where the
// served session is the only fact the turn produced: Pi announces a session
// that is not the one we asked to resume and the process then dies before any
// usage arrives. That mismatch is proof the resume was silently replaced, so
// the Result must exist to carry it - resultFromUsage alone returns nil here,
// and invocationSessionMode would then record the turn as a clean resume.
func TestPiAgent_FailedTurnReportsTheSessionPiServed(t *testing.T) {
	const (
		requested = "019ff2f3-5f31-744b-90b8-679074ff7687"
		served    = "019ff2f3-5f31-744b-90b8-679074ff7686"
	)

	bin := writeFakePi(t, t.TempDir(), `#!/bin/sh
cat > /dev/null
printf '%s\n' '{"type":"session","id":"`+served+`"}'
exit 1
`, strings.Join([]string{
		"@echo off",
		"more > nul",
		"echo {\"type\":\"session\",\"id\":\"" + served + "\"}",
		"exit /b 1",
	}, "\r\n"))

	result, err := (&piAgent{bin: bin}).Run(context.Background(), RunOpts{
		Prompt:  "fix",
		CWD:     t.TempDir(),
		Session: &SessionRef{ID: requested},
	})
	if err == nil {
		t.Fatal("expected the non-zero exit to fail the turn")
	}
	if result == nil {
		t.Fatal("a failed turn must still report the session Pi served")
	}
	if result.SessionID != served {
		t.Errorf("session id = %q, want the session Pi actually served %q", result.SessionID, served)
	}
	if result.UsageReported {
		t.Error("Pi reported no usage; the result must not claim it did")
	}
}
