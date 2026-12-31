//go:build unix

package shellenv

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// defaultWaitDelay is the pipe backstop installed on cmd.WaitDelay, mirroring
// the Windows helper. After a cancelled command's leader is signalled, a
// grandchild that inherited and still holds open the leader's stdout/stderr
// pipe would otherwise wedge cmd.Wait (and any in-flight pipe Read) forever.
// A nonzero WaitDelay lets the exec package close those inherited pipes and
// return instead of blocking. It is a worst-case ceiling only: on a clean exit
// the pipes close immediately and Wait returns without waiting.
const defaultWaitDelay = 5 * time.Second

// terminateGrace is how long a process group may take to exit after SIGTERM
// before it is SIGKILLed. SIGTERM first is not politeness: a test runner, a
// build watcher, or a worker script given the chance to exit flushes its
// output and removes its own temporary state, which SIGKILL denies it. The
// grace is short because the escalation must still land well inside
// defaultWaitDelay, so a group that ignores SIGTERM cannot hold an inherited
// pipe past the exec package's own backstop.
const terminateGrace = 3 * time.Second

// ConfigureShellCommand isolates cmd in its own process group (Setpgid) and
// installs a cmd.Cancel that terminates the whole group when cmd's context is
// cancelled. exec.CommandContext otherwise only kills the direct child PID,
// leaving grandchildren (a test runner's worker processes, an agent-spawned
// git/build/editor) running and holding the worktree locked.
//
// A process group contains only descendants that stayed in it: anything that
// calls setsid(2) or setpgid(2) leaves, and no signal aimed at this group can
// reach it afterwards. internal/procreap is the identity-based backstop that
// covers those escapees; this function covers the ordinary tree.
//
// Cancellation is only half the lifecycle: cmd.Cancel never fires when the
// command exits on its own (success or failure). Use RunShellCommand,
// OutputShellCommand, or CombinedOutputShellCommand for one-shot commands, or
// use StartShellCommand and defer TerminateShellCommandGroup immediately after
// a successful start when the caller needs manual pipe handling. If a parser
// reads stdout/stderr until EOF, the goroutine that owns Wait should terminate
// the group when the leader exits so inherited pipe holders cannot wedge the
// parser.
//
// Apply this to every long-lived subprocess no-mistakes spawns on behalf of a
// cancellable step/agent invocation.
func ConfigureShellCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// Install the WaitDelay backstop unless the caller picked one explicitly
	// (the short login-shell probe uses a tighter bound of its own).
	if cmd.WaitDelay == 0 {
		cmd.WaitDelay = defaultWaitDelay
	}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return os.ErrProcessDone
		}
		pgid := cmd.Process.Pid
		err := syscall.Kill(-pgid, syscall.SIGTERM)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		if err != nil {
			return err
		}
		// Escalate out of band. cmd.Cancel runs on the goroutine that owns
		// cmd.Wait, so blocking here for the grace period would delay every
		// cancellation by that long even when the group exits immediately.
		go func() {
			if groupGoneWithin(pgid, terminateGrace) {
				return
			}
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
		}()
		return nil
	}
}

// ConfigureCooperativeShellCommand is identical to ConfigureShellCommand on
// Unix, where every configured process group already receives SIGTERM first.
func ConfigureCooperativeShellCommand(cmd *exec.Cmd) {
	ConfigureShellCommand(cmd)
}

// StartShellCommand starts cmd after ConfigureShellCommand has prepared its
// process-group lifecycle. Unix needs no extra setup beyond cmd.Start, but the
// wrapper keeps call sites aligned with Windows job-object setup.
func StartShellCommand(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	// The parent raises the child's score (inherited by grandchildren) so a later
	// cgroup OOM prefers this step over the daemon. Linux only; a no-op elsewhere.
	if cmd.Process != nil {
		RaiseStepOOMScore(cmd.Process.Pid)
		RecordRunGroup(cmd)
	}
	return nil
}

// TerminateShellCommandGroup terminates the whole process group led by a
// command configured with ConfigureShellCommand. It is the success/failure-path
// counterpart to cmd.Cancel: callers defer it right after a successful Start so
// the group is reaped however Run returns - clean exit, parse error, or
// wait error - not only on context cancellation.
//
// Why this matters: Setpgid puts each agent/command in its own group, but a
// test runner's worker pool, a build watcher, or a dev server the agent spawned
// can outlive the leader. On a normal exit nothing signals the group, so those
// grandchildren reparent to init and keep running (and keep their memory). They
// accumulate across runs until the host is out of memory, at which point the OS
// OOM-killer reaps processes - including the daemon - with an uncatchable
// SIGKILL, surfacing as "daemon crashed during execution". Reaping the group on
// every exit path closes that leak so the test step can never take the daemon
// down.
//
// It is safe to call unconditionally after Wait: the group persists only while
// a member is alive, so when the leader exited cleanly with no survivors the
// first signal fails with ESRCH and the call returns immediately. A nil or
// never-started command is a no-op.
//
// Survivors get SIGTERM first and are only SIGKILLed if they are still alive
// after terminateGrace, so a worker pool that handles SIGTERM gets to shut
// down cleanly instead of leaving half-written state behind.
func TerminateShellCommandGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	// Negative PID targets the whole group (Setpgid made the leader's PID the
	// group ID). errors.Is(ESRCH) is the expected, benign "no survivors" case.
	pgid := cmd.Process.Pid
	defer forgetRunGroupIfGone(pgid)
	if err := syscall.Kill(-pgid, syscall.SIGTERM); err != nil {
		return
	}
	if groupGoneWithin(pgid, terminateGrace) {
		return
	}
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
}

// ShellCommandGroupActive reports whether the process group led by cmd still
// holds a live member after the leader's Wait returned. The group is re-probed
// on a fixed cadence until window elapses: a member that was merely finishing
// when the leader exited (issue #1614) gets the window to leave the group, and
// only a member still live past the deadline makes the verdict active. The
// returned detail names up to groupMemberReportLimit members seen on the last
// good probe so the caller's error can identify what refused to exit; it is
// empty when nothing nameable survived. A probe that fails after earlier
// probes saw members still returns those last-observed members, since the
// probe's error refuses completion without identifying anyone.
func ShellCommandGroupActive(cmd *exec.Cmd, window time.Duration) (active bool, detail string, err error) {
	return shellCommandGroupActive(cmd, window, func(ctx context.Context) ([]byte, error) {
		return shellCommandGroupPS(ctx, cmd.Process.Pid)
	})
}

func shellCommandGroupActive(cmd *exec.Cmd, window time.Duration, ps func(context.Context) ([]byte, error)) (active bool, detail string, err error) {
	if cmd == nil || cmd.Process == nil {
		return false, "", errors.New("command was not started")
	}
	deadline := time.Now().Add(window)
	var lastMembers []groupMember
	for first := true; ; first = false {
		timeout := min(defaultWaitDelay, time.Until(deadline))
		if first && timeout <= 0 {
			// A zero-window call still needs one verifiable snapshot.
			timeout = 100 * time.Millisecond
		}
		live, members, err := probeShellCommandGroup(cmd.Process.Pid, timeout, ps)
		if len(members) > 0 {
			lastMembers = members
		}
		if err != nil {
			return live, formatGroupMembers(lastMembers), err
		}
		if !live || !time.Now().Before(deadline) {
			return live, formatGroupMembers(members), nil
		}
		time.Sleep(min(groupProbeInterval, time.Until(deadline)))
		if !time.Now().Before(deadline) {
			return live, formatGroupMembers(members), nil
		}
	}
}

// probeShellCommandGroup takes one snapshot of the process group: the signal
// probe establishes the group is not empty, then ps names every
// member that has not finished execution.
func probeShellCommandGroup(pgid int, timeout time.Duration, ps func(context.Context) ([]byte, error)) (bool, []groupMember, error) {
	err := syscall.Kill(-pgid, 0)
	if errors.Is(err, syscall.ESRCH) {
		return false, nil, nil
	}
	if err != nil && !errors.Is(err, syscall.EPERM) {
		return false, nil, err
	}
	// A zombie still occupies its process group but has finished execution.
	// Linux's signal probe succeeds for it; macOS can return EPERM instead.
	// Inspect states with the same portable ps fields used by procreap.
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := ps(ctx)
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		return false, nil, fmt.Errorf("inspect process group states: %w", err)
	}
	var members []groupMember
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if len(fields) < 3 {
			return false, nil, fmt.Errorf("invalid process group state: %q", line)
		}
		memberPGID, err := strconv.Atoi(fields[0])
		if err != nil {
			return false, nil, fmt.Errorf("parse process group: %w", err)
		}
		memberPID, err := strconv.Atoi(fields[2])
		if err != nil {
			return false, nil, fmt.Errorf("parse process id: %w", err)
		}
		if memberPGID == pgid && !strings.HasPrefix(fields[1], "Z") {
			members = append(members, groupMember{pid: memberPID, command: strings.Join(fields[3:], " ")})
		}
	}
	return len(members) > 0, members, nil
}

func shellCommandGroupPS(ctx context.Context, pgid int) ([]byte, error) {
	args := []string{"-eo", "pgid=,stat=,pid=,command="}
	if runtime.GOOS == "darwin" {
		// Reading every host process's command can stall on unrelated
		// processes and exhaust the completion window after our children
		// already exited. Darwin can select the group before reading commands.
		// Its legacy mode ignores -g, so explicitly select POSIX semantics.
		args = []string{"-g", strconv.Itoa(pgid), "-o", "pgid=,stat=,pid=,command="}
	}
	probe := exec.CommandContext(ctx, "ps", args...)
	if runtime.GOOS == "darwin" {
		probe.Env = append(os.Environ(), "COMMAND_MODE=unix2003")
	}
	ConfigureShellCommand(probe)
	out, err := OutputShellCommand(probe)
	var exitErr *exec.ExitError
	if runtime.GOOS == "darwin" && errors.As(err, &exitErr) && exitErr.ExitCode() == 1 && len(strings.TrimSpace(string(out))) == 0 {
		// A group may empty between kill(0) and ps. Darwin returns 1 for
		// no matches. Confirm absence independently before accepting that
		// exit, since inspection errors must still refuse completion.
		if errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH) {
			return out, nil
		}
	}
	return out, err
}

func groupGone(pgid int) bool {
	return errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH)
}

// groupGoneWithin reports whether the process group emptied out before the
// window elapsed.
func groupGoneWithin(pgid int, window time.Duration) bool {
	deadline := time.Now().Add(window)
	for {
		if groupGone(pgid) {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// detachFromTerminal runs cmd in a new session instead of merely a new process
// group. This keeps commit rewrites and the login-shell probe off the daemon's
// controlling terminal. During the probe, an interactive shell (zsh -i)
// that inherits a controlling terminal insists on being that terminal's
// foreground process group before it runs anything, and a Setpgid child of a
// foreground process never is, so zsh stops itself with SIGTTIN and the probe
// sits there until the timeout kills it. That is exactly what happens when
// `daemon run` is started from a terminal. A session of its own has no
// controlling terminal, which is the condition the probe already works under
// as a launchd/systemd service. Setsid also makes the child its own process
// group leader (pgid == pid), so TerminateShellCommandGroup still reaps the
// whole tree; Setpgid must not be combined with it because setpgid(2) fails
// for a session leader.
func detachFromTerminal(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
