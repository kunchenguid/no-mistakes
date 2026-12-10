package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAntigravityAgent_BuildArgs(t *testing.T) {
	a := &antigravityAgent{bin: "agy"}
	args := a.buildArgs("", "", "", true)

	expected := []string{"--dangerously-skip-permissions", "--print-timeout", "24h", "--print=", "--input-format", "stream-json", "--output-format", "stream-json"}
	if len(args) != len(expected) {
		t.Fatalf("expected %d args, got %d: %v", len(expected), len(args), args)
	}
	for i, want := range expected {
		if args[i] != want {
			t.Errorf("arg[%d]: expected %q, got %q", i, want, args[i])
		}
	}
}

func TestAntigravityAgent_BuildArgs_WithSchema(t *testing.T) {
	a := &antigravityAgent{bin: "agy"}
	args := a.buildArgs("", "/tmp/schema.json", "", true)

	expected := []string{"--dangerously-skip-permissions", "--print-timeout", "24h", "--print=", "--input-format", "stream-json", "--json-schema", "/tmp/schema.json", "--output-format", "stream-json"}
	if len(args) != len(expected) {
		t.Fatalf("expected %d args, got %d: %v", len(expected), len(args), args)
	}
	for i, want := range expected {
		if args[i] != want {
			t.Errorf("arg[%d]: expected %q, got %q", i, want, args[i])
		}
	}
}

func TestAntigravityAgent_BuildArgs_WithExtraArgs(t *testing.T) {
	a := &antigravityAgent{bin: "agy", extraArgs: []string{"--debug"}}
	args := a.buildArgs("", "", "", true)

	expected := []string{"--debug", "--dangerously-skip-permissions", "--print-timeout", "24h", "--print=", "--input-format", "stream-json", "--output-format", "stream-json"}
	if len(args) != len(expected) {
		t.Fatalf("expected %d args, got %d: %v", len(expected), len(args), args)
	}
	for i, want := range expected {
		if args[i] != want {
			t.Errorf("arg[%d]: expected %q, got %q", i, want, args[i])
		}
	}
}

func TestAntigravityAgent_BuildArgs_WithUserPrintTimeoutOverride(t *testing.T) {
	for _, extra := range [][]string{
		{"--print-timeout", "30m"},
		{"--print-timeout=1h"},
		{"-t", "10m"},
		{"-t=15m"},
	} {
		a := &antigravityAgent{bin: "agy", extraArgs: extra}
		args := a.buildArgs("", "", "", true)
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "--print-timeout 24h") {
			t.Errorf("args = %v, should not contain default --print-timeout 24h when extraArgs has %v", args, extra)
		}
	}
}

func TestAntigravityAgent_BuildArgs_ResumesConversation(t *testing.T) {
	a := &antigravityAgent{bin: "agy"}
	args := a.buildArgs("", "", "conv-123", true)

	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--conversation conv-123") {
		t.Errorf("args = %v, want --conversation conv-123 for a resumable session", args)
	}
}

func TestAntigravityAgent_SupportsSessionResume(t *testing.T) {
	a := &antigravityAgent{bin: "agy"}
	if !SupportsSessionResume(a) {
		t.Fatal("SupportsSessionResume(antigravity) = false, want true")
	}
	for _, provider := range []string{"antigravity", "agy"} {
		if !SupportsSessionProvider(a, provider) {
			t.Errorf("SupportsSessionProvider(%q) = false, want true", provider)
		}
	}
	if SupportsSessionProvider(a, "claude") {
		t.Error("SupportsSessionProvider(claude) = true, want false")
	}
}

func TestAntigravityParser(t *testing.T) {
	stream := `
{"event": "step_update", "step_update": {"text_delta": "hello"}}
{"event": "step_update", "step_update": {"tool_call_delta": " world"}}
{"event": "step_update", "step_update": {"tool_info": {"parameters": {"tool": "info"}}}}
{"event": "step_update", "step_update": {"subagent_info": "doing subagent things"}}
{"event": "step_update", "step_update": {"usage": {"input_tokens": 10, "output_tokens": 5, "cache_read_tokens": 2}}}
{"event": "result", "result": {"status": "SUCCESS"}}
`
	buf := bytes.NewBufferString(stream)
	p := &antigravityParser{}
	err := p.parse(context.Background(), buf)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	text := p.finalText()
	expectedChunks := []string{
		"hello world",
		`{"tool":"info"}`,
		"doing subagent things",
	}

	for _, chunk := range expectedChunks {
		if !strings.Contains(text, chunk) {
			t.Errorf("expected text to contain %q, got %q", chunk, text)
		}
	}

	if p.usage.InputTokens != 10 {
		t.Errorf("expected 10 input tokens, got %d", p.usage.InputTokens)
	}
	if p.usage.OutputTokens != 5 {
		t.Errorf("expected 5 output tokens, got %d", p.usage.OutputTokens)
	}
	if p.usage.CacheReadTokens != 2 {
		t.Errorf("expected 2 cache read tokens, got %d", p.usage.CacheReadTokens)
	}
	if p.errorMessage != "" {
		t.Errorf("unexpected error message: %s", p.errorMessage)
	}
}

func TestAntigravityParser_ToolCallArrayDeltas(t *testing.T) {
	stream := `
{"event": "step_update", "step_update": {"tool_calls": [{"delta": "partial-"}, {"input_json_delta": "json-"}, {"arguments_delta": "args-"}, {"function": {"arguments": "{\"fn\":true}"}}]}}
`
	buf := bytes.NewBufferString(stream)
	p := &antigravityParser{}
	if err := p.parse(context.Background(), buf); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	text := p.finalText()
	for _, want := range []string{"partial-", "json-", "args-", `{"fn":true}`} {
		if !strings.Contains(text, want) {
			t.Errorf("expected text to contain %q, got %q", want, text)
		}
	}
}

func TestAntigravityParser_StringToolInfoParametersUsedVerbatim(t *testing.T) {
	stream := `{"event": "step_update", "step_update": {"tool_info": {"parameters": "--flag value"}}}` + "\n"
	var chunks []string
	p := &antigravityParser{onChunk: func(text string) { chunks = append(chunks, text) }}
	if err := p.parse(context.Background(), bytes.NewBufferString(stream)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(chunks) != 1 || chunks[0] != "\n--flag value\n" {
		t.Errorf("chunks = %q, want verbatim string parameters with newline padding", chunks)
	}
}

func TestAntigravityParser_StructuredSubagentInfoCompacted(t *testing.T) {
	stream := `{"event": "step_update", "step_update": {"subagent_info": {"task": "review", "depth": 2}}}` + "\n"
	var chunks []string
	p := &antigravityParser{onChunk: func(text string) { chunks = append(chunks, text) }}
	if err := p.parse(context.Background(), bytes.NewBufferString(stream)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := "\n{\"task\":\"review\",\"depth\":2}\n"
	if len(chunks) != 1 || chunks[0] != want {
		t.Errorf("chunks = %q, want compacted subagent payload %q preserving field order", chunks, want)
	}
}

func TestAntigravityParser_MalformedAndUnknownLinesAreIgnored(t *testing.T) {
	stream := `
not json at all
{"event": "mystery_event", "payload": {"ignored": true}}
{"event": "step_update", "step_update": {"text_delta": "kept"}}
`
	p := &antigravityParser{}
	if err := p.parse(context.Background(), bytes.NewBufferString(stream)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if text := p.finalText(); text != "kept" {
		t.Errorf("finalText() = %q, want only the well-formed delta", text)
	}
}

func TestAntigravityParser_StructuredOutputOverride(t *testing.T) {
	stream := `
{"event": "step_update", "step_update": {"text_delta": "hello"}}
{"event": "result", "result": {"status": "SUCCESS", "structured_output": {"success": true}}}
`
	buf := bytes.NewBufferString(stream)
	p := &antigravityParser{}
	err := p.parse(context.Background(), buf)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	text := p.finalText()
	expected := `{"success":true}`
	if text != expected {
		t.Errorf("expected %q, got %q", expected, text)
	}
}

func TestAntigravityParser_ErrorStatus(t *testing.T) {
	stream := `
{"event": "step_update", "step_update": {"text_delta": "failing"}}
{"event": "result", "result": {"status": "ERROR", "error": "something went wrong"}}
`
	buf := bytes.NewBufferString(stream)
	p := &antigravityParser{}
	err := p.parse(context.Background(), buf)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if p.errorMessage != "something went wrong" {
		t.Errorf("expected error message 'something went wrong', got %q", p.errorMessage)
	}
}

func TestAntigravityParser_CapturesConversationID(t *testing.T) {
	stream := `
{"event": "init", "conversation_id": "conv-init"}
{"event": "step_update", "step_update": {"conversation_id": "conv-init", "text_delta": "working"}}
{"event": "result", "result": {"conversation_id": "conv-result", "status": "SUCCESS"}}
`
	buf := bytes.NewBufferString(stream)
	p := &antigravityParser{}
	if err := p.parse(context.Background(), buf); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// The terminal result event names the conversation that actually served
	// the invocation, so it wins.
	if p.sessionID != "conv-result" {
		t.Errorf("sessionID = %q, want conv-result from the terminal result event", p.sessionID)
	}
}

func TestAntigravityParser_MapsThinkingTokensToReasoning(t *testing.T) {
	stream := `
{"event": "step_update", "step_update": {"usage": {"input_tokens": 10, "output_tokens": 5, "thinking_tokens": 42}}}
{"event": "result", "result": {"status": "SUCCESS", "usage": {"input_tokens": 12, "output_tokens": 7, "thinking_tokens": 50}}}
`
	buf := bytes.NewBufferString(stream)
	p := &antigravityParser{}
	if err := p.parse(context.Background(), buf); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// The terminal result event's usage is authoritative for the invocation.
	if p.usage.ReasoningTokens != 50 {
		t.Errorf("ReasoningTokens = %d, want 50", p.usage.ReasoningTokens)
	}
	if !p.usage.ReasoningReported {
		t.Error("ReasoningReported = false, want true when thinking_tokens is present")
	}
	if p.usage.OutputTokens != 7 {
		t.Errorf("OutputTokens = %d, want 7 from result usage", p.usage.OutputTokens)
	}
}

func TestAntigravityParser_ThinkingTokensAbsentLeavesReasoningUnreported(t *testing.T) {
	stream := `
{"event": "step_update", "step_update": {"usage": {"input_tokens": 10, "output_tokens": 5}}}
{"event": "result", "result": {"status": "SUCCESS"}}
`
	buf := bytes.NewBufferString(stream)
	p := &antigravityParser{}
	if err := p.parse(context.Background(), buf); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if p.usage.ReasoningTokens != 0 {
		t.Errorf("ReasoningTokens = %d, want 0 when unreported", p.usage.ReasoningTokens)
	}
	if p.usage.ReasoningReported {
		t.Error("ReasoningReported = true, want false so a genuine zero stays distinguishable")
	}
}

func TestAntigravityParser_PartialUsagePayloadDoesNotZeroEarlierFields(t *testing.T) {
	stream := `
{"event": "step_update", "step_update": {"usage": {"input_tokens": 10, "output_tokens": 5}}}
{"event": "result", "result": {"status": "SUCCESS", "usage": {"output_tokens": 9}}}
`
	buf := bytes.NewBufferString(stream)
	p := &antigravityParser{}
	if err := p.parse(context.Background(), buf); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// The result payload omits input_tokens, so the last reported value
	// from the step payload must survive instead of regressing to zero.
	if p.usage.InputTokens != 10 {
		t.Errorf("InputTokens = %d, want 10 preserved from the step payload", p.usage.InputTokens)
	}
	if p.usage.OutputTokens != 9 {
		t.Errorf("OutputTokens = %d, want 9 from the later reported value", p.usage.OutputTokens)
	}
}

func TestAntigravityParser_CacheCreationPresenceAndStepPath(t *testing.T) {
	// A step_update usage payload never touches cache_creation accounting:
	// the stream contains only the step line, so any wrongly-applied value
	// would be observable in the final usage.
	stepStream := `
{"event": "step_update", "step_update": {"usage": {"input_tokens": 10, "cache_creation_tokens": 4}}}
`
	buf := bytes.NewBufferString(stepStream)
	p := &antigravityParser{}
	if err := p.parse(context.Background(), buf); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if p.usage.CacheCreationReported {
		t.Error("CacheCreationReported = true, want false when only a step payload reports cache_creation_tokens")
	}
	if p.usage.CacheCreationTokens != 0 {
		t.Errorf("CacheCreationTokens = %d, want 0 when only a step payload reports cache_creation_tokens", p.usage.CacheCreationTokens)
	}
}

func TestAntigravityParser_CacheCreationGenuineZeroOnResultIsReported(t *testing.T) {
	stream := `
{"event": "result", "result": {"status": "SUCCESS", "usage": {"cache_creation_tokens": 0}}}
`
	buf := bytes.NewBufferString(stream)
	p := &antigravityParser{}
	if err := p.parse(context.Background(), buf); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Presence of cache_creation_tokens on the result sets Reported even
	// when the provider genuinely reports zero.
	if !p.usage.CacheCreationReported {
		t.Error("CacheCreationReported = false, want true when the result reports cache_creation_tokens: 0")
	}
	if p.usage.CacheCreationTokens != 0 {
		t.Errorf("CacheCreationTokens = %d, want the reported 0", p.usage.CacheCreationTokens)
	}
}

func TestAntigravityParser_ResponseWinsOverStreamDeltas(t *testing.T) {
	stream := `
{"event": "step_update", "step_update": {"text_delta": "partial thought "}}
{"event": "step_update", "step_update": {"text_delta": "streamed aloud"}}
{"event": "result", "result": {"status": "SUCCESS", "response": "the final answer"}}
`
	buf := bytes.NewBufferString(stream)
	p := &antigravityParser{}
	if err := p.parse(context.Background(), buf); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	text := p.finalText()
	if text != "the final answer" {
		t.Errorf("finalText() = %q, want the authoritative result.response", text)
	}
}

func TestAntigravityParser_StructuredOutputWinsOverResponse(t *testing.T) {
	stream := `
{"event": "result", "result": {"status": "SUCCESS", "response": "{\"from\":\"response\"}", "structured_output": {"success": true}}}
`
	buf := bytes.NewBufferString(stream)
	p := &antigravityParser{}
	if err := p.parse(context.Background(), buf); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	text := p.finalText()
	expected := `{"success":true}`
	if text != expected {
		t.Errorf("finalText() = %q, want structured_output %q", text, expected)
	}
}

func TestAntigravityParser_ExplicitNullStructuredOutputFallsThroughToResponse(t *testing.T) {
	stream := `
{"event": "result", "result": {"status": "SUCCESS", "response": "the final answer", "structured_output": null}}
`
	buf := bytes.NewBufferString(stream)
	p := &antigravityParser{}
	if err := p.parse(context.Background(), buf); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	text := p.finalText()
	if text != "the final answer" {
		t.Errorf("finalText() = %q, want the authoritative result.response when structured_output is explicitly null", text)
	}
}

// writeFakeAgy writes a fake agy binary that emits the given JSONL
// lines on stdout (one echo per line) and exits with exitCode. It returns the
// path to the fake binary.
func writeFakeAgy(t *testing.T, dir string, jsonlLines []string, exitCode int) string {
	t.Helper()

	name := "agy"
	if runtime.GOOS == "windows" {
		name = "agy.cmd"
	}
	bin := filepath.Join(dir, name)

	var script string
	if runtime.GOOS == "windows" {
		lines := []string{"@echo off"}
		for _, l := range jsonlLines {
			lines = append(lines, "echo "+winEchoEscape(l))
		}
		lines = append(lines, "exit /b "+itoa(exitCode))
		script = strings.Join(lines, "\r\n")
	} else {
		lines := []string{"#!/bin/sh"}
		for _, l := range jsonlLines {
			lines = append(lines, "printf '%s\\n' "+shellSingleQuote(l))
		}
		lines = append(lines, "exit "+itoa(exitCode))
		script = strings.Join(lines, "\n") + "\n"
	}
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake agy: %v", err)
	}
	return bin
}

func TestAntigravityAgent_RunParsesJSONOutput(t *testing.T) {
	dir := t.TempDir()
	bin := writeFakeAgy(t, dir, []string{
		`{"event": "step_update", "step_update": {"text_delta": "{\"ok\":true}"}}`,
		`{"event": "result", "result": {"status": "SUCCESS"}}`,
	}, 0)

	var chunks []string
	ca := &antigravityAgent{bin: bin}
	result, err := ca.Run(context.Background(), RunOpts{
		Prompt:     "do work",
		CWD:        t.TempDir(),
		JSONSchema: json.RawMessage(`{"type":"object"}`),
		OnChunk:    func(text string) { chunks = append(chunks, text) },
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	var output map[string]bool
	if err := json.Unmarshal(result.Output, &output); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	if !output["ok"] {
		t.Fatalf("output = %s, want ok true", string(result.Output))
	}
	if len(chunks) != 1 || chunks[0] != `{"ok":true}` {
		t.Errorf("chunks = %q", chunks)
	}
}

func TestAntigravityAgent_RunReportsErrorOnNonZeroExit(t *testing.T) {
	dir := t.TempDir()
	bin := writeFakeAgy(t, dir, []string{
		`{"event": "result", "result": {"status": "ERROR", "error": "not authenticated"}}`,
	}, 0) // exit with 0 so waitErr is nil, falling through to errorMessage check

	ca := &antigravityAgent{bin: bin}
	_, err := ca.Run(context.Background(), RunOpts{
		Prompt: "do work",
		CWD:    t.TempDir(),
	})
	if err == nil {
		t.Fatal("expected error on non-zero exit")
	}
	if !strings.Contains(err.Error(), "not authenticated") {
		t.Fatalf("error = %v, want antigravity error detail", err)
	}
}

func TestAntigravityAgent_RunReportsSchemaMiss(t *testing.T) {
	dir := t.TempDir()
	// The fake agent returns a SUCCESS result with plain prose that will
	// never satisfy a strict JSON schema requiring {"summary": string}.
	bin := writeFakeAgy(t, dir, []string{
		`{"event": "step_update", "step_update": {"text_delta": "Here is my analysis of the changes."}}`,
		`{"event": "result", "result": {"status": "SUCCESS"}}`,
	}, 0)

	schema := json.RawMessage(`{
		"type": "object",
		"properties": {"summary": {"type": "string"}},
		"required": ["summary"],
		"additionalProperties": false
	}`)

	ca := &antigravityAgent{bin: bin}
	_, err := ca.Run(context.Background(), RunOpts{
		Prompt:     "summarize",
		CWD:        t.TempDir(),
		JSONSchema: schema,
	})
	if err == nil {
		t.Fatal("expected schema-miss error when agent returns plain prose")
	}
	if !strings.Contains(err.Error(), "output parse") {
		t.Fatalf("error = %v, want schema/parse failure detail", err)
	}
}

// writeFakeAgyRecordingArgs writes a fake agy binary that appends its
// space-joined argv to $AGY_TEST_ARGS_FILE and then emits the given JSONL
// lines, so tests can assert on the exact flags no-mistakes passed.
func writeFakeAgyRecordingArgs(t *testing.T, dir string, jsonlLines []string) string {
	t.Helper()

	name := "agy"
	if runtime.GOOS == "windows" {
		name = "agy.cmd"
	}
	bin := filepath.Join(dir, name)

	var script string
	if runtime.GOOS == "windows" {
		lines := []string{"@echo off"}
		lines = append(lines, `echo %* >> "%AGY_TEST_ARGS_FILE%"`)
		for _, l := range jsonlLines {
			lines = append(lines, "echo "+winEchoEscape(l))
		}
		lines = append(lines, "exit /b 0")
		script = strings.Join(lines, "\r\n")
	} else {
		lines := []string{"#!/bin/sh"}
		lines = append(lines, `printf '%s\n' "$*" >> "$AGY_TEST_ARGS_FILE"`)
		for _, l := range jsonlLines {
			lines = append(lines, "printf '%s\\n' "+shellSingleQuote(l))
		}
		lines = append(lines, "exit 0")
		script = strings.Join(lines, "\n") + "\n"
	}
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake agy: %v", err)
	}
	return bin
}

func TestAntigravityAgent_RunReportsSessionIdentity(t *testing.T) {
	dir := t.TempDir()
	bin := writeFakeAgy(t, dir, []string{
		`{"event": "init", "conversation_id": "conv-fresh-1"}`,
		`{"event": "result", "result": {"conversation_id": "conv-fresh-1", "status": "SUCCESS", "response": "done"}}`,
	}, 0)

	ca := &antigravityAgent{bin: bin}
	result, err := ca.Run(context.Background(), RunOpts{Prompt: "do work", CWD: t.TempDir()})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.SessionID != "conv-fresh-1" {
		t.Errorf("SessionID = %q, want conv-fresh-1", result.SessionID)
	}
	if result.Provider != "antigravity" {
		t.Errorf("Provider = %q, want antigravity", result.Provider)
	}
	if result.Resumed {
		t.Error("Resumed = true, want false for a fresh session")
	}
}

func TestAntigravityAgent_RunResumesRecordedConversation(t *testing.T) {
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "argv.jsonl")
	t.Setenv("AGY_TEST_ARGS_FILE", argsFile)
	bin := writeFakeAgyRecordingArgs(t, dir, []string{
		`{"event": "result", "result": {"conversation_id": "conv-123", "status": "SUCCESS", "response": "resumed answer"}}`,
	})

	ca := &antigravityAgent{bin: bin}
	result, err := ca.Run(context.Background(), RunOpts{
		Prompt: "continue",
		CWD:    t.TempDir(),
		Session: &SessionRef{
			ID:    "conv-123",
			Agent: "antigravity",
		},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	argsData, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read args log: %v", err)
	}
	argv := strings.TrimSpace(string(argsData))
	if !strings.Contains(argv, "--conversation conv-123") {
		t.Errorf("argv = %q, want --conversation conv-123", argv)
	}
	if result.SessionID != "conv-123" {
		t.Errorf("SessionID = %q, want conv-123", result.SessionID)
	}
	if !result.Resumed {
		t.Error("Resumed = false, want true when the requested conversation served the turn")
	}
}

func TestAntigravityAgent_RunDefaultAndCustomPrintTimeout(t *testing.T) {
	t.Run("default 24h", func(t *testing.T) {
		dir := t.TempDir()
		argsFile := filepath.Join(dir, "argv.jsonl")
		t.Setenv("AGY_TEST_ARGS_FILE", argsFile)
		bin := writeFakeAgyRecordingArgs(t, dir, []string{
			`{"event": "result", "result": {"status": "SUCCESS", "response": "ok"}}`,
		})

		ca := &antigravityAgent{bin: bin}
		_, err := ca.Run(context.Background(), RunOpts{
			Prompt: "work",
			CWD:    t.TempDir(),
		})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		argsData, err := os.ReadFile(argsFile)
		if err != nil {
			t.Fatalf("read args log: %v", err)
		}
		argv := strings.TrimSpace(string(argsData))
		if !strings.Contains(argv, "--print-timeout 24h") {
			t.Errorf("argv = %q, want --print-timeout 24h by default", argv)
		}
	})

	t.Run("custom override", func(t *testing.T) {
		dir := t.TempDir()
		argsFile := filepath.Join(dir, "argv.jsonl")
		t.Setenv("AGY_TEST_ARGS_FILE", argsFile)
		bin := writeFakeAgyRecordingArgs(t, dir, []string{
			`{"event": "result", "result": {"status": "SUCCESS", "response": "ok"}}`,
		})

		ca := &antigravityAgent{bin: bin, extraArgs: []string{"-t=15m"}}
		_, err := ca.Run(context.Background(), RunOpts{
			Prompt: "work",
			CWD:    t.TempDir(),
		})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		argsData, err := os.ReadFile(argsFile)
		if err != nil {
			t.Fatalf("read args log: %v", err)
		}
		argv := strings.TrimSpace(string(argsData))
		if strings.Contains(argv, "--print-timeout 24h") {
			t.Errorf("argv = %q, should not contain --print-timeout 24h when -t=15m is provided", argv)
		}
		if !strings.Contains(argv, "-t=15m") {
			t.Errorf("argv = %q, want -t=15m preserved", argv)
		}
	})
}

func TestAntigravityAgent_RunStaleConversationStartsFreshWithoutClaimingResume(t *testing.T) {
	dir := t.TempDir()
	bin := writeFakeAgy(t, dir, []string{
		`{"event": "init", "conversation_id": "conv-new-9"}`,
		`{"event": "result", "result": {"conversation_id": "conv-new-9", "status": "SUCCESS", "response": "fresh start"}}`,
	}, 0)

	ca := &antigravityAgent{bin: bin}
	result, err := ca.Run(context.Background(), RunOpts{
		Prompt: "continue",
		CWD:    t.TempDir(),
		Session: &SessionRef{
			ID:    "conv-pruned",
			Agent: "antigravity",
		},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.Resumed {
		t.Error("Resumed = true, want false when agy silently started a fresh conversation")
	}
	if result.SessionID != "conv-new-9" {
		t.Errorf("SessionID = %q, want conv-new-9 so the new identity is persisted", result.SessionID)
	}
}

func TestAntigravityAgent_RunCarriesUsageAndResponsePrecedence(t *testing.T) {
	dir := t.TempDir()
	bin := writeFakeAgy(t, dir, []string{
		`{"event": "step_update", "step_update": {"text_delta": "streamed prose"}}`,
		`{"event": "step_update", "step_update": {"usage": {"input_tokens": 100, "output_tokens": 20, "thinking_tokens": 8}}}`,
		`{"event": "result", "result": {"status": "SUCCESS", "response": "final verdict", "usage": {"input_tokens": 110, "output_tokens": 25, "thinking_tokens": 9}}}`,
	}, 0)

	var chunks []string
	ca := &antigravityAgent{bin: bin}
	result, err := ca.Run(context.Background(), RunOpts{
		Prompt:  "do work",
		CWD:     t.TempDir(),
		OnChunk: func(text string) { chunks = append(chunks, text) },
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.Text != "final verdict" {
		t.Errorf("Text = %q, want the authoritative result.response", result.Text)
	}
	if !result.UsageReported {
		t.Error("UsageReported = false, want true")
	}
	if result.Usage.ReasoningTokens != 9 || !result.Usage.ReasoningReported {
		t.Errorf("Usage.ReasoningTokens/ReasoningReported = %d/%v, want 9/true", result.Usage.ReasoningTokens, result.Usage.ReasoningReported)
	}
	if len(chunks) == 0 || chunks[0] != "streamed prose" {
		t.Errorf("chunks = %q, want streamed deltas still delivered", chunks)
	}
}

// TestAntigravityAgent_FailedTurnReportsTheConversationAgyServed covers the
// case where the served conversation is the only fact the turn produced: agy
// silently replaces the stale conversation and then exits non-zero before any
// usage arrives. The replacement identity is the evidence the resume did not
// happen, so the Result must exist to carry it - resultFromUsage alone returns
// nil here, and the invocation would be recorded as a clean resume.
func TestAntigravityAgent_FailedTurnReportsTheConversationAgyServed(t *testing.T) {
	dir := t.TempDir()
	bin := writeFakeAgy(t, dir, []string{
		`{"event": "init", "conversation_id": "conv-new-9"}`,
	}, 1)

	result, err := (&antigravityAgent{bin: bin}).Run(context.Background(), RunOpts{
		Prompt:  "continue",
		CWD:     t.TempDir(),
		Session: &SessionRef{ID: "conv-pruned", Agent: "antigravity"},
	})
	if err == nil {
		t.Fatal("expected the non-zero exit to fail the turn")
	}
	if result == nil {
		t.Fatal("a failed turn must still report the conversation agy served")
	}
	if result.SessionID != "conv-new-9" {
		t.Errorf("session id = %q, want the conversation agy actually served conv-new-9", result.SessionID)
	}
	if result.Resumed {
		t.Error("Resumed = true, want false when agy silently started a fresh conversation")
	}
	if result.UsageReported {
		t.Error("agy reported no usage; the result must not claim it did")
	}
}

// writeFakeAgyRecordingStdin writes a Unix fake agy that records each argv
// element on its own line and its complete stdin, then answers from the
// conversation it was asked to resume (or a fresh one).
func writeFakeAgyRecordingStdin(t *testing.T, dir string) string {
	t.Helper()
	bin := filepath.Join(dir, "agy")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then
  echo 1.1.15
  exit 0
fi
printf '%s\n' "$@" > "$AGY_TEST_DIR/argv.txt"
cat > "$AGY_TEST_DIR/stdin.txt"
conv=conv-fresh
while [ $# -gt 0 ]; do
  if [ "$1" = "--conversation" ]; then conv="$2"; fi
  shift
done
printf '{"event":"result","result":{"conversation_id":"%s","status":"SUCCESS","response":"done"}}\n' "$conv"
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake agy: %v", err)
	}
	return bin
}

func TestAntigravityAgent_RunSendsLargePromptOnlyOnStdin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture is Unix-only")
	}
	// Larger than Linux's per-argument limit (MAX_ARG_STRLEN, 128 KiB), and
	// carrying newlines and quotes that must survive the NDJSON framing.
	prompt := strings.Repeat("review this \"diff\"\nline\t", 160*1024/20)
	if len(prompt) <= 128*1024 {
		t.Fatalf("prompt is %d bytes, want more than 128 KiB", len(prompt))
	}

	for _, tc := range []struct {
		name    string
		session *SessionRef
	}{
		{name: "cold"},
		{name: "resumed", session: &SessionRef{ID: "conv-123", Agent: "antigravity"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("AGY_TEST_DIR", dir)
			a := &antigravityAgent{bin: writeFakeAgyRecordingStdin(t, dir)}
			result, err := a.Run(context.Background(), RunOpts{Prompt: prompt, CWD: dir, Session: tc.session})
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}

			argvData, err := os.ReadFile(filepath.Join(dir, "argv.txt"))
			if err != nil {
				t.Fatal(err)
			}
			argv := strings.Split(strings.TrimSuffix(string(argvData), "\n"), "\n")
			for _, arg := range argv {
				if len(arg) > 1024 || strings.Contains(arg, "review this") {
					t.Fatalf("prompt bytes leaked into argv: arg length %d", len(arg))
				}
			}
			joined := strings.Join(argv, " ")
			for _, want := range []string{"--print=", "--input-format stream-json", "--output-format stream-json"} {
				if !strings.Contains(joined, want) {
					t.Errorf("argv %q missing %q", joined, want)
				}
			}
			if tc.session != nil {
				if !strings.Contains(joined, "--conversation conv-123") {
					t.Errorf("argv %q missing --conversation conv-123", joined)
				}
				if !result.Resumed {
					t.Error("Resumed = false, want true for the conversation agy served")
				}
			} else if strings.Contains(joined, "--conversation") {
				t.Errorf("cold argv unexpectedly resumes a conversation: %q", joined)
			}

			stdin, err := os.ReadFile(filepath.Join(dir, "stdin.txt"))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.HasSuffix(stdin, []byte("\n")) || bytes.Count(stdin, []byte("\n")) != 1 {
				t.Fatalf("stdin must be exactly one NDJSON line (one agy turn), got %d newlines", bytes.Count(stdin, []byte("\n")))
			}
			var msg struct {
				Event   string `json:"event"`
				Message struct {
					Role    string `json:"role"`
					Content []struct {
						Type string `json:"type"`
						Text string `json:"text"`
					} `json:"content"`
				} `json:"message"`
			}
			if err := json.Unmarshal(stdin, &msg); err != nil {
				t.Fatalf("decode stdin message: %v", err)
			}
			if msg.Event != "user" || msg.Message.Role != "user" || len(msg.Message.Content) != 1 || msg.Message.Content[0].Type != "text" {
				t.Fatalf("stdin message shape = %+v, want one user text message", msg)
			}
			if msg.Message.Content[0].Text != prompt {
				t.Fatalf("stdin prompt mismatch: got %d bytes, want %d", len(msg.Message.Content[0].Text), len(prompt))
			}
		})
	}
}

func TestParseAgyVersion(t *testing.T) {
	cases := []struct {
		name        string
		output      string
		wantOK      bool
		wantSupport bool
	}{
		{name: "exact minimum", output: "1.1.15\n", wantOK: true, wantSupport: true},
		{name: "newer patch", output: "1.1.16", wantOK: true, wantSupport: true},
		{name: "newer minor", output: "1.2.0", wantOK: true, wantSupport: true},
		{name: "newer major", output: "2.0.0", wantOK: true, wantSupport: true},
		{name: "older patch", output: "1.1.14", wantOK: true, wantSupport: false},
		{name: "older minor", output: "1.0.99", wantOK: true, wantSupport: false},
		{name: "prefixed plain", output: "agy 1.1.15", wantOK: true, wantSupport: true},
		{name: "prefixed older", output: "agy version 1.1.14 (commit abc123)", wantOK: true, wantSupport: false},
		{name: "unparseable", output: "agy dev build", wantOK: false},
		{name: "empty", output: "", wantOK: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, ok := parseAgyVersion(tc.output)
			if ok != tc.wantOK {
				t.Fatalf("parseAgyVersion(%q) ok = %v, want %v", tc.output, ok, tc.wantOK)
			}
			if !ok {
				return
			}
			got := agyVersionAtLeast(v, agyStdinMinVersion)
			if got != tc.wantSupport {
				t.Fatalf("agyVersionAtLeast(%v) = %v, want %v", v, got, tc.wantSupport)
			}
		})
	}
}

func writeFakeAgyWithVersion(t *testing.T, dir, versionOut string) string {
	t.Helper()
	bin := filepath.Join(dir, "agy")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then
  printf '%s\n' "$AGY_TEST_VERSION" >> "$AGY_TEST_DIR/version_calls.txt"
  if [ -n "$AGY_TEST_VERSION_EXIT" ]; then exit "$AGY_TEST_VERSION_EXIT"; fi
  printf '%s\n' "$AGY_TEST_VERSION"
  exit 0
fi
printf '%s\n' "$@" > "$AGY_TEST_DIR/argv.txt"
cat > "$AGY_TEST_DIR/stdin.txt"
conv=conv-fresh
while [ $# -gt 0 ]; do
  if [ "$1" = "--conversation" ]; then conv="$2"; fi
  shift
done
printf '{"event":"result","result":{"conversation_id":"%s","status":"SUCCESS","response":"done"}}\n' "$conv"
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake agy: %v", err)
	}
	t.Setenv("AGY_TEST_VERSION", versionOut)
	return bin
}

func TestAntigravityAgent_VersionSelectsStdinOrArgvAndEmitsWarning(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture is Unix-only")
	}

	t.Run("old version falls back to argv cold and resumed and warns once", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			session *SessionRef
		}{
			{name: "cold"},
			{name: "resumed", session: &SessionRef{ID: "conv-123", Agent: "antigravity"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				t.Setenv("AGY_TEST_DIR", dir)
				bin := writeFakeAgyWithVersion(t, dir, "agy version 1.1.14")

				var slogBuf bytes.Buffer
				prevLogger := slog.Default()
				slog.SetDefault(slog.New(slog.NewTextHandler(&slogBuf, &slog.HandlerOptions{Level: slog.LevelWarn})))
				t.Cleanup(func() { slog.SetDefault(prevLogger) })

				var events []LifecycleEvent
				var chunks strings.Builder
				a := &antigravityAgent{bin: bin}
				res, err := a.Run(context.Background(), RunOpts{
					Prompt:  "review prompt",
					CWD:     dir,
					Session: tc.session,
					OnChunk: func(s string) { chunks.WriteString(s) },
					OnLifecycle: func(e LifecycleEvent) {
						events = append(events, e)
					},
				})
				if err != nil {
					t.Fatalf("Run() error = %v", err)
				}
				if res.Text != "done" {
					t.Fatalf("Text = %q, want %q", res.Text, "done")
				}
				if strings.Contains(chunks.String(), "1.1.15") || strings.Contains(res.Text, "1.1.15") || strings.Contains(string(res.Output), "1.1.15") {
					t.Fatalf("warning leaked into agent output/chunks: chunks=%q text=%q output=%q", chunks.String(), res.Text, string(res.Output))
				}

				argvData, err := os.ReadFile(filepath.Join(dir, "argv.txt"))
				if err != nil {
					t.Fatal(err)
				}
				argv := strings.Split(strings.TrimSuffix(string(argvData), "\n"), "\n")
				joined := strings.Join(argv, " ")
				if !strings.Contains(joined, "--print review prompt") {
					t.Errorf("argv %q missing --print review prompt", joined)
				}
				if strings.Contains(joined, "--input-format") || strings.Contains(joined, "--print=") {
					t.Errorf("argv %q unexpectedly used stdin flags on old agy", joined)
				}
				if tc.session != nil && !strings.Contains(joined, "--conversation conv-123") {
					t.Errorf("argv %q missing --conversation conv-123", joined)
				}

				stdin, err := os.ReadFile(filepath.Join(dir, "stdin.txt"))
				if err != nil {
					t.Fatal(err)
				}
				if len(stdin) != 0 {
					t.Errorf("stdin = %q, want empty for argv fallback", string(stdin))
				}

				var fallbacks []LifecycleEvent
				for _, ev := range events {
					if ev.Phase == LifecyclePhaseFallback {
						fallbacks = append(fallbacks, ev)
					}
				}
				if len(fallbacks) != 1 {
					t.Fatalf("fallback lifecycle events = %d, want 1", len(fallbacks))
				}
				msg := fallbacks[0].Message
				for _, want := range []string{"< 1.1.15", "argument list too long", "upgrade agy"} {
					if !strings.Contains(msg, want) {
						t.Errorf("warning %q missing %q", msg, want)
					}
				}
				if !strings.Contains(slogBuf.String(), "argument list too long") {
					t.Errorf("slog warning missing expected text: %q", slogBuf.String())
				}

				// Second Run on the same binary path reuses the cached version probe.
				if _, err := a.Run(context.Background(), RunOpts{Prompt: "second", CWD: dir}); err != nil {
					t.Fatalf("second Run() error = %v", err)
				}
				vcalls, err := os.ReadFile(filepath.Join(dir, "version_calls.txt"))
				if err != nil {
					t.Fatal(err)
				}
				if lines := strings.Count(string(vcalls), "\n"); lines != 1 {
					t.Errorf("--version called %d times, want 1 (cached per binary path)", lines)
				}
			})
		}
	})

	t.Run("new version uses stdin delivery without warning", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("AGY_TEST_DIR", dir)
		bin := writeFakeAgyWithVersion(t, dir, "agy 1.1.15")

		var events []LifecycleEvent
		a := &antigravityAgent{bin: bin}
		if _, err := a.Run(context.Background(), RunOpts{
			Prompt: "review prompt",
			CWD:    dir,
			OnLifecycle: func(e LifecycleEvent) {
				events = append(events, e)
			},
		}); err != nil {
			t.Fatalf("Run() error = %v", err)
		}

		argvData, err := os.ReadFile(filepath.Join(dir, "argv.txt"))
		if err != nil {
			t.Fatal(err)
		}
		joined := strings.Join(strings.Split(strings.TrimSuffix(string(argvData), "\n"), "\n"), " ")
		for _, want := range []string{"--print=", "--input-format stream-json", "--output-format stream-json"} {
			if !strings.Contains(joined, want) {
				t.Errorf("argv %q missing %q", joined, want)
			}
		}
		for _, ev := range events {
			if ev.Phase == LifecyclePhaseFallback {
				t.Errorf("unexpected fallback warning on agy 1.1.15: %+v", ev)
			}
		}
	})
}

func runAgyCollectingFallbacks(t *testing.T, a *antigravityAgent, dir string) []LifecycleEvent {
	t.Helper()
	var fallbacks []LifecycleEvent
	if _, err := a.Run(context.Background(), RunOpts{
		Prompt: "review prompt",
		CWD:    dir,
		OnLifecycle: func(e LifecycleEvent) {
			if e.Phase == LifecyclePhaseFallback {
				fallbacks = append(fallbacks, e)
			}
		},
	}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	return fallbacks
}

func readAgyArgv(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "argv.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(strings.Split(strings.TrimSuffix(string(data), "\n"), "\n"), " ")
}

// An agy whose version cannot be determined must keep working: the adapter
// uses argv delivery, which every agy accepts, instead of stdin flags an old
// agy rejects, and it probes that binary only once.
func TestAntigravityAgent_UndeterminableVersionUsesArgvAndProbesOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture is Unix-only")
	}
	for _, tc := range []struct {
		name    string
		version string
		exit    string
	}{
		{name: "probe exits non-zero", version: "ignored", exit: "2"},
		{name: "unparseable output", version: "agy dev build"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("AGY_TEST_DIR", dir)
			t.Setenv("AGY_TEST_VERSION_EXIT", tc.exit)
			a := &antigravityAgent{bin: writeFakeAgyWithVersion(t, dir, tc.version)}

			var slogBuf bytes.Buffer
			prevLogger := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&slogBuf, &slog.HandlerOptions{Level: slog.LevelWarn})))
			t.Cleanup(func() { slog.SetDefault(prevLogger) })

			for turn := 1; turn <= 2; turn++ {
				fallbacks := runAgyCollectingFallbacks(t, a, dir)
				if len(fallbacks) != 1 {
					t.Fatalf("turn %d: fallback lifecycle events = %d, want 1 per turn", turn, len(fallbacks))
				}
				joined := readAgyArgv(t, dir)
				if !strings.Contains(joined, "--print review prompt") || strings.Contains(joined, "--input-format") {
					t.Fatalf("turn %d: argv %q, want --print <prompt> argv delivery", turn, joined)
				}
			}
			vcalls, err := os.ReadFile(filepath.Join(dir, "version_calls.txt"))
			if err != nil {
				t.Fatal(err)
			}
			if n := strings.Count(string(vcalls), "\n"); n != 1 {
				t.Errorf("--version called %d times, want 1 (undeterminable result cached per binary)", n)
			}
			if n := strings.Count(slogBuf.String(), "argument list too long"); n != 1 {
				t.Errorf("slog fallback warnings = %d, want 1 per probed binary: %q", n, slogBuf.String())
			}
		})
	}
}

// Upgrading agy in place keeps its path, so the cached probe must not outlive
// the binary it described.
func TestAntigravityAgent_InPlaceUpgradeIsProbedAgain(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture is Unix-only")
	}
	dir := t.TempDir()
	t.Setenv("AGY_TEST_DIR", dir)
	bin := writeFakeAgyWithVersion(t, dir, "agy version 1.1.14")
	a := &antigravityAgent{bin: bin}

	if fallbacks := runAgyCollectingFallbacks(t, a, dir); len(fallbacks) != 1 {
		t.Fatalf("old agy: fallback lifecycle events = %d, want 1", len(fallbacks))
	}

	script, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, append(script, []byte("# upgraded\n")...), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGY_TEST_VERSION", "agy version 1.1.15")

	if fallbacks := runAgyCollectingFallbacks(t, a, dir); len(fallbacks) != 0 {
		t.Fatalf("upgraded agy: fallback lifecycle events = %d, want 0", len(fallbacks))
	}
	if joined := readAgyArgv(t, dir); !strings.Contains(joined, "--print=") || !strings.Contains(joined, "--input-format stream-json") {
		t.Fatalf("upgraded agy argv %q, want stdin delivery flags", joined)
	}
}
