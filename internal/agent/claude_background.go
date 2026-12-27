package agent

import (
	"encoding/json"
	"errors"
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
// descriptions, which no text-matching error classifier may read.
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

// IsUnverifiedCompletion reports whether an agent refused its own finished turn
// because background work that turn started was lost or still running.
func IsUnverifiedCompletion(err error) bool {
	var unverified *claudeUnverifiedCompletionError
	return errors.As(err, &unverified)
}

// claudeBackgroundTasks follows the background shells, monitors and agents
// Claude Code reports in its system events. Claude ends a turn while such work
// is still running and can stop it on its own way out, so neither a process
// that stays open nor a surviving child reveals the lost work (issue #1864).
type claudeBackgroundTasks struct {
	// seen is what the events said about each task, by ID. One event can omit
	// what another gave, and their order is unspecified.
	seen    map[string]claudeTask
	running map[string]string // task ID to description
	// atResult is what was running when the latest result was written. A later
	// result replaces it: Claude starts another turn when a task finishes.
	atResult map[string]string
	// tornDown is what Claude stopped between turns. No later result clears it.
	// A stop while the subagent that launched the task still runs is that
	// subagent's own; when Claude takes both down, the subagent is recorded.
	tornDown map[string]string
	// turnEnded is true from a result until the agent's next message. A task
	// stopped in that window was not stopped by the agent.
	turnEnded bool
}

func newClaudeBackgroundTasks() *claudeBackgroundTasks {
	return &claudeBackgroundTasks{seen: map[string]claudeTask{}, running: map[string]string{}, tornDown: map[string]string{}}
}

type claudeTask struct {
	ID          string `json:"task_id"`
	Description string `json:"description"`
	ParentID    string `json:"parent_task_id"`
	// Housekeeping marks a task Claude runs for itself. The wider "ambient"
	// flag also covers watchers the agent asked for, so it is not read.
	Housekeeping bool `json:"skip_transcript"`
}

// observeSystemEvent is decoded apart from claudeEvent so a change of these
// fields' wire types costs only this check and never the event stream.
func (b *claudeBackgroundTasks) observeSystemEvent(line []byte) {
	var event struct {
		claudeTask
		Subtype      string       `json:"subtype"`
		Type         string       `json:"task_type"`
		Backgrounded *bool        `json:"is_backgrounded"`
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
			b.running[task.ID] = b.remember(task).Description
		}
	case "task_started":
		task := b.remember(event.claudeTask)
		// Only shells and subagents can run in the foreground, and only they
		// carry is_backgrounded.
		background := event.Type != "local_bash" && event.Type != "local_agent"
		if event.Backgrounded != nil {
			background = *event.Backgrounded
		}
		if background {
			b.running[task.ID] = task.Description
		}
	case "task_updated":
		if event.Patch.Backgrounded {
			b.running[event.ID] = b.seen[event.ID].Description
		}
		b.settle(event.ID, event.Patch.Status)
	case "task_notification":
		b.settle(event.ID, event.Status)
	}
}

func (b *claudeBackgroundTasks) remember(task claudeTask) claudeTask {
	known := b.seen[task.ID]
	if task.Description == "" {
		task.Description = known.Description
	}
	if task.ParentID == "" {
		task.ParentID = known.ParentID
	}
	task.Housekeeping = task.Housekeeping || known.Housekeeping
	b.seen[task.ID] = task
	return task
}

func (b *claudeBackgroundTasks) settle(id, status string) {
	description, ok := b.running[id]
	if !ok {
		return
	}
	switch status {
	case "stopped", "killed":
		_, parentRunning := b.running[b.seen[id].ParentID]
		if b.turnEnded && !parentRunning {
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
		if b.seen[id].Housekeeping {
			continue
		}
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
