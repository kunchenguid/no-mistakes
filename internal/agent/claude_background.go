package agent

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

const (
	claudeUnfinishedTaskLimit    = 3
	claudeUnfinishedTaskNameRune = 120
)

// claudeUnverifiedCompletionError refuses a turn that ended before the
// background work it started. It is a type of its own because it quotes task
// descriptions, which the text-matching retry classifier must never read.
type claudeUnverifiedCompletionError struct {
	reason string
	tasks  []string
}

func (e *claudeUnverifiedCompletionError) Error() string {
	msg := "claude completion is unverified: " + e.reason
	if len(e.tasks) == 0 {
		return msg
	}
	shown := e.tasks[:min(len(e.tasks), claudeUnfinishedTaskLimit)]
	msg += ": " + strings.Join(shown, "; ")
	if more := len(e.tasks) - len(shown); more > 0 {
		msg += fmt.Sprintf("; and %d more", more)
	}
	return msg
}

// claudeBackgroundTasks follows the background shells, monitors and agents
// Claude Code reports in its system events. Claude ends a turn while such work
// is still running and can stop it on its own way out, so neither a process
// that stays open nor a surviving child reveals the lost work (issue #1864).
type claudeBackgroundTasks struct {
	running map[string]string // task ID to description
	// atResult is what was running when the latest result was written. A later
	// result replaces it: Claude starts another turn when a task finishes.
	atResult map[string]string
	// tornDown is what Claude stopped between turns. No later result clears it.
	tornDown map[string]string
	// turnEnded is true from a result until the agent's next message. A task
	// stopped in that window was not stopped by the agent.
	turnEnded bool
}

func newClaudeBackgroundTasks() *claudeBackgroundTasks {
	return &claudeBackgroundTasks{running: map[string]string{}, tornDown: map[string]string{}}
}

type claudeTask struct {
	ID          string `json:"task_id"`
	Description string `json:"description"`
}

// observeSystemEvent is decoded apart from claudeEvent so a change of these
// fields' wire types costs only this check and never the event stream.
func (b *claudeBackgroundTasks) observeSystemEvent(line []byte) {
	var event struct {
		claudeTask
		Subtype      string       `json:"subtype"`
		Backgrounded bool         `json:"is_backgrounded"`
		Status       string       `json:"status"`
		Tasks        []claudeTask `json:"tasks"`
		Patch        struct {
			Backgrounded bool   `json:"is_backgrounded"`
			Status       string `json:"status"`
		} `json:"patch"`
	}
	if err := json.Unmarshal(line, &event); err != nil {
		return
	}
	switch event.Subtype {
	case "background_tasks_changed":
		// The event carries the whole live set.
		clear(b.running)
		for _, task := range event.Tasks {
			b.running[task.ID] = task.Description
		}
	case "task_started":
		// A foreground command is reported too, with is_backgrounded false.
		if event.Backgrounded {
			b.running[event.ID] = event.Description
		}
	case "task_updated":
		if _, known := b.running[event.ID]; event.Patch.Backgrounded && !known {
			b.running[event.ID] = event.Description
		}
		b.settle(event.ID, event.Patch.Status)
	case "task_notification":
		b.settle(event.ID, event.Status)
	}
}

func (b *claudeBackgroundTasks) settle(id, status string) {
	description, ok := b.running[id]
	if !ok {
		return
	}
	switch status {
	case "stopped", "killed":
		if b.turnEnded {
			b.tornDown[id] = description
		}
	case "completed", "failed":
	default:
		return
	}
	delete(b.running, id)
}

func (b *claudeBackgroundTasks) turnStarted() { b.turnEnded = false }

func (b *claudeBackgroundTasks) resultWritten() {
	b.turnEnded = true
	b.atResult = maps.Clone(b.running)
}

// unfinished names the background work the final result does not account for.
func (b *claudeBackgroundTasks) unfinished() []string {
	tasks := maps.Clone(b.tornDown)
	maps.Copy(tasks, b.atResult)
	var names []string
	for _, id := range slices.Sorted(maps.Keys(tasks)) {
		name := strings.Join(strings.Fields(tasks[id]), " ")
		if name == "" {
			name = "task " + id
		}
		if r := []rune(name); len(r) > claudeUnfinishedTaskNameRune {
			name = string(r[:claudeUnfinishedTaskNameRune]) + "..."
		}
		names = append(names, name)
	}
	return names
}
