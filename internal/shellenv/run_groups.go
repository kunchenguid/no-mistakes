package shellenv

import (
	"os/exec"
	"slices"
	"strings"
	"sync"

	"github.com/kunchenguid/no-mistakes/internal/runenv"
)

// runGroups maps the leader of each process group this process started for a
// run to that run's ID. It identifies a group member whose environment and
// working directory cannot be read, such as a setuid child. It is lost when the
// daemon stops.
var runGroups = struct {
	sync.Mutex
	runs map[int]string
}{runs: map[int]string{}}

// RecordRunGroup records the group that cmd leads if its environment carries
// runenv.RunIDVar. Call it right after cmd started in a group of its own.
func RecordRunGroup(cmd *exec.Cmd) {
	runID := ""
	for _, entry := range cmd.Env {
		if value, ok := strings.CutPrefix(entry, runenv.RunIDVar+"="); ok {
			runID = value
		}
	}
	if runID == "" || cmd.Process == nil {
		return
	}
	runGroups.Lock()
	defer runGroups.Unlock()
	runGroups.runs[cmd.Process.Pid] = runID
}

// forgetRunGroupIfGone keeps the record of a group that outlived its command,
// for example because this process may not signal its member.
func forgetRunGroupIfGone(pgid int) {
	if !groupGone(pgid) {
		return
	}
	runGroups.Lock()
	defer runGroups.Unlock()
	delete(runGroups.runs, pgid)
}

// RunGroups returns the leaders of the recorded groups of runID that still have
// a member. It also forgets the finished groups of a managed agent server, which
// ends without TerminateShellCommandGroup, because a group ID can be reused.
func RunGroups(runID string) []int {
	runGroups.Lock()
	defer runGroups.Unlock()
	var groups []int
	for pgid, owner := range runGroups.runs {
		if groupGone(pgid) {
			delete(runGroups.runs, pgid)
		} else if owner == runID {
			groups = append(groups, pgid)
		}
	}
	slices.Sort(groups)
	return groups
}
