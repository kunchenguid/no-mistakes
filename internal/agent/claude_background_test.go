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
	bgOther        = `{"type":"assistant","message":{"id":"m2","model":"helper-model","content":[{"type":"text","text":"Carrying on."}]}}`
	bgResult       = `{"type":"result","subtype":"success","is_error":false,"structured_output":{"ok":true}}`
	bgProseResult  = `{"type":"result","subtype":"success","is_error":false,"result":"Waiting for the monitor notification."}`
	bgFailedResult = `{"type":"result","subtype":"error_max_turns","is_error":true}`
)

// Shapes written from the schema text of Claude Code 2.1.358, not captured.
// a1 is a background subagent and b1 the shell it launched.
const (
	bgAgentStarted   = `{"type":"system","subtype":"task_started","task_id":"a1","description":"Check exports","is_backgrounded":true,"task_type":"local_agent"}`
	bgAgentLive      = `{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"a1","task_type":"local_agent","description":"Check exports"}]}`
	bgAgentCompleted = `{"type":"system","subtype":"task_notification","task_id":"a1","status":"completed","summary":"done"}`
	bgAgentKilled    = `{"type":"system","subtype":"task_updated","task_id":"a1","patch":{"status":"killed","end_time":1}}`
	bgChildStarted   = `{"type":"system","subtype":"task_started","task_id":"b1","description":"Run the 503 corpus","is_backgrounded":true,"task_type":"local_bash","parent_task_id":"a1"}`
	bgChildLive      = `{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"a1","task_type":"local_agent","description":"Check exports"},{"task_id":"b1","task_type":"local_bash","description":"Run the 503 corpus","parent_task_id":"a1"}]}`

	bgMonitorStarted = `{"type":"system","subtype":"task_started","task_id":"b1","description":"Run the 503 corpus","task_type":"monitor"}`
	bgNoFlagShell    = `{"type":"system","subtype":"task_started","task_id":"b1","description":"Run the 503 corpus","task_type":"local_bash"}`
	bgWatcherLive    = `{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"b1","task_type":"monitor","description":"Run the 503 corpus","ambient":true}]}`
	bgHousekeeping   = `{"type":"system","subtype":"task_started","task_id":"b1","description":"Tidy memory","is_backgrounded":true,"task_type":"local_agent","skip_transcript":true}`
	bgHousekeepLive  = `{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"b1","task_type":"local_agent","description":"Tidy memory","ambient":true}]}`
)

func replayClaudeEvents(t *testing.T, events []string) *claudeAgent {
	t.Helper()
	fixture := filepath.Join(t.TempDir(), "stream.jsonl")
	if err := os.WriteFile(fixture, []byte(strings.Join(events, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NM_CLAUDE_STDIN_HELPER", "replay")
	t.Setenv("NM_CLAUDE_STDIN_FIXTURE", fixture)
	return newClaudeStdinHelperAgent(t)
}

// Issue #1864: Claude ends the turn, stops the background work itself and exits
// 0, leaving no open process and no surviving child to refuse.
func TestClaudeAgent_BackgroundWorkUnfinishedAtResult(t *testing.T) {
	const (
		refused    = "claude completion is unverified: the turn ended before background work it started had finished: "
		unverified = refused + "Run the 503 corpus"
	)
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
		{name: "foreground command moved, per-task events only", events: []string{bgForeground, bgMoved, bgAssistant, bgResult}, wantErr: unverified},
		{name: "monitor, per-task events only", events: []string{bgMonitorStarted, bgAssistant, bgResult}, wantErr: unverified},
		{name: "ambient watcher the agent asked for", events: []string{bgWatcherLive, bgMonitorStarted, bgAssistant, bgResult}, wantErr: unverified},
		{name: "claude stops a subagent then its shell", events: []string{bgAgentLive, bgAgentStarted, bgAssistant, bgProseResult, bgChildLive, bgChildStarted, bgAgentKilled, bgKilled, bgNone, bgOther, bgResult}, wantErr: refused + "Check exports; Run the 503 corpus"},
		{name: "claude stops a shell then its subagent", events: []string{bgAgentLive, bgAgentStarted, bgAssistant, bgProseResult, bgChildLive, bgChildStarted, bgKilled, bgAgentKilled, bgNone, bgOther, bgResult}, wantErr: refused + "Check exports"},
		{name: "shell stopped after its subagent finished", events: []string{bgAgentStarted, bgAssistant, bgProseResult, bgChildStarted, bgAgentCompleted, bgKilled, bgOther, bgResult}, wantErr: unverified},
		{name: "left the list before claude's stop", events: []string{bgLive, bgStarted, bgAssistant, bgProseResult, bgNone, bgKilled, bgStopped, bgOther, bgResult}, wantErr: unverified},
		{name: "left the list between turns, stop reported in the next", events: []string{bgLive, bgStarted, bgAssistant, bgProseResult, bgNone, bgOther, bgKilled, bgStopped, bgResult}, wantErr: unverified},
		{name: "left the list between turns, stop reported after the last result", events: []string{bgLive, bgStarted, bgAssistant, bgProseResult, bgNone, bgOther, bgResult, bgKilled}, wantErr: unverified},
		{name: "subagent and shell left the list before claude's stops", events: []string{bgChildLive, bgAssistant, bgProseResult, bgNone, bgKilled, bgAgentKilled, bgOther, bgResult}, wantErr: refused + "Check exports"},
		{name: "shell left the list with its subagent, stopped after it finished", events: []string{bgChildLive, bgAssistant, bgProseResult, bgNone, bgAgentCompleted, bgKilled, bgOther, bgResult}, wantErr: unverified},
		{name: "shell left the list after its subagent", events: []string{bgChildLive, bgAssistant, bgProseResult, bgLive, bgNone, bgKilled, bgAgentCompleted, bgOther, bgResult}, wantErr: unverified},
		{name: "failed turn keeps its own error", events: []string{bgLive, bgStarted, bgAssistant, bgFailedResult, bgStopped, bgNone}, wantErr: "claude error: subtype=error_max_turns"},

		{name: "stopped by the agent", events: []string{bgLive, bgStarted, bgAssistant, bgKilled, bgStopped, bgNone, bgResult}},
		{name: "finished before the result", events: []string{bgLive, bgStarted, bgAssistant, bgCompleted, bgNone, bgResult}},
		{name: "finished and reported by a later turn", events: []string{bgLive, bgStarted, bgAssistant, bgProseResult, bgCompleted, bgNone, bgAssistant, bgResult}},
		{name: "stopped by the agent in a later turn", events: []string{bgLive, bgStarted, bgAssistant, bgProseResult, bgAssistant, bgKilled, bgStopped, bgNone, bgResult}},
		{name: "stopped by its running subagent", events: []string{bgAgentLive, bgAgentStarted, bgAssistant, bgProseResult, bgChildLive, bgChildStarted, bgKilled, bgStopped, bgAgentLive, bgAgentCompleted, bgNone, bgOther, bgResult}},
		{name: "stopped by its running subagent, per-task events only", events: []string{bgAgentStarted, bgAssistant, bgProseResult, bgChildStarted, bgKilled, bgStopped, bgAgentCompleted, bgOther, bgResult}},
		{name: "stopped by its running subagent, whole-list parent only", events: []string{bgAgentLive, bgAssistant, bgProseResult, bgChildLive, bgKilled, bgStopped, bgAgentCompleted, bgNone, bgOther, bgResult}},
		{name: "left the list before the agent's stop", events: []string{bgLive, bgStarted, bgAssistant, bgNone, bgKilled, bgStopped, bgResult}},
		{name: "left the list before the agent's stop in a later turn", events: []string{bgLive, bgStarted, bgAssistant, bgProseResult, bgOther, bgNone, bgKilled, bgStopped, bgResult}},
		{name: "left the list during the turn, stop reported after it", events: []string{bgLive, bgStarted, bgAssistant, bgNone, bgProseResult, bgKilled, bgOther, bgResult}},
		{name: "left the list before it completed", events: []string{bgLive, bgStarted, bgAssistant, bgProseResult, bgNone, bgCompleted, bgOther, bgResult}},
		{name: "stopped, then left the list, then stop repeated", events: []string{bgLive, bgStarted, bgAssistant, bgKilled, bgProseResult, bgNone, bgStopped, bgOther, bgResult}},
		{name: "left the list before its running subagent's stop", events: []string{bgChildLive, bgAssistant, bgProseResult, bgAgentLive, bgKilled, bgAgentCompleted, bgNone, bgOther, bgResult}},
		{name: "left the list before its subagent, both reported later", events: []string{bgChildLive, bgAssistant, bgProseResult, bgAgentLive, bgNone, bgAgentCompleted, bgKilled, bgOther, bgResult}},
		{name: "left the list with its subagent, stopped before it finished", events: []string{bgChildLive, bgAssistant, bgProseResult, bgNone, bgKilled, bgAgentCompleted, bgOther, bgResult}},
		{name: "foreground command stopped between turns", events: []string{bgForeground, bgNone, bgAssistant, bgProseResult, bgNone, bgKilled, bgOther, bgResult}},
		{name: "housekeeping task left the list before claude's stop", events: []string{bgHousekeepLive, bgHousekeeping, bgAssistant, bgProseResult, bgNone, bgKilled, bgOther, bgResult}},
		{name: "housekeeping task, per-task events only", events: []string{bgHousekeeping, bgAssistant, bgResult}},
		{name: "housekeeping task listed before it is described", events: []string{bgHousekeepLive, bgHousekeeping, bgAssistant, bgResult}},
		{name: "housekeeping task listed after it is described", events: []string{bgHousekeeping, bgHousekeepLive, bgAssistant, bgResult}},
		{name: "housekeeping task stopped by claude between turns", events: []string{bgHousekeepLive, bgHousekeeping, bgAssistant, bgProseResult, bgKilled, bgNone, bgOther, bgResult}},
		{name: "shell without a background flag", events: []string{bgNoFlagShell, bgAssistant, bgResult}},
		{name: "foreground command", events: []string{bgForeground, bgAssistant, bgCompleted, bgResult}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claude := replayClaudeEvents(t, tc.events)
			attempts := 0
			run := func(requireCompletedChildren bool) (*Result, error) {
				attempts = 0
				return claude.Run(context.Background(), RunOpts{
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

// The refusal quotes text the agent wrote, so wording that names a launch
// failure or a spent quota must not replay the turn on another agent.
func TestFallbackNeverReplaysUnverifiedClaudeCompletion(t *testing.T) {
	for _, tc := range []struct {
		name        string
		description string
		opts        []FallbackOption
	}{
		{name: "unavailable agent wording", description: "Start: export server"},
		{name: "exit wording", description: "Check the job exited: 0"},
		{name: "quota wording", description: "Run quota exceeded tests", opts: []FallbackOption{WithQuotaSwitch("")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claude := replayClaudeEvents(t, []string{
				strings.Replace(bgStarted, "Run the 503 corpus", tc.description, 1), bgAssistant, bgResult,
			})
			next := &quotaTestAgent{name: "codex", run: func(RunOpts) (*Result, error) {
				return &Result{Text: "replayed"}, nil
			}}
			_, err := NewFallback([]Agent{claude, next}, tc.opts...).Run(context.Background(), RunOpts{
				Prompt:                   "test",
				CWD:                      t.TempDir(),
				RequireCompletedChildren: true,
				OnLifecycle: func(e LifecycleEvent) {
					if e.Phase == LifecyclePhaseFallback || e.Phase == LifecyclePhaseQuotaSwitch {
						t.Errorf("announced a move to another agent: %+v", e)
					}
				},
			})
			if err == nil || !strings.HasPrefix(err.Error(), "claude completion is unverified: ") || !strings.HasSuffix(err.Error(), tc.description) {
				t.Fatalf("err = %v, want the refusal naming %q", err, tc.description)
			}
			if next.calls != 0 {
				t.Fatalf("next agent calls = %d, want 0", next.calls)
			}
		})
	}
}
