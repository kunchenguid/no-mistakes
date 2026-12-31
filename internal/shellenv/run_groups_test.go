//go:build unix

package shellenv

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/runenv"
)

// TestRunGroupsNamesTheGroupsOfOneRunUntilTheyAreGone: the marker in the
// command's environment selects the run, and a finished group is forgotten, so
// a reused process ID is not attributed to the run.
func TestRunGroupsNamesTheGroupsOfOneRunUntilTheyAreGone(t *testing.T) {
	start := func(env ...string) *exec.Cmd {
		cmd := exec.CommandContext(context.Background(), "sleep", "60")
		cmd.Env = append(os.Environ(), env...)
		ConfigureShellCommand(cmd)
		if err := StartShellCommand(cmd); err != nil {
			t.Fatal(err)
		}
		return cmd
	}
	owned := start(runenv.RunIDVar+"=outer", runenv.RunIDVar+"=run-groups-test")
	other := start(runenv.RunIDVar + "=")
	stop := func(cmd *exec.Cmd) {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		TerminateShellCommandGroup(cmd)
	}
	defer stop(other)
	if got := RunGroups("run-groups-test"); !slices.Equal(got, []int{owned.Process.Pid}) {
		stop(owned)
		t.Fatalf("RunGroups() = %v, want only %d", got, owned.Process.Pid)
	}
	stop(owned)
	runGroups.Lock()
	_, kept := runGroups.runs[owned.Process.Pid]
	runGroups.Unlock()
	if kept {
		t.Fatal("a finished group stays recorded until somebody asks for it")
	}
	if got := RunGroups("run-groups-test"); len(got) != 0 {
		t.Fatalf("RunGroups() = %v after the group ended, want none", got)
	}
}
