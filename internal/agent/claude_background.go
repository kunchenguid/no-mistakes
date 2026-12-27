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
	// ended is what left running before an event said how it ended: the list can
	// drop a task before the task's own stop or completion is reported.
	ended map[string]claudeEndedTask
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
	return &claudeBackgroundTasks{seen: map[string]claudeTask{}, running: map[string]string{}, ended: map[string]claudeEndedTask{}, tornDown: map[string]string{}}
}

type claudeEndedTask struct {
	description string
	// unattended means the task ended between turns with no parent subagent left
	// running, so a stop was not the agent's or that subagent's own.
	unattended bool
	// endedWith is a parent that left in the same event. Which of the two ended
	// first is then known only from the order their outcomes are reported in.
	endedWith string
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
		live := map[string]string{}
		for _, task := range event.Tasks {
			live[task.ID] = b.remember(task).Description
		}
		b.setRunning(live)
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

// setRunning replaces the live set and judges each task that left it now, while
// the turn and parent it ended under are known; its outcome can arrive later.
func (b *claudeBackgroundTasks) setRunning(live map[string]string) {
	for id, description := range b.running {
		if _, ok := live[id]; ok {
			continue
		}
		parent := b.seen[id].ParentID
		_, parentRunning := live[parent]
		task := claudeEndedTask{description: description, unattended: b.turnEnded && !parentRunning}
		if _, ok := b.running[parent]; ok && !parentRunning {
			task.endedWith = parent
		}
		b.ended[id] = task
	}
	b.running = live
}

func (b *claudeBackgroundTasks) settle(id, status string) {
	stopped := status == "stopped" || status == "killed"
	if !stopped && status != "completed" && status != "failed" {
		return
	}
	if _, ok := b.running[id]; ok {
		live := maps.Clone(b.running)
		delete(live, id)
		b.setRunning(live)
	}
	task, ok := b.ended[id]
	if !ok {
		return
	}
	delete(b.ended, id)
	_, parentUnsettled := b.ended[task.endedWith]
	if stopped && task.unattended && !parentUnsettled {
		b.tornDown[id] = task.description
	}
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
