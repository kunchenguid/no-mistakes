package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestClaudeAgent_BuildArgs(t *testing.T) {
	ca := &claudeAgent{bin: "/usr/bin/claude"}
	schema := json.RawMessage(`{"type":"object"}`)
	args := ca.buildArgs(schema, "")

	// Default (no opt-out): pristine args, no setting-sources restriction -
	// ordinary repos keep loading project CLAUDE.md/AGENTS.md (backward-compat).
	expected := []string{
		"-p",
		"--verbose",
		"--output-format", "stream-json",
		"--json-schema", `{"type":"object"}`,
		"--dangerously-skip-permissions",
	}

	if len(args) != len(expected) {
		t.Fatalf("expected %d args, got %d: %v", len(expected), len(args), args)
	}
	for i, want := range expected {
		if args[i] != want {
			t.Errorf("arg[%d]: expected %q, got %q", i, want, args[i])
		}
	}
}

func TestClaudeAgent_BuildArgs_NoSchema(t *testing.T) {
	ca := &claudeAgent{bin: "claude"}
	args := ca.buildArgs(nil, "")

	// Without schema, should not include --json-schema flag
	for _, arg := range args {
		if arg == "--json-schema" {
			t.Error("should not include --json-schema when schema is nil")
		}
	}
	// Should still have core args
	if args[0] != "-p" {
		t.Error("missing -p flag")
	}
}

func TestClaudeAgent_BuildArgs_ExtraArgsPrepended(t *testing.T) {
	ca := &claudeAgent{bin: "claude", extraArgs: []string{"--model", "sonnet"}}
	args := ca.buildArgs(nil, "")

	expected := []string{
		"--model", "sonnet",
		"-p",
		"--verbose",
		"--output-format", "stream-json",
		"--dangerously-skip-permissions",
	}
	if len(args) != len(expected) {
		t.Fatalf("expected %d args, got %d: %v", len(expected), len(args), args)
	}
	for i, want := range expected {
		if args[i] != want {
			t.Errorf("arg[%d]: expected %q, got %q", i, want, args[i])
		}
	}
}

func TestClaudeAgent_BuildArgs_UserPermissionModeSuppressesDefault(t *testing.T) {
	tests := [][]string{
		{"--permission-mode", "acceptEdits"},
		{"--permission-mode=plan"},
		{"--dangerously-skip-permissions"},
	}
	for _, extra := range tests {
		ca := &claudeAgent{bin: "claude", extraArgs: extra}
		args := ca.buildArgs(nil, "")

		dangerCount := 0
		for _, a := range args {
			if a == "--dangerously-skip-permissions" {
				dangerCount++
			}
		}
		if len(extra) == 1 && extra[0] == "--dangerously-skip-permissions" {
			if dangerCount != 1 {
				t.Errorf("extra=%v expected single --dangerously-skip-permissions, got %d: %v", extra, dangerCount, args)
			}
		} else if dangerCount != 0 {
			t.Errorf("extra=%v expected no default --dangerously-skip-permissions, got: %v", extra, args)
		}
	}
}

func TestParseClaudeEvents_AssistantMessage(t *testing.T) {
	events := `{"type":"assistant","message":{"usage":{"input_tokens":100,"output_tokens":50},"content":[{"type":"text","text":"hello world"}]}}
`
	var chunks []string
	var usage TokenUsage

	err := parseClaudeEvents(
		context.Background(),
		strings.NewReader(events),
		func(text string) { chunks = append(chunks, text) },
		&usage,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(chunks) != 1 || chunks[0] != "hello world" {
		t.Errorf("expected chunk 'hello world', got %v", chunks)
	}
	if usage.InputTokens != 100 {
		t.Errorf("expected input tokens 100, got %d", usage.InputTokens)
	}
	if usage.OutputTokens != 50 {
		t.Errorf("expected output tokens 50, got %d", usage.OutputTokens)
	}
}

func TestParseClaudeEvents_ResultEvent(t *testing.T) {
	output := map[string]any{"success": true, "summary": "done"}
	outputJSON, _ := json.Marshal(output)
	event := map[string]any{
		"type":              "result",
		"subtype":           "success",
		"structured_output": json.RawMessage(outputJSON),
		"usage": map[string]any{
			"input_tokens":  200,
			"output_tokens": 100,
		},
	}
	line, _ := json.Marshal(event)

	var usage TokenUsage
	var result *claudeResult

	err := parseClaudeEvents(
		context.Background(),
		bytes.NewReader(append(line, '\n')),
		nil,
		&usage,
		&result,
		nil,
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected result event")
	}
	if result.Subtype != "success" {
		t.Errorf("expected subtype 'success', got %q", result.Subtype)
	}
	if result.StructuredOutput == nil {
		t.Fatal("expected structured_output")
	}
}

func TestParseClaudeEvents_LargeAssistantEvent(t *testing.T) {
	largeText := strings.Repeat("x", 128*1024)
	line, err := json.Marshal(map[string]any{
		"type": "assistant",
		"message": map[string]any{
			"usage": map[string]any{
				"input_tokens":  10,
				"output_tokens": 5,
			},
			"content": []map[string]any{{
				"type": "text",
				"text": largeText,
			}},
		},
	})
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}

	var chunks []string
	var usage TokenUsage

	err = parseClaudeEvents(
		context.Background(),
		bytes.NewReader(append(line, '\n')),
		func(text string) { chunks = append(chunks, text) },
		&usage,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(chunks) != 1 || chunks[0] != largeText {
		t.Fatalf("unexpected chunks: got %d chunks", len(chunks))
	}
	if usage.InputTokens != 10 || usage.OutputTokens != 5 {
		t.Fatalf("unexpected usage: %+v", usage)
	}
}

func TestParseClaudeEvents_MultipleEvents(t *testing.T) {
	events := strings.Join([]string{
		`{"type":"assistant","message":{"usage":{"input_tokens":50,"output_tokens":10},"content":[{"type":"text","text":"thinking..."}]}}`,
		`{"type":"assistant","message":{"usage":{"input_tokens":50,"output_tokens":40},"content":[{"type":"text","text":"done"}]}}`,
		`{"type":"result","subtype":"success","structured_output":{"success":true},"usage":{"input_tokens":100,"output_tokens":50}}`,
		"",
	}, "\n")

	var chunks []string
	var usage TokenUsage
	var result *claudeResult

	err := parseClaudeEvents(
		context.Background(),
		strings.NewReader(events),
		func(text string) { chunks = append(chunks, text) },
		&usage,
		&result,
		nil,
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(chunks) != 2 {
		t.Fatalf("expected 2 chunks, got %d: %v", len(chunks), chunks)
	}
	if chunks[0] != "thinking..." {
		t.Errorf("expected first chunk 'thinking...', got %q", chunks[0])
	}
	if chunks[1] != "done" {
		t.Errorf("expected second chunk 'done', got %q", chunks[1])
	}
	// Usage accumulates across assistant events
	if usage.InputTokens != 100 {
		t.Errorf("expected accumulated input tokens 100, got %d", usage.InputTokens)
	}
	if usage.OutputTokens != 50 {
		t.Errorf("expected accumulated output tokens 50, got %d", usage.OutputTokens)
	}
	if result == nil {
		t.Fatal("expected result event")
	}
}

func TestParseClaudeEvents_NoSeparatorForFirstMessage(t *testing.T) {
	events := `{"type":"assistant","message":{"usage":{"input_tokens":10,"output_tokens":5},"content":[{"type":"text","text":"only message"}]}}
`
	var chunks []string
	var usage TokenUsage

	err := parseClaudeEvents(
		context.Background(),
		strings.NewReader(events),
		func(text string) { chunks = append(chunks, text) },
		&usage,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(chunks) != 1 || chunks[0] != "only message" {
		t.Errorf("expected 1 chunk 'only message', got %v", chunks)
	}
}

func TestParseClaudeEvents_NoSeparatorAfterToolOnlyEvent(t *testing.T) {
	// First assistant event has only tool_use (no text), second has text.
	// No separator because no text was emitted before.
	events := strings.Join([]string{
		`{"type":"assistant","message":{"usage":{"input_tokens":10,"output_tokens":5},"content":[{"type":"tool_use","text":""}]}}`,
		`{"type":"assistant","message":{"usage":{"input_tokens":10,"output_tokens":5},"content":[{"type":"text","text":"after tools"}]}}`,
		"",
	}, "\n")

	var chunks []string
	var usage TokenUsage

	err := parseClaudeEvents(
		context.Background(),
		strings.NewReader(events),
		func(text string) { chunks = append(chunks, text) },
		&usage,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(chunks) != 1 || chunks[0] != "after tools" {
		t.Errorf("expected 1 chunk 'after tools', got %v", chunks)
	}
}

func TestParseClaudeEvents_DoesNotSeparateSplitAssistantReply(t *testing.T) {
	events := strings.Join([]string{
		`{"type":"assistant","message":{"usage":{"input_tokens":10,"output_tokens":5},"content":[{"type":"text","text":"hello "}]}}`,
		`{"type":"assistant","message":{"usage":{"input_tokens":10,"output_tokens":5},"content":[{"type":"text","text":"world"}]}}`,
		"",
	}, "\n")

	var chunks []string
	var usage TokenUsage

	err := parseClaudeEvents(
		context.Background(),
		strings.NewReader(events),
		func(text string) { chunks = append(chunks, text) },
		&usage,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(chunks) != 2 {
		t.Fatalf("expected 2 chunks, got %d: %v", len(chunks), chunks)
	}
	if chunks[0] != "hello " || chunks[1] != "world" {
		t.Fatalf("expected streamed reply chunks, got %v", chunks)
	}
}

func TestParseClaudeEvents_SkipsMalformedLines(t *testing.T) {
	events := "not json\n{\"type\":\"assistant\",\"message\":{\"usage\":{\"input_tokens\":10,\"output_tokens\":5},\"content\":[{\"type\":\"text\",\"text\":\"ok\"}]}}\n"

	var chunks []string
	var usage TokenUsage

	err := parseClaudeEvents(
		context.Background(),
		strings.NewReader(events),
		func(text string) { chunks = append(chunks, text) },
		&usage,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(chunks) != 1 || chunks[0] != "ok" {
		t.Errorf("expected 1 chunk 'ok', got %v", chunks)
	}
}

func TestParseClaudeEvents_CacheTokens(t *testing.T) {
	events := `{"type":"assistant","message":{"usage":{"input_tokens":100,"output_tokens":50,"cache_read_input_tokens":30,"cache_creation_input_tokens":10},"content":[]}}
`
	var usage TokenUsage
	err := parseClaudeEvents(context.Background(), strings.NewReader(events), nil, &usage, nil, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if usage.CacheReadTokens != 30 {
		t.Errorf("expected cache read tokens 30, got %d", usage.CacheReadTokens)
	}
	if usage.CacheCreationTokens != 10 {
		t.Errorf("expected cache creation tokens 10, got %d", usage.CacheCreationTokens)
	}
}

func TestParseClaudeEvents_MultipleContentBlocksUsage(t *testing.T) {
	// Claude emits text and StructuredOutput as separate events for one message,
	// repeating the same cumulative usage on each content block.
	events := strings.Join([]string{
		`{"type":"assistant","message":{"id":"msg-1","usage":{"input_tokens":10000,"output_tokens":500,"cache_read_input_tokens":20000,"cache_creation_input_tokens":1000},"content":[{"type":"text","text":"review complete"}]}}`,
		`{"type":"assistant","message":{"id":"msg-1","usage":{"input_tokens":10000,"output_tokens":500,"cache_read_input_tokens":20000,"cache_creation_input_tokens":1000},"content":[{"type":"tool_use","name":"StructuredOutput","input":{"findings":[]}}]}}`,
		`{"type":"result","subtype":"success","structured_output":{"findings":[]},"usage":{"input_tokens":10000,"output_tokens":500,"cache_read_input_tokens":20000,"cache_creation_input_tokens":1000}}`,
		"",
	}, "\n")
	var usage TokenUsage
	var result *claudeResult
	var text strings.Builder
	if err := parseClaudeEvents(context.Background(), strings.NewReader(events), func(chunk string) {
		text.WriteString(chunk)
	}, &usage, &result, nil); err != nil {
		t.Fatal(err)
	}
	if usage.InputTokens != 31_000 || usage.OutputTokens != 500 ||
		usage.CacheReadTokens != 20_000 || usage.CacheCreationTokens != 1_000 ||
		usage.Total() != 31_500 || !usage.Reported || !usage.CacheCreationReported {
		t.Fatalf("usage = %+v, total %d; want one message totaling 31500 tokens", usage, usage.Total())
	}
	if text.String() != "review complete" || result == nil || string(result.StructuredOutput) != `{"findings":[]}` {
		t.Fatalf("text = %q, result = %+v; want both text and structured output", text.String(), result)
	}
}

func TestParseClaudeEvents_CumulativeUsage(t *testing.T) {
	first := `{"type":"assistant","message":{"id":"msg-1","usage":{"input_tokens":10000,"output_tokens":8,"cache_read_input_tokens":20000,"cache_creation_input_tokens":1000},"content":[]}}`
	updated := `{"type":"assistant","message":{"id":"msg-1","usage":{"input_tokens":10000,"output_tokens":500,"cache_read_input_tokens":20000,"cache_creation_input_tokens":1000},"content":[]}}`
	other := `{"type":"assistant","message":{"id":"msg-2","usage":{"input_tokens":10000,"output_tokens":500,"cache_read_input_tokens":20000,"cache_creation_input_tokens":1000},"content":[]}}`
	final := `{"type":"result","subtype":"success","usage":{"input_tokens":10000,"output_tokens":500,"cache_read_input_tokens":20000,"cache_creation_input_tokens":1000}}`
	for _, tc := range []struct {
		name     string
		events   []string
		messages int
	}{
		{"repeated blocks without a final result", []string{updated, updated}, 1},
		{"latest cumulative snapshot without a final result", []string{first, updated}, 1},
		{"distinct messages with identical usage", []string{first, other, updated}, 2},
		{"result without usage keeps message totals", []string{first, other, updated, `{"type":"result","subtype":"error","is_error":true}`}, 2},
		{"final total supersedes incomplete message usage", []string{first, final}, 1},
		{"final total without assistant events", []string{final}, 1},
		{"failed invocation reports its final total", []string{first, `{"type":"result","subtype":"error","is_error":true,"usage":{"input_tokens":10000,"output_tokens":500,"cache_read_input_tokens":20000,"cache_creation_input_tokens":1000}}`}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var usage TokenUsage
			if err := parseClaudeEvents(context.Background(), strings.NewReader(strings.Join(tc.events, "\n")), nil, &usage, nil, nil); err != nil {
				t.Fatal(err)
			}
			if usage.InputTokens != 31_000*tc.messages || usage.OutputTokens != 500*tc.messages ||
				usage.CacheReadTokens != 20_000*tc.messages || usage.CacheCreationTokens != 1_000*tc.messages ||
				usage.Total() != 31_500*tc.messages || !usage.Reported || !usage.CacheCreationReported {
				t.Fatalf("usage = %+v, total %d; want %d messages totaling %d tokens", usage, usage.Total(), tc.messages, 31_500*tc.messages)
			}
		})
	}
}

func TestParseClaudeEvents_ContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel immediately

	// Create a reader that would block — but context cancellation should stop parsing
	events := `{"type":"assistant","message":{"usage":{"input_tokens":10,"output_tokens":5},"content":[{"type":"text","text":"ok"}]}}
`
	var usage TokenUsage
	err := parseClaudeEvents(ctx, strings.NewReader(events), nil, &usage, nil, nil)
	if err == nil {
		t.Fatal("expected error from cancelled context")
	}
}

func TestParseClaudeEvents_ErrorResult(t *testing.T) {
	events := `{"type":"result","subtype":"error","is_error":true,"structured_output":null,"usage":{"input_tokens":0,"output_tokens":0}}
`
	var usage TokenUsage
	var result *claudeResult

	err := parseClaudeEvents(context.Background(), strings.NewReader(events), nil, &usage, &result, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected result")
	}
	if !result.IsError {
		t.Error("expected IsError to be true")
	}
}

func TestClaudeAgent_FinalizeResult_NoSchemaAllowsTextOnly(t *testing.T) {
	result, err := finalizeClaudeResult(&claudeResult{
		Subtype: "success",
		text:    "All tests pass. Here's what I fixed:",
	}, nil, TokenUsage{InputTokens: 10, OutputTokens: 5})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Text != "All tests pass. Here's what I fixed:" {
		t.Errorf("unexpected text: %q", result.Text)
	}
	if result.Output != nil {
		t.Fatalf("expected nil structured output, got %s", string(result.Output))
	}
	if result.Usage.InputTokens != 10 || result.Usage.OutputTokens != 5 {
		t.Errorf("unexpected usage: %+v", result.Usage)
	}
}

func TestClaudeAgent_FinalizeResult_WithSchemaRequiresStructuredOutput(t *testing.T) {
	_, err := finalizeClaudeResult(&claudeResult{Subtype: "success", text: "plain text"}, json.RawMessage(`{"type":"object"}`), TokenUsage{})
	if err == nil {
		t.Fatal("expected error when structured output is missing")
	}
	if !errors.Is(err, errNoStructuredOutput) {
		t.Fatalf("expected errNoStructuredOutput, got: %v", err)
	}
}

func TestClaudeAgent_FinalizeResult_PassesIncompleteStructuredOutputToStep(t *testing.T) {
	// Schema validation lives in the pipeline steps, which own their own
	// output contracts (issue #703); the adapter only fails closed when a
	// requested schema came back with no structured output at all. An
	// incomplete-but-present payload must therefore pass through here so
	// the step's fail-closed path, not a subprocess retry, handles it.
	tests := []struct {
		name   string
		output json.RawMessage
		schema json.RawMessage
	}{
		{
			name:   "review risk fields",
			output: json.RawMessage(`{"findings":[]}`),
			schema: json.RawMessage(`{"type":"object","properties":{"findings":{"type":"array"},"risk_level":{"type":"string"},"risk_rationale":{"type":"string"},"risk_scope":{"type":"string"}},"required":["findings","risk_level","risk_rationale","risk_scope"]}`),
		},
		{
			name:   "test evidence fields",
			output: json.RawMessage(`{"findings":[],"summary":""}`),
			schema: json.RawMessage(`{"type":"object","properties":{"findings":{"type":"array"},"summary":{"type":"string"},"tested":{"type":"array"},"testing_summary":{"type":"string"},"artifacts":{"type":"array"}},"required":["findings","summary","tested","testing_summary","artifacts"]}`),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := finalizeClaudeResult(&claudeResult{Subtype: "success", StructuredOutput: tt.output}, tt.schema, TokenUsage{})
			if err != nil {
				t.Fatalf("adapter must pass incomplete structured output to the step layer: %v", err)
			}
			if string(result.Output) != string(tt.output) {
				t.Fatalf("structured output was altered: %s", result.Output)
			}
		})
	}
}

func TestClaudeAgent_FinalizeResult_ErrorSubtypeNotRetryable(t *testing.T) {
	_, err := finalizeClaudeResult(&claudeResult{Subtype: "error", IsError: true}, json.RawMessage(`{"type":"object"}`), TokenUsage{})
	if err == nil {
		t.Fatal("expected error for error subtype")
	}
	if errors.Is(err, errNoStructuredOutput) {
		t.Fatal("error subtype should not be retryable")
	}
}

func TestParseClaudeEvents_ResultCapturesRawEvent(t *testing.T) {
	events := `{"type":"result","subtype":"success","is_error":false,"structured_output":null}` + "\n"

	var usage TokenUsage
	var result *claudeResult

	err := parseClaudeEvents(context.Background(), strings.NewReader(events), nil, &usage, &result, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected result event")
	}
	if result.rawEvent == nil {
		t.Fatal("expected rawEvent to be captured")
	}
	if !strings.Contains(string(result.rawEvent), `"subtype":"success"`) {
		t.Errorf("rawEvent should contain original JSON, got: %s", string(result.rawEvent))
	}
}

// TestClaudeAgent_BuildArgs_SuppressesProjectMemoryUnderOptOut locks in the
// claude project-settings contract UNDER the trusted opt-out: load only
// user-level settings/memory, never the target repo's project/local
// CLAUDE.md/AGENTS.md or settings. Verified empirically: with project memory
// loaded claude adopts the firstmate identity; with --setting-sources user it
// does not.
func TestClaudeAgent_BuildArgs_SuppressesProjectMemoryUnderOptOut(t *testing.T) {
	ca := &claudeAgent{bin: "claude", disableProjectSettings: true}
	args := ca.buildArgs(nil, "")
	if !claudeArgsContainPair(args, "--setting-sources", "user") {
		t.Errorf("buildArgs = %v, want a `--setting-sources user` pair", args)
	}
}

// TestClaudeAgent_BuildArgs_NoSuppressionWithoutOptOut is the backward-compat
// guarantee: without the opt-out, claude adds no setting-sources restriction and
// loads its project memory exactly as before.
func TestClaudeAgent_BuildArgs_NoSuppressionWithoutOptOut(t *testing.T) {
	ca := &claudeAgent{bin: "claude"}
	args := ca.buildArgs(nil, "")
	for _, a := range args {
		if a == "--setting-sources" {
			t.Errorf("buildArgs = %v, must not restrict setting-sources when the repo did not opt out", args)
		}
	}
}

// TestClaudeAgent_BuildArgs_UserSettingSourcesOverrideWins ensures an operator
// who pinned their own --setting-sources is not double-set even under opt-out.
func TestClaudeAgent_BuildArgs_UserSettingSourcesOverrideWins(t *testing.T) {
	ca := &claudeAgent{bin: "claude", disableProjectSettings: true, extraArgs: []string{"--setting-sources", "user,project"}}
	args := ca.buildArgs(nil, "")
	if claudeArgsContainPair(args, "--setting-sources", "user") {
		t.Errorf("buildArgs = %v, must not add default over a user --setting-sources", args)
	}
}

type claudeStdinObservation struct {
	Args   []string `json:"args"`
	Bytes  int      `json:"bytes"`
	SHA256 string   `json:"sha256"`
	EOF    bool     `json:"eof"`
}

func TestClaudeAgent_LargePromptUsesExactStdinForColdAndResumedRuns(t *testing.T) {
	marker := "CLAUDE_STDIN_SECRET_MARKER_7f9c_"
	prompt := marker + strings.Repeat("x", 2*1024*1024) + "_END"
	sum := sha256.Sum256([]byte(prompt))
	wantHash := hex.EncodeToString(sum[:])
	schema := json.RawMessage(`{"type":"object","required":["ok"]}`)

	for _, tc := range []struct {
		name      string
		sessionID string
	}{
		{name: "cold"},
		{name: "resumed", sessionID: "session-123"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observationPath := filepath.Join(t.TempDir(), "observation.json")
			t.Setenv("NM_CLAUDE_STDIN_HELPER", "read")
			t.Setenv("NM_CLAUDE_STDIN_OBSERVATION", observationPath)
			a := newClaudeStdinHelperAgent(t)
			opts := RunOpts{Prompt: prompt, CWD: t.TempDir(), JSONSchema: schema}
			if tc.sessionID != "" {
				opts.Session = &SessionRef{ID: tc.sessionID}
			}

			result, err := a.runOnce(context.Background(), opts)
			if err != nil {
				t.Fatalf("runOnce with 2 MiB prompt: %v", err)
			}
			if result.SessionID != "helper-session" {
				t.Fatalf("session ID = %q, want helper-session", result.SessionID)
			}

			data, err := os.ReadFile(observationPath)
			if err != nil {
				t.Fatalf("read helper observation: %v", err)
			}
			var got claudeStdinObservation
			if err := json.Unmarshal(data, &got); err != nil {
				t.Fatalf("parse helper observation: %v", err)
			}
			if got.Bytes != len(prompt) || got.SHA256 != wantHash || !got.EOF {
				t.Fatalf("stdin observation = %+v, want bytes=%d sha256=%s EOF", got, len(prompt), wantHash)
			}
			for _, arg := range got.Args {
				if strings.Contains(arg, marker) || strings.Contains(arg, prompt[len(prompt)-32:]) {
					t.Fatalf("prompt bytes leaked into argv: arg length %d", len(arg))
				}
			}
			for _, pair := range [][2]string{{"--output-format", "stream-json"}, {"--json-schema", string(schema)}, {"--setting-sources", "user"}} {
				if !claudeArgsContainPair(got.Args, pair[0], pair[1]) {
					t.Errorf("argv %v missing %q %q", got.Args, pair[0], pair[1])
				}
			}
			for _, flag := range []string{"-p", "--verbose", "--dangerously-skip-permissions"} {
				if !slicesContain(got.Args, flag) {
					t.Errorf("argv %v missing %q", got.Args, flag)
				}
			}
			if tc.sessionID == "" {
				if slicesContain(got.Args, "--resume") {
					t.Fatalf("cold argv unexpectedly contains --resume: %v", got.Args)
				}
			} else if !claudeArgsContainPair(got.Args, "--resume", tc.sessionID) {
				t.Fatalf("resumed argv %v missing session ID", got.Args)
			}
		})
	}
}

func TestClaudeAgent_EarlyExitWithoutReadingLargeStdinDoesNotLeakGoroutines(t *testing.T) {
	t.Setenv("NM_CLAUDE_STDIN_HELPER", "exit-early")
	a := newClaudeStdinHelperAgent(t)
	prompt := strings.Repeat("e", 2*1024*1024)
	before := runtime.NumGoroutine()

	for i := 0; i < 8; i++ {
		started := time.Now()
		_, err := a.runOnce(context.Background(), RunOpts{Prompt: prompt, CWD: t.TempDir()})
		if err == nil {
			t.Fatal("early helper exit unexpectedly succeeded")
		}
		if time.Since(started) > 3*time.Second {
			t.Fatalf("early helper exit took too long: %v", time.Since(started))
		}
	}

	deadline := time.Now().Add(3 * time.Second)
	for runtime.NumGoroutine() > before+2 && time.Now().Before(deadline) {
		runtime.Gosched()
		time.Sleep(20 * time.Millisecond)
	}
	if got := runtime.NumGoroutine(); got > before+2 {
		t.Fatalf("goroutines grew from %d to %d after early stdin exits", before, got)
	}
}

func TestClaudeAgent_CancellationWithBlockedStdinAndInheritedPipesIsBounded(t *testing.T) {
	for _, mode := range []string{"block", "spawn-grandchild"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("NM_CLAUDE_STDIN_HELPER", mode)
			ready := filepath.Join(t.TempDir(), "ready")
			t.Setenv("NM_CLAUDE_STDIN_READY", ready)
			t.Setenv("NM_CLAUDE_STDIN_PID", filepath.Join(t.TempDir(), "grandchild.pid"))
			a := newClaudeStdinHelperAgent(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := a.runOnce(ctx, RunOpts{Prompt: strings.Repeat("p", 2*1024*1024), CWD: t.TempDir()})
				done <- err
			}()

			waitForClaudeHelperFile(t, ready, 5*time.Second)
			if mode == "block" {
				cancel()
			}
			select {
			case <-done:
			case <-time.After(6 * time.Second):
				cancel()
				t.Fatal("Claude run did not complete after cancellation or clean leader exit")
			}
		})
	}
}

// The testdata/claude_*.jsonl streams are recorded from Claude Code 2.1.289
// against a local stand-in for the API, without the init event.
func TestClaudeAgent_RetriesOnlyATerminalTransientAPIError(t *testing.T) {
	defer withFastBackoff(t)()

	for _, tc := range []struct {
		name         string
		fixture      string
		banner       string
		wantAttempts int
		wantErr      string
	}{
		{
			name:         "terminal 529",
			fixture:      "claude_terminal_529.jsonl",
			wantAttempts: claudeMaxRetries + 1,
			wantErr:      "claude exited: exit status 1: API error status 529: API Error: Repeated 529 Overloaded errors. The API is at capacity \u2014 this is usually temporary. Try again in a moment. If it persists, check your inference gateway (127.0.0.1:48529).",
		},
		{
			name:         "terminal 429",
			fixture:      "claude_terminal_429.jsonl",
			wantAttempts: claudeMaxRetries + 1,
			wantErr:      "claude exited: exit status 1: API error status 429: API Error: Request rejected (429) \u00b7 Number of request tokens has exceeded your per-minute rate limit",
		},
		{
			name:         "recovered 529 then max turns",
			fixture:      "claude_recovered_529_max_turns.jsonl",
			wantAttempts: 1,
			wantErr:      "claude exited: exit status 1: result subtype=error_max_turns",
		},
		{
			name:         "prose quoting 429 then max turns",
			fixture:      "claude_prose_429_max_turns.jsonl",
			wantAttempts: 1,
			wantErr:      "claude exited: exit status 1: result subtype=error_max_turns",
		},
		{
			name:         "usage limit",
			fixture:      "claude_usage_limit.jsonl",
			wantAttempts: 1,
			wantErr:      "claude exited: exit status 1: API error status 429: You've hit your session limit \u00b7 resets 10:53pm (UTC)",
		},
		{
			name:         "permanent 400",
			fixture:      "claude_terminal_400.jsonl",
			wantAttempts: 1,
			wantErr:      "claude exited: exit status 1: API error status 400: Prompt is too long \u00b7 the request is ~250000 tokens (limit 200000) but this conversation is only ~2372 tokens \u2014 the rest is system prompt, tool definitions, and attachment content. A single-exchange conversation cannot be compacted; reduce attached files/tools or start with less context.",
		},
		{
			name:         "empty stdout and stderr",
			wantAttempts: 1,
			wantErr:      "claude exited: exit status 1: no stderr or stdout output",
		},
		{
			name:         "plain-text banner on stdout",
			banner:       "\n  \nYou've hit your weekly limit \u00b7 resets Jul 9 at 9pm (America/Chicago)\n",
			wantAttempts: 1,
			wantErr:      "claude exited: exit status 1: stdout: You've hit your weekly limit \u00b7 resets Jul 9 at 9pm (America/Chicago)",
		},
		{
			// The 2026-09-27 incident shape: the CLI's DNS-failure banner on
			// stdout, empty stderr, no api_error_status. Transient, so every
			// bounded attempt runs before the failure surfaces.
			name:         "EAI_AGAIN banner on stdout",
			banner:       "API Error: Can't reach the API server — check your internet or DNS (EAI_AGAIN)\n",
			wantAttempts: claudeMaxRetries + 1,
			wantErr:      "claude exited: exit status 1: stdout: API Error: Can't reach the API server — check your internet or DNS (EAI_AGAIN)",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := ""
			if tc.fixture != "" {
				abs, err := filepath.Abs(filepath.Join("testdata", tc.fixture))
				if err != nil {
					t.Fatalf("resolve fixture: %v", err)
				}
				fixture = abs
			}
			t.Setenv("NM_CLAUDE_STDIN_HELPER", "replay-then-fail")
			t.Setenv("NM_CLAUDE_STDIN_FIXTURE", fixture)
			t.Setenv("NM_CLAUDE_STDIN_BANNER", tc.banner)
			a := newClaudeStdinHelperAgent(t)

			attempts := 0
			_, err := a.Run(context.Background(), RunOpts{
				Prompt:    "review",
				CWD:       t.TempDir(),
				OnAttempt: func(Attempt) { attempts++ },
			})
			if err == nil {
				t.Fatal("Run succeeded, want the exit error")
			}
			if attempts != tc.wantAttempts {
				t.Errorf("attempts = %d, want %d", attempts, tc.wantAttempts)
			}
			if err.Error() != tc.wantErr {
				t.Errorf("error = %q, want %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestClaudeAgent_RetriesEAIAGAINThenSucceeds(t *testing.T) {
	defer withFastBackoff(t)()

	t.Setenv("NM_CLAUDE_STDIN_HELPER", "transient-then-succeed")
	t.Setenv("NM_CLAUDE_STDIN_COUNT_FILE", filepath.Join(t.TempDir(), "attempts"))
	t.Setenv("NM_CLAUDE_STDIN_TRANSIENT_REMAIN", "1")
	t.Setenv("NM_CLAUDE_STDIN_BANNER", "API Error: Can't reach the API server — check your internet or DNS (EAI_AGAIN)\n")
	a := newClaudeStdinHelperAgent(t)

	attempts := 0
	res, err := a.Run(context.Background(), RunOpts{
		Prompt:    "review",
		CWD:       t.TempDir(),
		OnAttempt: func(Attempt) { attempts++ },
	})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if attempts != 2 {
		t.Errorf("attempts = %d, want 2 (one transient DNS failure, then success)", attempts)
	}
	if res == nil || res.Output == nil {
		t.Errorf("result = %+v, want the helper's structured output", res)
	}
}

func TestClaudeAgent_RetriesTerminalNetworkErrors(t *testing.T) {
	defer withFastBackoff(t)()

	// Oracle: Claude Code 2.1.301's recorded network failures end with is_error,
	// terminal_reason=api_error and a null api_error_status. Replaying that
	// protocol must retry; dropping its result text used to stop at attempt 1.
	for _, code := range []string{"EAI_AGAIN", "ENOTFOUND", "ECONNREFUSED", "ECONNRESET", "ETIMEDOUT", "Request timed out"} {
		for _, mode := range []string{"fresh", "resume", "exhausted", "permanent"} {
			t.Run(code+"/"+mode, func(t *testing.T) {
				message := "API Error: Can't reach the API server — check your internet or DNS (" + code + ")"
				if code == "Request timed out" {
					message = code
				}
				status := "null"
				if mode == "permanent" {
					status = "400"
					message = "Invalid request quoting " + code
				}
				text, err := json.Marshal(message)
				if err != nil {
					t.Fatal(err)
				}
				t.Setenv("NM_CLAUDE_STDIN_HELPER", "transient-then-succeed")
				t.Setenv("NM_CLAUDE_STDIN_COUNT_FILE", filepath.Join(t.TempDir(), "attempts"))
				t.Setenv("NM_CLAUDE_STDIN_TRANSIENT_REMAIN", "1")
				t.Setenv("NM_CLAUDE_STDIN_BANNER", `{"type":"result","subtype":"success","is_error":true,"terminal_reason":"api_error","api_error_status":`+status+`,"result":`+string(text)+"}\n")
				wantAttempts := 2
				wantFailure := mode == "exhausted" || mode == "permanent"
				if mode == "exhausted" {
					t.Setenv("NM_CLAUDE_STDIN_TRANSIENT_REMAIN", "10")
					wantAttempts = 4 // Initial invocation plus three bounded retries.
				} else if mode == "permanent" {
					wantAttempts = 1
				}
				attempts := 0
				opts := RunOpts{
					Prompt:    "review",
					CWD:       t.TempDir(),
					OnAttempt: func(Attempt) { attempts++ },
				}
				if mode == "resume" {
					opts.Session = &SessionRef{ID: "helper-session"}
					t.Setenv("NM_CLAUDE_STDIN_EXPECT_RESUME", "helper-session")
				}
				res, err := newClaudeStdinHelperAgent(t).Run(context.Background(), opts)
				if attempts != wantAttempts {
					t.Errorf("attempts = %d, want %d", attempts, wantAttempts)
				}
				if wantFailure {
					if err == nil || !strings.Contains(err.Error(), message) {
						t.Fatalf("error = %v, want terminal diagnostic %q", err, message)
					}
				} else if err != nil || res == nil || string(res.Output) != `{"ok":true}` {
					t.Fatalf("Run = %+v, %v, want recovered structured output", res, err)
				}
			})
		}
	}
}

func TestClaudeAgent_NonzeroExitAfterUsableResultFinalizesIt(t *testing.T) {
	t.Setenv("NM_CLAUDE_STDIN_HELPER", "result-then-fail")
	a := newClaudeStdinHelperAgent(t)

	res, err := a.Run(context.Background(), RunOpts{
		Prompt:     "review",
		CWD:        t.TempDir(),
		JSONSchema: json.RawMessage(`{"type":"object","required":["ok"]}`),
	})
	if err != nil {
		t.Fatalf("Run = %v, want the finished result despite the nonzero exit", err)
	}
	if string(res.Output) != `{"ok":true}` {
		t.Errorf("Output = %s, want {\"ok\":true}", res.Output)
	}
}

func TestClaudeAgent_NonzeroExitAfterTextResultIsAcceptedAndNoted(t *testing.T) {
	t.Setenv("NM_CLAUDE_STDIN_HELPER", "result-then-fail")
	a := newClaudeStdinHelperAgent(t)

	var chunks []string
	res, err := a.Run(context.Background(), RunOpts{
		Prompt:  "review",
		CWD:     t.TempDir(),
		OnChunk: func(s string) { chunks = append(chunks, s) },
	})
	if err != nil {
		t.Fatalf("Run = %v, want the finished text result despite the nonzero exit", err)
	}
	if res.Text != "ok" {
		t.Errorf("Text = %q, want ok", res.Text)
	}
	if !strings.Contains(strings.Join(chunks, "\n"), "claude exited after completing its result: exit status 1") {
		t.Errorf("chunks = %q, want the exit note", chunks)
	}
}

func TestClaudeAgent_NonzeroExitAfterResultMissingStructuredOutputFails(t *testing.T) {
	t.Setenv("NM_CLAUDE_STDIN_HELPER", "unstructured-result-then-fail")
	a := newClaudeStdinHelperAgent(t)

	_, err := a.runOnce(context.Background(), RunOpts{
		Prompt:     "review",
		CWD:        t.TempDir(),
		JSONSchema: json.RawMessage(`{"type":"object"}`),
	})
	if err == nil || !strings.Contains(err.Error(), "claude exited: exit status 1") {
		t.Fatalf("err = %v, want the exit error", err)
	}
}

func TestClaudeStdoutTail(t *testing.T) {
	long := strings.Repeat("x", 5000)
	for _, tc := range []struct {
		name   string
		writes []string
		want   string
	}{
		{name: "split writes", writes: []string{"usage li", "mit reached\n"}, want: "stdout: usage limit reached"},
		{name: "final line without newline", writes: []string{"first\nlast words"}, want: "stdout: first | last words"},
		{name: "event lines filtered", writes: []string{"{\"type\":\"assistant\"}\nbanner\n{\"type\":\"result\"}\n"}, want: "stdout: banner"},
		{name: "three line limit", writes: []string{"a\nb\nc\nd\n"}, want: "stdout: b | c | d"},
		{name: "long line is truncated", writes: []string{long + "\nafter\n"}, want: "stdout: " + strings.Repeat("x", claudeStdoutTailLineRune) + "... | after"},
		{name: "long line spanning writes is truncated once", writes: []string{long, long, "\nafter\n"}, want: "stdout: " + strings.Repeat("x", claudeStdoutTailLineRune) + "... | after"},
		{name: "long unterminated line", writes: []string{long}, want: "stdout: " + strings.Repeat("x", claudeStdoutTailLineRune) + "..."},
		{name: "nothing", writes: []string{"\n  \n"}, want: claudeNoOutputEvidence},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var tail claudeStdoutTail
			for _, w := range tc.writes {
				if _, err := tail.Write([]byte(w)); err != nil {
					t.Fatalf("Write: %v", err)
				}
			}
			if got := tail.evidence(nil); got != tc.want {
				t.Errorf("evidence = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestClaudeAgent_NonzeroExitStillFailsWhenNativeChildrenMustComplete(t *testing.T) {
	t.Setenv("NM_CLAUDE_STDIN_HELPER", "result-then-fail")
	a := newClaudeStdinHelperAgent(t)

	_, err := a.runOnce(context.Background(), RunOpts{
		Prompt:                   "test",
		CWD:                      t.TempDir(),
		JSONSchema:               json.RawMessage(`{"type":"object","required":["ok"]}`),
		RequireCompletedChildren: true,
	})
	if err == nil || !strings.Contains(err.Error(), "claude exited: exit status 1") {
		t.Fatalf("err = %v, want the exit error", err)
	}
}

// Issue #1659: a turn whose result is already on stdout must not idle until its
// budget while background work holds the session open. The 10s context stands
// in for the step budget; the helper's background work outlasts it.
func TestClaudeAgent_BackgroundWorkAfterResult(t *testing.T) {
	t.Setenv("NM_CLAUDE_STDIN_HELPER", "result-background-result")
	old := claudeResultGrace
	claudeResultGrace = 200 * time.Millisecond
	t.Cleanup(func() { claudeResultGrace = old })
	run := func(requireCompletedChildren bool) (*Result, error, time.Duration) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		start := time.Now()
		res, err := newClaudeStdinHelperAgent(t).runOnce(ctx, RunOpts{
			Prompt:                   "test",
			CWD:                      t.TempDir(),
			JSONSchema:               json.RawMessage(`{"type":"object","required":["ok"]}`),
			RequireCompletedChildren: requireCompletedChildren,
		})
		return res, err, time.Since(start)
	}

	t.Run("completed children required fails promptly", func(t *testing.T) {
		_, err, took := run(true)
		if err == nil || !strings.Contains(err.Error(), "background work outlived the result") {
			t.Fatalf("err = %v, want the background-work refusal", err)
		}
		if took > 5*time.Second {
			t.Fatalf("took %s, want a prompt failure inside the budget", took)
		}
	})
	t.Run("otherwise ends on the result", func(t *testing.T) {
		res, err, took := run(false)
		if err != nil {
			t.Fatalf("err = %v, want the finished result", err)
		}
		if string(res.Output) != `{"ok":true}` {
			t.Fatalf("output = %s, want the first result", res.Output)
		}
		if took > 5*time.Second {
			t.Fatalf("took %s, want the result after a short grace", took)
		}
	})
}

// Issue #1740: raising the foreground command limit through RunOpts.Env must
// reach the claude process and must not weaken the #1449 refusal: a result with
// background work still running stays unverified.
func TestClaudeAgent_ForegroundLimitEnvReachesProcessAndBackgroundWorkStillFails(t *testing.T) {
	envOut := filepath.Join(t.TempDir(), "env")
	t.Setenv("NM_CLAUDE_STDIN_HELPER", "result-background-result")
	t.Setenv("NM_CLAUDE_STDIN_ENV_OUT", envOut)
	old := claudeResultGrace
	claudeResultGrace = 200 * time.Millisecond
	t.Cleanup(func() { claudeResultGrace = old })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err := newClaudeStdinHelperAgent(t).runOnce(ctx, RunOpts{
		Prompt:                   "test",
		CWD:                      t.TempDir(),
		JSONSchema:               json.RawMessage(`{"type":"object","required":["ok"]}`),
		RequireCompletedChildren: true,
		Env:                      []string{"BASH_DEFAULT_TIMEOUT_MS=420000", "BASH_MAX_TIMEOUT_MS=420000"},
	})
	if err == nil || !strings.Contains(err.Error(), "claude completion is unverified: background work outlived the result") {
		t.Fatalf("err = %v, want the unverified-completion refusal", err)
	}
	got, readErr := os.ReadFile(envOut)
	if readErr != nil {
		t.Fatalf("read env record: %v", readErr)
	}
	if string(got) != "420000 420000" {
		t.Fatalf("claude saw %q, want the raised foreground limits", got)
	}
}

func TestClaudeAgent_NonzeroExitWithoutUsableResultStillFails(t *testing.T) {
	for _, tc := range []struct {
		name    string
		fixture string
	}{
		{name: "no output"},
		{name: "error result", fixture: "claude_prose_429_max_turns.jsonl"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := ""
			if tc.fixture != "" {
				fixture, _ = filepath.Abs(filepath.Join("testdata", tc.fixture))
			}
			t.Setenv("NM_CLAUDE_STDIN_HELPER", "replay-then-fail")
			t.Setenv("NM_CLAUDE_STDIN_FIXTURE", fixture)
			a := newClaudeStdinHelperAgent(t)
			_, err := a.runOnce(context.Background(), RunOpts{
				Prompt:     "review",
				CWD:        t.TempDir(),
				JSONSchema: json.RawMessage(`{"type":"object"}`),
			})
			if err == nil || !strings.Contains(err.Error(), "claude exited: exit status 1") {
				t.Fatalf("err = %v, want the exit error", err)
			}
		})
	}
}

func newClaudeStdinHelperAgent(t *testing.T) *claudeAgent {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("current test executable: %v", err)
	}
	return &claudeAgent{
		bin:                    exe,
		extraArgs:              []string{"-test.run=^TestClaudeStdinHelper$", "--"},
		disableProjectSettings: true,
	}
}

func TestClaudeStdinHelper(t *testing.T) {
	mode := os.Getenv("NM_CLAUDE_STDIN_HELPER")
	if mode == "" {
		return
	}
	args := argsAfterDoubleDash(os.Args)
	switch mode {
	case "exit-early":
		os.Exit(0)
	case "block":
		_ = os.WriteFile(os.Getenv("NM_CLAUDE_STDIN_READY"), []byte("ready"), 0o644)
		for {
			time.Sleep(time.Second)
		}
	case "spawn-grandchild":
		child := exec.Command(os.Args[0], "-test.run=^TestClaudeStdinHelper$")
		child.Env = append(os.Environ(), "NM_CLAUDE_STDIN_HELPER=grandchild")
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			os.Exit(2)
		}
		_ = os.WriteFile(os.Getenv("NM_CLAUDE_STDIN_PID"), []byte(strconv.Itoa(child.Process.Pid)), 0o644)
		_ = os.WriteFile(os.Getenv("NM_CLAUDE_STDIN_READY"), []byte("ready"), 0o644)
		emitClaudeHelperResult()
		return
	case "grandchild":
		for {
			time.Sleep(time.Second)
		}
	case "replay":
		stream, err := os.ReadFile(os.Getenv("NM_CLAUDE_STDIN_FIXTURE"))
		if err != nil {
			os.Exit(6)
		}
		_, _ = os.Stdout.Write(stream)
		os.Exit(0)
	case "replay-then-fail":
		if fixture := os.Getenv("NM_CLAUDE_STDIN_FIXTURE"); fixture != "" {
			stream, err := os.ReadFile(fixture)
			if err != nil {
				os.Exit(6)
			}
			_, _ = os.Stdout.Write(stream)
		}
		_, _ = io.WriteString(os.Stdout, os.Getenv("NM_CLAUDE_STDIN_BANNER"))
		os.Exit(1)
	case "transient-then-succeed":
		// Validate each subprocess invocation, including retries, against the
		// caller's requested conversation before emitting any result.
		if session := os.Getenv("NM_CLAUDE_STDIN_EXPECT_RESUME"); session != "" && !claudeArgsContainPair(args, "--resume", session) {
			t.Fatalf("argv %v missing --resume %s", args, session)
		}
		// Fails NM_CLAUDE_STDIN_TRANSIENT_REMAIN invocations (banner on stdout,
		// exit 1), counted through NM_CLAUDE_STDIN_COUNT_FILE because every
		// retry attempt is a fresh process, then emits a success result.
		remain := 0
		if v := os.Getenv("NM_CLAUDE_STDIN_TRANSIENT_REMAIN"); v != "" {
			remain, _ = strconv.Atoi(v)
		}
		count := 0
		if data, err := os.ReadFile(os.Getenv("NM_CLAUDE_STDIN_COUNT_FILE")); err == nil {
			count, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		}
		if count < remain {
			_ = os.WriteFile(os.Getenv("NM_CLAUDE_STDIN_COUNT_FILE"), []byte(strconv.Itoa(count+1)), 0o644)
			_, _ = io.WriteString(os.Stdout, os.Getenv("NM_CLAUDE_STDIN_BANNER"))
			os.Exit(1)
		}
		emitClaudeHelperResult()
		return
	case "result-background-result":
		// Replays issue #1659's captured stream: a result, background work that
		// holds the session open, a second result once that work ends, then EOF.
		if out := os.Getenv("NM_CLAUDE_STDIN_ENV_OUT"); out != "" {
			_ = os.WriteFile(out, []byte(os.Getenv("BASH_DEFAULT_TIMEOUT_MS")+" "+os.Getenv("BASH_MAX_TIMEOUT_MS")), 0o644)
		}
		emitClaudeHelperResult()
		time.Sleep(30 * time.Second)
		_, _ = io.WriteString(os.Stdout, `{"type":"system","subtype":"task_notification","session_id":"helper-session"}`+"\n")
		_, _ = io.WriteString(os.Stdout, `{"type":"result","subtype":"success","session_id":"helper-session","structured_output":{"ok":false}}`+"\n")
		return
	case "result-then-fail":
		emitClaudeHelperResult()
		os.Exit(1)
	case "unstructured-result-then-fail":
		_, _ = io.WriteString(os.Stdout, `{"type":"result","subtype":"success","session_id":"helper-session"}`+"\n")
		os.Exit(1)
	case "instructions":
		stdin, err := io.ReadAll(os.Stdin)
		if err != nil {
			os.Exit(3)
		}
		observation := claudeInstructionsObservation{Args: args, Stdin: string(stdin)}
		for i, arg := range args {
			if arg == "--append-system-prompt-file" && i+1 < len(args) {
				content, err := os.ReadFile(args[i+1])
				if err != nil {
					os.Exit(6)
				}
				observation.Path, observation.Instructions = args[i+1], string(content)
			}
		}
		data, _ := json.Marshal(observation)
		if err := os.WriteFile(os.Getenv("NM_CLAUDE_STDIN_OBSERVATION"), data, 0o644); err != nil {
			os.Exit(4)
		}
		emitClaudeHelperResult()
		return
	case "read":
		prompt, err := io.ReadAll(os.Stdin)
		if err != nil {
			os.Exit(3)
		}
		sum := sha256.Sum256(prompt)
		observation := claudeStdinObservation{
			Args:   args,
			Bytes:  len(prompt),
			SHA256: hex.EncodeToString(sum[:]),
			EOF:    true,
		}
		data, _ := json.Marshal(observation)
		if err := os.WriteFile(os.Getenv("NM_CLAUDE_STDIN_OBSERVATION"), data, 0o644); err != nil {
			os.Exit(4)
		}
		emitClaudeHelperResult()
		return
	default:
		os.Exit(5)
	}
}

func emitClaudeHelperResult() {
	_, _ = io.WriteString(os.Stdout, `{"type":"assistant","session_id":"helper-session","message":{"model":"helper-model","usage":{"input_tokens":1,"output_tokens":1},"content":[{"type":"text","text":"ok"}]}}`+"\n")
	_, _ = io.WriteString(os.Stdout, `{"type":"result","subtype":"success","session_id":"helper-session","structured_output":{"ok":true}}`+"\n")
}

func argsAfterDoubleDash(args []string) []string {
	for i, arg := range args {
		if arg == "--" {
			return append([]string(nil), args[i+1:]...)
		}
	}
	return nil
}

func waitForClaudeHelperFile(t *testing.T, path string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for helper file %s", path)
}

func slicesContain(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func claudeArgsContainPair(args []string, flag, value string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == value {
			return true
		}
	}
	return false
}

func claudeSubmissionStream(t *testing.T, calls ...claudeSubmissionCall) string {
	t.Helper()
	var b strings.Builder
	for _, c := range calls {
		use, err := json.Marshal(map[string]any{
			"type": "assistant",
			"message": map[string]any{
				"id": "msg_" + c.id,
				"content": []map[string]any{{
					"type": "tool_use", "id": c.id, "name": "StructuredOutput", "input": json.RawMessage(c.input),
				}},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		res, err := json.Marshal(map[string]any{
			"type": "user",
			"message": map[string]any{
				"content": []map[string]any{{
					"type": "tool_result", "tool_use_id": c.id, "is_error": c.isError,
					"content": "Structured output provided successfully",
				}},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		b.Write(use)
		b.WriteByte('\n')
		b.Write(res)
		b.WriteByte('\n')
	}
	return b.String()
}

type claudeSubmissionCall struct {
	id      string
	input   string
	isError bool
}

func parseClaudeStream(t *testing.T, stream string) *claudeResult {
	t.Helper()
	var usage TokenUsage
	var result *claudeResult
	if err := parseClaudeEvents(context.Background(), strings.NewReader(stream), nil, &usage, &result, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected result event")
	}
	return result
}

const claudeProseOnlyResult = `{"type":"result","subtype":"success","is_error":false,"result":"All background agents finished."}` + "\n"

func TestParseClaudeEvents_ProseOnlyResultKeepsEarlierSubmission(t *testing.T) {
	stream := claudeSubmissionStream(t, claudeSubmissionCall{id: "toolu_1", input: `{"findings":[{"id":"a"}]}`}) + claudeProseOnlyResult
	result := parseClaudeStream(t, stream)
	if string(result.StructuredOutput) != `{"findings":[{"id":"a"}]}` {
		t.Fatalf("structured output = %s", result.StructuredOutput)
	}
	res, err := finalizeClaudeResult(result, json.RawMessage(`{"type":"object"}`), TokenUsage{})
	if err != nil {
		t.Fatalf("finalize: %v", err)
	}
	if string(res.Output) != `{"findings":[{"id":"a"}]}` {
		t.Fatalf("output = %s", res.Output)
	}
}

func TestParseClaudeEvents_LatestSubmissionWins(t *testing.T) {
	stream := claudeSubmissionStream(t,
		claudeSubmissionCall{id: "toolu_1", input: `{"findings":[{"id":"a"}]}`},
		claudeSubmissionCall{id: "toolu_2", input: `{"findings":[{"id":"a"},{"id":"b"}]}`},
	) + claudeProseOnlyResult
	result := parseClaudeStream(t, stream)
	if string(result.StructuredOutput) != `{"findings":[{"id":"a"},{"id":"b"}]}` {
		t.Fatalf("structured output = %s", result.StructuredOutput)
	}
}

func TestParseClaudeEvents_RejectedSubmissionDoesNotReplaceAcceptedOne(t *testing.T) {
	stream := claudeSubmissionStream(t,
		claudeSubmissionCall{id: "toolu_1", input: `{"findings":[{"id":"a"}]}`},
		claudeSubmissionCall{id: "toolu_2", input: `{"findings":"bad"}`, isError: true},
	) + claudeProseOnlyResult
	result := parseClaudeStream(t, stream)
	if string(result.StructuredOutput) != `{"findings":[{"id":"a"}]}` {
		t.Fatalf("structured output = %s", result.StructuredOutput)
	}
}

func TestParseClaudeEvents_ResultStructuredOutputBeatsEarlierSubmission(t *testing.T) {
	stream := claudeSubmissionStream(t, claudeSubmissionCall{id: "toolu_1", input: `{"findings":[]}`}) +
		`{"type":"result","subtype":"success","structured_output":{"findings":[{"id":"z"}]}}` + "\n"
	result := parseClaudeStream(t, stream)
	if string(result.StructuredOutput) != `{"findings":[{"id":"z"}]}` {
		t.Fatalf("structured output = %s", result.StructuredOutput)
	}
}

func TestParseClaudeEvents_NoSubmissionStillFailsAsMissing(t *testing.T) {
	result := parseClaudeStream(t, claudeProseOnlyResult)
	if result.StructuredOutput != nil {
		t.Fatalf("structured output = %s", result.StructuredOutput)
	}
	_, err := finalizeClaudeResult(result, json.RawMessage(`{"type":"object"}`), TokenUsage{})
	if !errors.Is(err, errNoStructuredOutput) {
		t.Fatalf("expected errNoStructuredOutput, got %v", err)
	}
}

func TestParseClaudeEvents_ErrorResultFailsDespiteEarlierSubmission(t *testing.T) {
	stream := claudeSubmissionStream(t, claudeSubmissionCall{id: "toolu_1", input: `{"findings":[]}`}) +
		`{"type":"result","subtype":"error_during_execution","is_error":true}` + "\n"
	result := parseClaudeStream(t, stream)
	if _, err := finalizeClaudeResult(result, json.RawMessage(`{"type":"object"}`), TokenUsage{}); err == nil {
		t.Fatal("expected error result to fail closed")
	}
}

func TestParseClaudeEvents_OnlyRejectedSubmissionFailsAsMissing(t *testing.T) {
	stream := claudeSubmissionStream(t,
		claudeSubmissionCall{id: "toolu_1", input: `{"findings":"bad"}`, isError: true},
	) + claudeProseOnlyResult
	result := parseClaudeStream(t, stream)
	_, err := finalizeClaudeResult(result, json.RawMessage(`{"type":"object"}`), TokenUsage{})
	if !errors.Is(err, errNoStructuredOutput) {
		t.Fatalf("expected errNoStructuredOutput, got %v (structured output %s)", err, result.StructuredOutput)
	}
}

func TestParseClaudeEvents_UnansweredSubmissionFailsAsMissing(t *testing.T) {
	full := claudeSubmissionStream(t, claudeSubmissionCall{id: "toolu_1", input: `{"findings":[{"id":"a"}]}`})
	toolUseOnly := full[:strings.Index(full, "\n")+1]
	result := parseClaudeStream(t, toolUseOnly+claudeProseOnlyResult)
	_, err := finalizeClaudeResult(result, json.RawMessage(`{"type":"object"}`), TokenUsage{})
	if !errors.Is(err, errNoStructuredOutput) {
		t.Fatalf("expected errNoStructuredOutput, got %v (structured output %s)", err, result.StructuredOutput)
	}
}
