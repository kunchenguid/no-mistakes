package steps

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/config"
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

func TestLintStep_OrdinaryLintFailureStaysAutoFixable(t *testing.T) {
	t.Parallel()
	// 139 is 128+SIGSEGV: only termination signals are inferred from a shell
	// exit code, so a crash-looking code stays an ordinary finding.
	for _, code := range []string{"1", "2", "139"} {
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
		{"exit 143", "SIGTERM", 143},
		{"exit 137", "SIGKILL", 137},
		{"exit 139", "", 139},
		{"kill -TERM $$", "SIGTERM", -1},
	} {
		result, err := runShellCommandResult(context.Background(), t.TempDir(), nil, tc.command, 0, nil)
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
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	result, _ := runShellCommandResult(ctx, t.TempDir(), nil, "sleep 30", 0, nil)
	if ctx.Err() == nil {
		t.Fatal("command finished before the pipeline cancelled it")
	}
	if result.Signal != "" {
		t.Fatalf("signal = %q, want none: the pipeline's own cancellation keeps its existing path", result.Signal)
	}
}
