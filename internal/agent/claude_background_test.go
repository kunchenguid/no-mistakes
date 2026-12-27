package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Event shapes captured from Claude Code 2.1.358 print mode, trimmed to the
// fields that identify a task and its state.
const (
	bgStarted      = `{"type":"system","subtype":"task_started","task_id":"b1","description":"Run the 503 corpus","is_backgrounded":true,"task_type":"local_bash"}`
	bgForeground   = `{"type":"system","subtype":"task_started","task_id":"b1","description":"Run the 503 corpus","is_backgrounded":false,"task_type":"local_bash"}`
	bgMoved        = `{"type":"system","subtype":"task_updated","task_id":"b1","patch":{"is_backgrounded":true}}`
	bgLive         = `{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"b1","task_type":"local_bash","description":"Run the 503 corpus"}]}`
	bgNone         = `{"type":"system","subtype":"background_tasks_changed","tasks":[]}`
	bgKilled       = `{"type":"system","subtype":"task_updated","task_id":"b1","patch":{"status":"killed","end_time":1}}`
	bgStopped      = `{"type":"system","subtype":"task_notification","task_id":"b1","status":"stopped","summary":"Run the 503 corpus"}`
	bgCompleted    = `{"type":"system","subtype":"task_notification","task_id":"b1","status":"completed","summary":"done"}`
	bgAssistant    = `{"type":"assistant","message":{"id":"m1","model":"helper-model","content":[{"type":"text","text":"Waiting for the monitor notification."}]}}`
	bgSubagent     = `{"type":"assistant","parent_tool_use_id":"toolu_1","message":{"id":"s1","model":"helper-model","content":[{"type":"text","text":"still working"}]}}`
	bgResult       = `{"type":"result","subtype":"success","is_error":false,"structured_output":{"ok":true}}`
	bgProseResult  = `{"type":"result","subtype":"success","is_error":false,"result":"Waiting for the monitor notification."}`
	bgFailedResult = `{"type":"result","subtype":"error_max_turns","is_error":true}`
)

// Issue #1864: Claude ends the turn, stops the background work itself and exits
// 0, leaving no open process and no surviving child to refuse.
func TestClaudeAgent_BackgroundWorkUnfinishedAtResult(t *testing.T) {
	const unverified = "claude completion is unverified: the turn ended before background work it started had finished: Run the 503 corpus"
	for _, tc := range []struct {
		name    string
		events  []string
		wantErr string
	}{
		{name: "stopped by claude on exit", events: []string{bgLive, bgStarted, bgAssistant, bgResult, bgStopped, bgKilled, bgNone}, wantErr: unverified},
		{name: "ended to wait without structured output", events: []string{bgLive, bgStarted, bgAssistant, bgProseResult, bgStopped, bgKilled, bgNone}, wantErr: unverified},
		{name: "exit without a teardown event", events: []string{bgLive, bgStarted, bgAssistant, bgResult}, wantErr: unverified},
		{name: "per-task events only", events: []string{bgStarted, bgAssistant, bgResult}, wantErr: unverified},
		{name: "foreground command moved to the background", events: []string{bgForeground, bgLive, bgMoved, bgAssistant, bgResult}, wantErr: unverified},
		{name: "finished after the last result", events: []string{bgLive, bgStarted, bgAssistant, bgResult, bgCompleted, bgNone}, wantErr: unverified},
		{name: "stopped by claude between turns", events: []string{bgLive, bgStarted, bgAssistant, bgProseResult, bgStopped, bgKilled, bgNone, bgAssistant, bgResult}, wantErr: unverified},
		{name: "stopped by claude after a subagent message", events: []string{bgLive, bgStarted, bgAssistant, bgProseResult, bgSubagent, bgStopped, bgKilled, bgNone, bgAssistant, bgResult}, wantErr: unverified},
		{name: "failed turn keeps its own error", events: []string{bgLive, bgStarted, bgAssistant, bgFailedResult, bgStopped, bgNone}, wantErr: "claude error: subtype=error_max_turns"},

		{name: "stopped by the agent", events: []string{bgLive, bgStarted, bgAssistant, bgKilled, bgStopped, bgNone, bgResult}},
		{name: "finished before the result", events: []string{bgLive, bgStarted, bgAssistant, bgCompleted, bgNone, bgResult}},
		{name: "finished and reported by a later turn", events: []string{bgLive, bgStarted, bgAssistant, bgProseResult, bgCompleted, bgNone, bgAssistant, bgResult}},
		{name: "stopped by the agent in a later turn", events: []string{bgLive, bgStarted, bgAssistant, bgProseResult, bgAssistant, bgKilled, bgStopped, bgNone, bgResult}},
		{name: "foreground command", events: []string{bgForeground, bgAssistant, bgCompleted, bgResult}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := filepath.Join(t.TempDir(), "stream.jsonl")
			if err := os.WriteFile(fixture, []byte(strings.Join(tc.events, "\n")+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			t.Setenv("NM_CLAUDE_STDIN_HELPER", "replay")
			t.Setenv("NM_CLAUDE_STDIN_FIXTURE", fixture)
			attempts := 0
			run := func(requireCompletedChildren bool) (*Result, error) {
				attempts = 0
				return newClaudeStdinHelperAgent(t).Run(context.Background(), RunOpts{
					Prompt:                   "test",
					CWD:                      t.TempDir(),
					JSONSchema:               json.RawMessage(`{"type":"object","required":["ok"]}`),
					RequireCompletedChildren: requireCompletedChildren,
					OnLifecycle: func(e LifecycleEvent) {
						if e.Phase == LifecyclePhaseStart {
							attempts++
						}
					},
				})
			}

			res, err := run(true)
			if tc.wantErr != "" {
				if err == nil || err.Error() != tc.wantErr {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				// The description quotes "503", which must not read as a
				// transient API error.
				if attempts != 1 {
					t.Fatalf("attempts = %d, want no retry", attempts)
				}
			} else if err != nil || string(res.Output) != `{"ok":true}` {
				t.Fatalf("result = %+v, err = %v, want the finished result", res, err)
			}

			if tc.events[len(tc.events)-1] == bgResult {
				if _, err := run(false); err != nil {
					t.Fatalf("err = %v, want background work ignored when completion is not required", err)
				}
			}
		})
	}
}

func TestClaudeUnverifiedCompletionErrorBoundsTaskNames(t *testing.T) {
	b := newClaudeBackgroundTasks()
	b.running = map[string]string{"a": strings.Repeat("x", 500), "b": " two\n lines ", "c": "", "d": "fourth"}
	b.resultWritten()
	err := error(&claudeUnverifiedCompletionError{reason: "r", tasks: b.unfinished()})
	want := "claude completion is unverified: r: " + strings.Repeat("x", claudeUnfinishedTaskNameRune) + "...; two lines; task c; and 1 more"
	if err.Error() != want {
		t.Fatalf("error = %q, want %q", err, want)
	}
	if _, retry := claudeRetryClassifier(errors.Join(errors.New("agent run tests"), err)); retry {
		t.Fatal("unverified completion was classified as retryable")
	}
}
