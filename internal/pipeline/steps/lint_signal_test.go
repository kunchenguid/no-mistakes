package steps

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/shellenv"
)

// A linter killed by an OS signal produced no diagnostic, so Lint fails as an
// attributed infrastructure error instead of starting a fix round (#1883).

func noAgentCalls(t *testing.T) *mockAgent {
	t.Helper()
	return &mockAgent{name: "test", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
		t.Error("a killed linter must not start an agent fix round")
		return nil, nil
	}}
}

func TestLintStep_SignalKilledConfiguredLintFailsWithoutAutoFix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX signal fixtures")
	}
	t.Parallel()
	for _, tc := range []struct {
		name, command, signal string
	}{
		// The shell itself is killed, so the wait status carries the signal.
		{"direct SIGTERM", "kill -TERM $$", "SIGTERM"},
		{"direct SIGKILL", "kill -KILL $$", "SIGKILL"},
		// A child is killed and the shell reports it as exit 128+signal. The
		// trailing "exit $?" stops the shell from exec'ing the child directly.
		{"shell-propagated SIGTERM", "sh -c 'kill -TERM $$'; exit $?", "SIGTERM"},
		{"shell-propagated SIGINT", "sh -c 'kill -INT $$'; exit $?", "SIGINT"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, baseSHA, headSHA := setupGitRepo(t)
			sctx := newTestContextWithDBRecords(t, noAgentCalls(t), dir, baseSHA, headSHA, config.Commands{Lint: tc.command})
			outcome, err := (&LintStep{}).Execute(sctx)
			if err == nil {
				t.Fatalf("outcome = %+v, want an error for a lint command killed by %s", outcome, tc.signal)
			}
			if !strings.Contains(err.Error(), "lint command killed by "+tc.signal) {
				t.Fatalf("error = %q, want it to name %s", err, tc.signal)
			}
		})
	}
}

func TestLintStep_SignalKilledLocalLintCheckFailsWithoutAutoFix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX signal fixtures")
	}
	t.Parallel()
	dir, baseSHA, headSHA := setupGitRepo(t)
	local := "kill -TERM $$"
	sctx := newTestContextWithDBRecords(t, noAgentCalls(t), dir, baseSHA, headSHA, config.Commands{Lint: "exit 0"})
	sctx.Config.CommandOverrides = map[string]config.CommandOverride{"lint": {Additional: []string{local}}}
	outcome, err := (&LintStep{}).Execute(sctx)
	if err == nil {
		t.Fatalf("outcome = %+v, want an error for a machine-local lint check killed by SIGTERM", outcome)
	}
	if !strings.Contains(err.Error(), "machine-local lint check killed by SIGTERM") || !strings.Contains(err.Error(), local) {
		t.Fatalf("error = %q, want the killed machine-local check and its signal", err)
	}
}

func TestLintStep_SignalKilledLocalCheckStopsLaterChecks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX signal fixtures")
	}
	t.Parallel()
	dir, baseSHA, headSHA := setupGitRepo(t)
	killed, later := "kill -TERM $$", "touch later-check-ran"
	sctx := newTestContextWithDBRecords(t, noAgentCalls(t), dir, baseSHA, headSHA, config.Commands{Lint: "exit 0"})
	sctx.Config.CommandOverrides = map[string]config.CommandOverride{"lint": {Additional: []string{killed, later}}}
	_, err := (&LintStep{}).Execute(sctx)
	if err == nil || !strings.Contains(err.Error(), "machine-local lint check killed by SIGTERM") || !strings.Contains(err.Error(), killed) {
		t.Fatalf("error = %v, want the first check's SIGTERM", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "later-check-ran")); statErr == nil {
		t.Fatal("a later lint check ran after an earlier one was killed")
	}
}

func TestLintStep_OrdinaryLintFailureStaysAutoFixable(t *testing.T) {
	t.Parallel()
	// 139 is 128+SIGSEGV: only termination signals are inferred from a shell
	// exit code, so a crash-looking code stays an ordinary finding.
	codes := []string{"1", "2", "139"}
	if runtime.GOOS == "windows" {
		// cmd.exe has no POSIX signal provenance: 143 is an ordinary exit there.
		codes = append(codes, "143")
	}
	for _, code := range codes {
		t.Run("exit "+code, func(t *testing.T) {
			t.Parallel()
			dir, baseSHA, headSHA := setupGitRepo(t)
			sctx := newTestContextWithDBRecords(t, noAgentCalls(t), dir, baseSHA, headSHA, config.Commands{Lint: "exit " + code})
			outcome, err := (&LintStep{}).Execute(sctx)
			if err != nil {
				t.Fatalf("exit %s: unexpected error %v", code, err)
			}
			if !outcome.NeedsApproval || !outcome.AutoFixable || !strings.Contains(outcome.Findings, "linter found issues (exit code "+code+")") {
				t.Fatalf("exit %s: outcome = %+v, want an auto-fixable lint finding", code, outcome)
			}
		})
	}
}

func TestShellCommandResult_ReportsTerminatingSignal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX signal fixtures")
	}
	t.Parallel()
	for _, tc := range []struct {
		command, signal string
		exit            int
	}{
		{"exit 0", "", 0},
		{"exit 1", "", 1},
		{"exit 129", "SIGHUP", 129},
		{"exit 143", "SIGTERM", 143},
		{"exit 137", "SIGKILL", 137},
		{"exit 139", "", 139},
		{"kill -TERM $$", "SIGTERM", -1},
		// A direct signal is named whatever it is, not only the inferred four.
		{"kill -USR1 $$", "SIGUSR1", -1},
	} {
		result, err := runShellCommandResult(context.Background(), t.TempDir(), nil, tc.command, 0, nil, true)
		if err != nil || result.Signal != tc.signal || result.ExitCode != tc.exit {
			t.Errorf("%q = (%+v, %v), want signal %q and exit %d", tc.command, result, err, tc.signal, tc.exit)
		}
	}
}

func TestShellCommandResult_PipelineCancellationIsNotAttributedToASignal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX signal fixtures")
	}
	t.Parallel()
	for _, tc := range []struct {
		name, command string
		exit          int
	}{
		// The pre-change contract for a cancelled command: no error, exit -1.
		{"killed by cancellation", "touch started; sleep 30", -1},
		// A wrapper that turns the cancellation's SIGTERM into exit 130 must
		// not be reported as a SIGINT kill.
		{"trapped cancellation", "trap 'exit 130' TERM; touch started; sleep 30 & wait", 130},
		{"trapped cancellation with exit 137", "trap 'exit 137' TERM; touch started; sleep 30 & wait", 137},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			started := filepath.Join(dir, "started")
			deadline, stop := context.WithTimeout(context.Background(), 10*time.Second)
			defer stop()
			ctx, cancel := context.WithCancel(deadline)
			defer cancel()
			go func() {
				// Cancel only once the command is running (and any trap is
				// installed), so cancellation, not a failed launch, ends it.
				for {
					if _, err := os.Stat(started); err == nil {
						cancel()
						return
					}
					select {
					case <-ctx.Done():
						return
					case <-time.After(10 * time.Millisecond):
					}
				}
			}()
			result, err := runShellCommandResult(ctx, dir, nil, tc.command, 0, nil, true)
			if deadline.Err() != nil {
				t.Fatal("the command never signalled it had started")
			}
			if err != nil || result.ExitCode != tc.exit || result.Signal != "" {
				t.Fatalf("cancelled command = (%+v, %v), want exit %d, no error and no signal", result, err, tc.exit)
			}
		})
	}
}

func TestLintStep_LateCancellationPreservesSignalFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX signal fixtures")
	}
	t.Parallel()
	const pipeHolder = `
(
  trap 'touch draining; while [ ! -f release ]; do sleep 0.05; done; exit 0' TERM
  touch holder-ready
  while :; do sleep 0.05; done
) &
while [ ! -f holder-ready ]; do sleep 0.05; done
`
	for _, tc := range []struct {
		name, termination, diagnostic string
		local                         bool
	}{
		{"configured command", "kill -TERM $$", "lint command killed by SIGTERM", false},
		{"last local check", "sh -c 'kill -INT $$'; exit $?", "machine-local lint check killed by SIGINT", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, baseSHA, headSHA := setupGitRepo(t)
			command := pipeHolder + tc.termination
			sctx := newTestContextWithDBRecords(t, noAgentCalls(t), dir, baseSHA, headSHA, config.Commands{Lint: command})
			if tc.local {
				sctx.Config.Commands.Lint = "exit 0"
				sctx.Config.CommandOverrides = map[string]config.CommandOverride{"lint": {Additional: []string{command}}}
			}
			deadline, stop := context.WithTimeout(context.Background(), 10*time.Second)
			defer stop()
			ctx, cancel := context.WithCancel(deadline)
			defer cancel()
			sctx.Ctx = ctx
			done := make(chan error, 1)
			go func() {
				outcome, err := (&LintStep{}).Execute(sctx)
				if outcome != nil {
					err = fmt.Errorf("signal should fail without findings, got outcome %+v and error %v", outcome, err)
				}
				done <- err
			}()
			poll := time.NewTicker(10 * time.Millisecond)
			defer poll.Stop()
			for {
				if _, err := os.Stat(filepath.Join(dir, "draining")); err == nil {
					break
				}
				select {
				case err := <-done:
					t.Fatalf("lint returned before output draining: %v", err)
				case <-deadline.Done():
					t.Fatal("the pipe holder did not receive SIGTERM from process cleanup")
				case <-poll.C:
				}
			}
			cancel()
			if err := os.WriteFile(filepath.Join(dir, "release"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
					t.Fatalf("lint error = %v, want %q", err, tc.diagnostic)
				}
			case <-deadline.Done():
				t.Fatal("lint did not finish after the pipe holder was released")
			}
		})
	}
}

func TestLintStep_OOMKillNamesSIGKILL(t *testing.T) {
	t.Parallel()
	err := attributeOOMKill(fmt.Errorf("run command %q: %w", "golangci-lint run", shellenv.ErrOutOfMemory))
	if !errors.Is(err, shellenv.ErrOutOfMemory) || !strings.Contains(err.Error(), "killed by SIGKILL") {
		t.Fatalf("error = %v, want SIGKILL named and the out-of-memory diagnosis kept", err)
	}
	if other := errors.New("boom"); attributeOOMKill(other) != other {
		t.Fatal("a non-OOM error must pass through unchanged")
	}
}
