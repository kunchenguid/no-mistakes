package shellenv

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"time"
)

// groupProbeInterval is the cadence ShellCommandGroupActive re-probes a
// command's process group or job on while its settle window runs.
const groupProbeInterval = 25 * time.Millisecond

// groupMemberReportLimit bounds how many surviving members the active
// verdict names. A pathological agent could leave dozens of children; the
// error only needs enough to identify them.
const groupMemberReportLimit = 4

// groupMemberCommandLimit bounds each reported member's command text so the
// error stays a single readable line.
const groupMemberCommandLimit = 120

// groupMember names one process still inside a command's process group or
// job after the leader exited. command is the member's command line on Unix
// or its image path on Windows; it is empty when the platform probe could
// not read it.
type groupMember struct {
	pid     int
	command string
}

// formatGroupMembers renders the surviving members an active verdict names:
// "pid 39456 (sleep 1.2), pid 66195", bounded to groupMemberReportLimit with
// a trailing "and N more" when the list was longer.
func formatGroupMembers(members []groupMember) string {
	names := make([]string, 0, min(len(members), groupMemberReportLimit)+1)
	for i, m := range members {
		if i == groupMemberReportLimit {
			names = append(names, fmt.Sprintf("and %d more", len(members)-i))
			break
		}
		command := m.command
		if len(command) > groupMemberCommandLimit {
			command = command[:groupMemberCommandLimit] + "..."
		}
		if command == "" {
			names = append(names, fmt.Sprintf("pid %d", m.pid))
		} else {
			names = append(names, fmt.Sprintf("pid %d (%s)", m.pid, command))
		}
	}
	return strings.Join(names, ", ")
}

type shellOutputPipe struct {
	reader *os.File
	writer *os.File
	dst    io.Writer
}

func ConfigureDetachedShellCommand(cmd *exec.Cmd) {
	ConfigureShellCommand(cmd)
	detachFromTerminal(cmd)
}

// RunShellCommand starts cmd with StartShellCommand, waits for it, and
// terminates any surviving command-group descendants.
//
// Use this instead of cmd.Run after ConfigureShellCommand or
// ConfigureCooperativeShellCommand so clean exits and ordinary errors get the
// same process-tree cleanup as context cancellation.
func RunShellCommand(cmd *exec.Cmd) error {
	return runShellCommand(cmd, nil)
}

func runShellCommand(cmd *exec.Cmd, cancellationSent *bool) error {
	pipes, err := prepareShellOutputPipes(cmd)
	if err != nil {
		return err
	}
	oomBase, oomOK := OOMKillBaseline()
	wait := func() error {
		err := cmd.Wait()
		if cancellationSent != nil && *cancellationSent {
			return err
		}
		return AttributeOOMKill(oomBase, oomOK, err)
	}
	if len(pipes) > 0 {
		return runShellCommandWithOutputPipes(cmd, pipes, wait)
	}
	if err := StartShellCommand(cmd); err != nil {
		return err
	}
	defer TerminateShellCommandGroup(cmd)
	return wait()
}

// OutputShellCommand is the process-tree-cleaning counterpart to cmd.Output.
// It requires cmd.Stdout to be unset, captures stdout, and delegates lifecycle
// cleanup to RunShellCommand.
func OutputShellCommand(cmd *exec.Cmd) ([]byte, error) {
	if cmd.Stdout != nil {
		return nil, errors.New("exec: Stdout already set")
	}
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	err := RunShellCommand(cmd)
	return stdout.Bytes(), err
}

// CombinedOutputShellCommand is the process-tree-cleaning counterpart to
// cmd.CombinedOutput. It requires cmd.Stdout and cmd.Stderr to be unset,
// captures both streams, and delegates lifecycle cleanup to RunShellCommand.
func CombinedOutputShellCommand(cmd *exec.Cmd) ([]byte, error) {
	return combinedOutputShellCommand(cmd, nil)
}

func CombinedOutputShellCommandTrackingCancellation(cmd *exec.Cmd) ([]byte, bool, error) {
	var cancellationSent bool
	if cancel := cmd.Cancel; cancel != nil {
		cmd.Cancel = func() error {
			err := cancel()
			cancellationSent = err == nil
			return err
		}
	}
	out, err := combinedOutputShellCommand(cmd, &cancellationSent)
	return out, cancellationSent, err
}

func combinedOutputShellCommand(cmd *exec.Cmd, cancellationSent *bool) ([]byte, error) {
	if cmd.Stdout != nil {
		return nil, errors.New("exec: Stdout already set")
	}
	if cmd.Stderr != nil {
		return nil, errors.New("exec: Stderr already set")
	}
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	err := runShellCommand(cmd, cancellationSent)
	return output.Bytes(), err
}

func prepareShellOutputPipes(cmd *exec.Cmd) ([]shellOutputPipe, error) {
	var pipes []shellOutputPipe
	stdout := cmd.Stdout
	stderr := cmd.Stderr

	if stdout != nil && !isShellOutputFile(stdout) {
		pipe, err := newShellOutputPipe(stdout)
		if err != nil {
			return nil, err
		}
		cmd.Stdout = pipe.writer
		pipes = append(pipes, pipe)
		if sameShellOutputWriter(stdout, stderr) {
			cmd.Stderr = pipe.writer
			return pipes, nil
		}
	}

	if stderr != nil && !isShellOutputFile(stderr) {
		pipe, err := newShellOutputPipe(stderr)
		if err != nil {
			closeShellOutputPipes(pipes)
			return nil, err
		}
		cmd.Stderr = pipe.writer
		pipes = append(pipes, pipe)
	}

	return pipes, nil
}

func newShellOutputPipe(dst io.Writer) (shellOutputPipe, error) {
	reader, writer, err := os.Pipe()
	if err != nil {
		return shellOutputPipe{}, err
	}
	return shellOutputPipe{reader: reader, writer: writer, dst: dst}, nil
}

func runShellCommandWithOutputPipes(cmd *exec.Cmd, pipes []shellOutputPipe, wait func() error) error {
	if err := StartShellCommand(cmd); err != nil {
		closeShellOutputPipes(pipes)
		return err
	}
	for _, pipe := range pipes {
		_ = pipe.writer.Close()
	}

	copyCh := make(chan error, len(pipes))
	for _, pipe := range pipes {
		go func(pipe shellOutputPipe) {
			_, err := io.Copy(pipe.dst, pipe.reader)
			_ = pipe.reader.Close()
			copyCh <- err
		}(pipe)
	}

	waitCh := make(chan error, 1)
	go func() {
		err := wait()
		TerminateShellCommandGroup(cmd)
		waitCh <- err
	}()

	var waitErr error
	waitDone := false
	remainingCopies := len(pipes)
	var copyErr error
	var waitDelay <-chan time.Time
	var waitDelayTimer *time.Timer
	waitDelayExpired := false
	for !waitDone || remainingCopies > 0 {
		select {
		case err := <-waitCh:
			waitErr = err
			waitDone = true
			if remainingCopies > 0 && cmd.WaitDelay > 0 {
				waitDelayTimer = time.NewTimer(cmd.WaitDelay)
				waitDelay = waitDelayTimer.C
			}
		case err := <-copyCh:
			remainingCopies--
			if err != nil && copyErr == nil {
				copyErr = err
				TerminateShellCommandGroup(cmd)
			}
		case <-waitDelay:
			waitDelayExpired = true
			waitDelay = nil
			closeShellOutputPipeReaders(pipes)
		}
	}
	if waitDelayTimer != nil {
		waitDelayTimer.Stop()
	}
	if waitErr != nil {
		return waitErr
	}
	if waitDelayExpired {
		return exec.ErrWaitDelay
	}
	return copyErr
}

func closeShellOutputPipes(pipes []shellOutputPipe) {
	for _, pipe := range pipes {
		_ = pipe.reader.Close()
		_ = pipe.writer.Close()
	}
}

func closeShellOutputPipeReaders(pipes []shellOutputPipe) {
	for _, pipe := range pipes {
		_ = pipe.reader.Close()
	}
}

func isShellOutputFile(w io.Writer) bool {
	_, ok := w.(*os.File)
	return ok
}

func sameShellOutputWriter(a, b io.Writer) bool {
	if a == nil || b == nil {
		return false
	}
	av := reflect.ValueOf(a)
	bv := reflect.ValueOf(b)
	if av.Type() != bv.Type() || !av.Type().Comparable() {
		return false
	}
	return av.Equal(bv)
}
