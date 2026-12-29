//go:build unix

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/shellenv"
)

const nativeAgentEscapedPipeHelperEnv = "NM_AGENT_NATIVE_PIPE_HELPER"

func TestNativeAgentCommand_WaitDelayClosesEscapedPipeHolder(t *testing.T) {
	dir := t.TempDir()
	readyFile := filepath.Join(dir, "ready")
	pidFile := filepath.Join(dir, "escaped.pid")
	cmd := exec.CommandContext(context.Background(), os.Args[0], "-test.run=^TestNativeAgentEscapedPipeHelper$")
	cmd.Env = append(os.Environ(),
		nativeAgentEscapedPipeHelperEnv+"=leader",
		"NM_AGENT_NATIVE_PIPE_READY="+readyFile,
		"NM_AGENT_NATIVE_PIPE_PID="+pidFile,
	)
	shellenv.ConfigureShellCommand(cmd)
	cmd.WaitDelay = 100 * time.Millisecond

	started, err := startNativeAgentCommand(cmd, nil, false)
	if err != nil {
		t.Fatalf("startNativeAgentCommand: %v", err)
	}
	defer started.closePipes()

	type readResult struct {
		output string
		err    error
	}
	readCh := make(chan readResult, 1)
	go func() {
		out, err := io.ReadAll(started.stdout)
		readCh <- readResult{output: string(out), err: err}
	}()

	var rr readResult
	select {
	case rr = <-readCh:
	case <-time.After(2 * time.Second):
		started.closePipes()
		started.terminate()
		if b, err := os.ReadFile(pidFile); err == nil {
			if pid, convErr := strconv.Atoi(strings.TrimSpace(string(b))); convErr == nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
		t.Fatal("stdout reader stayed blocked after the leader exited with an escaped pipe holder")
	}

	escapedPID := waitForPidFile(t, pidFile, 5*time.Second)
	t.Cleanup(func() {
		_ = syscall.Kill(escapedPID, syscall.SIGKILL)
	})
	if !strings.Contains(rr.output, "leader done\n") {
		t.Fatalf("stdout output = %q, want leader output", rr.output)
	}
	if rr.err == nil {
		t.Fatalf("stdout read error = nil, want closed-pipe error")
	}
	if err := started.wait(); !errors.Is(err, exec.ErrWaitDelay) {
		t.Fatalf("wait error = %v, want %v", err, exec.ErrWaitDelay)
	}
}

func TestNativeAgentEscapedPipeHelper(t *testing.T) {
	switch os.Getenv(nativeAgentEscapedPipeHelperEnv) {
	case "leader":
		child := exec.Command(os.Args[0], "-test.run=^TestNativeAgentEscapedPipeHelper$")
		child.Env = append(os.Environ(), nativeAgentEscapedPipeHelperEnv+"=escaped",
			"NM_AGENT_NATIVE_PIPE_READY="+os.Getenv("NM_AGENT_NATIVE_PIPE_READY"))
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			os.Exit(2)
		}
		_ = os.WriteFile(os.Getenv("NM_AGENT_NATIVE_PIPE_PID"), []byte(strconv.Itoa(child.Process.Pid)), 0o644)
		if !waitForNativeAgentPipeHelperReady(os.Getenv("NM_AGENT_NATIVE_PIPE_READY"), 5*time.Second) {
			os.Exit(3)
		}
		_, _ = os.Stdout.WriteString("leader done\nescaped pid " + strconv.Itoa(child.Process.Pid) + "\n")
		os.Exit(0)
	case "escaped":
		_, _ = syscall.Setsid()
		_ = os.WriteFile(os.Getenv("NM_AGENT_NATIVE_PIPE_READY"), []byte("ready"), 0o644)
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
}

// TestCodexAgent_Run_ReapsLeakedGrandchildOnCleanExit is the regression test for
// the daemon-crash bug behind the agent-spawning test step.
//
// When a repo has no configured test command, the test step asks the agent to
// run the tests itself. That agent (codex here) spawns a test runner whose
// worker pool can outlive it. ConfigureShellCommand isolates the agent in its
// own process group and installs a cmd.Cancel that SIGKILLs the group - but
// cmd.Cancel only fires on context cancellation. On a clean exit (exit 0)
// nothing reaped the group, so the worker grandchildren leaked. Across runs
// those orphans accumulate (each a multi-hundred-MB worker pool) until the host
// is out of memory and the OS OOM-killer SIGKILLs the daemon, which the next
// daemon start reports as "daemon crashed during execution".
//
// The fake codex backgrounds a grandchild whose stdio is detached (so it does
// not hold the agent's stdout pipe open, which would wedge the parser instead
// of exercising the clean-exit leak path), records its pid, prints a valid
// result, and exits 0. After the fix the deferred TerminateShellCommandGroup
// reaps the group on this success path, so the grandchild is gone once Run
// returns. Before the fix it survived.
func TestCodexAgent_Run_ReapsLeakedGrandchildOnCleanExit(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "grandchild.pid")
	bin := writeFakeCodex(t, dir, `#!/bin/sh
# Background a long-lived grandchild that outlives this leader, mirroring a test
# runner's worker pool. Detach its stdio so it does not keep the agent's
# stdout/stderr pipe open.
( sleep 120 >/dev/null 2>&1 ) &
echo $! > "`+pidFile+`"
printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"ok\":true}"}}'
exit 0
`, "")

	ca := &codexAgent{bin: bin}
	result, err := ca.Run(context.Background(), RunOpts{Prompt: "run the tests", CWD: t.TempDir()})
	if err != nil {
		t.Fatalf("Run returned error (the daemon would fail the step, not crash): %v", err)
	}
	if result.Text != `{"ok":true}` {
		t.Fatalf("unexpected agent text: %q", result.Text)
	}

	grandchild := waitForPidFile(t, pidFile, 5*time.Second)
	// Once Run has returned, the deferred TerminateShellCommandGroup must have
	// SIGKILLed the whole group. Poll briefly to absorb signal-delivery jitter.
	if !pidGoneWithin(grandchild, 5*time.Second) {
		_ = syscall.Kill(grandchild, syscall.SIGKILL) // do not orphan a real process
		t.Fatalf("grandchild pid %d still alive after clean agent exit; the process group leaked "+
			"(this is the leak that OOM-kills the daemon)", grandchild)
	}
}

// TestCodexAgent_Run_CancellationTerminatesProcessGroup proves an invocation
// timeout retains the native command's process-group cleanup. A tool child
// must not survive cancellation of its agent.
func TestCodexAgent_Run_CancellationTerminatesProcessGroup(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "grandchild.pid")
	bin := writeFakeCodex(t, dir, `#!/bin/sh
( sleep 120 >/dev/null 2>&1 ) &
echo $! > "`+pidFile+`"
sleep 120
`, "")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := (&codexAgent{bin: bin}).Run(ctx, RunOpts{Prompt: "review", CWD: dir})
		done <- err
	}()
	grandchild := waitForPidFile(t, pidFile, 5*time.Second)
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected cancellation")
		}
	case <-time.After(5 * time.Second):
		_ = syscall.Kill(grandchild, syscall.SIGKILL)
		t.Fatal("agent did not return after cancellation")
	}
	if !pidGoneWithin(grandchild, 5*time.Second) {
		_ = syscall.Kill(grandchild, syscall.SIGKILL)
		t.Fatalf("grandchild pid %d survived cancelled agent process group", grandchild)
	}
}

func TestClaudeAgent_LargeStdinReapsGrandchildHoldingPipesOnLeaderExit(t *testing.T) {
	dir := t.TempDir()
	readyFile := filepath.Join(dir, "ready")
	pidFile := filepath.Join(dir, "grandchild.pid")
	t.Setenv("NM_CLAUDE_STDIN_HELPER", "spawn-grandchild")
	t.Setenv("NM_CLAUDE_STDIN_READY", readyFile)
	t.Setenv("NM_CLAUDE_STDIN_PID", pidFile)

	a := newClaudeStdinHelperAgent(t)
	result, err := a.runOnce(context.Background(), RunOpts{
		Prompt: strings.Repeat("p", 2*1024*1024),
		CWD:    dir,
	})
	if err != nil {
		t.Fatalf("Claude run with inherited-pipe holder: %v", err)
	}
	if result.Text != "ok" {
		t.Fatalf("Claude result text = %q, want ok", result.Text)
	}

	grandchild := waitForPidFile(t, pidFile, 5*time.Second)
	if !pidGoneWithin(grandchild, 5*time.Second) {
		_ = syscall.Kill(grandchild, syscall.SIGKILL)
		t.Fatalf("Claude grandchild pid %d survived clean leader exit", grandchild)
	}
}

func TestCodexAgent_Run_ReapsGrandchildHoldingStdoutPipeOnLeaderExit(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "grandchild.pid")
	bin := writeFakeCodex(t, dir, `#!/bin/sh
	( sleep 120 ) &
	echo $! > "`+pidFile+`"
	printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"ok\":true}"}}'
	exit 0
	`, "")

	ca := &codexAgent{bin: bin}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	type runResult struct {
		result *Result
		err    error
	}
	done := make(chan runResult, 1)
	go func() {
		result, err := ca.Run(ctx, RunOpts{Prompt: "run the tests", CWD: t.TempDir()})
		done <- runResult{result: result, err: err}
	}()

	var rr runResult
	select {
	case rr = <-done:
	case <-time.After(1500 * time.Millisecond):
		cancel()
		if b, err := os.ReadFile(pidFile); err == nil {
			if pid, convErr := strconv.Atoi(strings.TrimSpace(string(b))); convErr == nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
		t.Fatal("agent run did not return after its leader exited while a grandchild held stdout open")
	}

	if rr.err != nil {
		t.Fatalf("Run returned error: %v", rr.err)
	}
	if rr.result.Text != `{"ok":true}` {
		t.Fatalf("unexpected agent text: %q", rr.result.Text)
	}

	grandchild := waitForPidFile(t, pidFile, 5*time.Second)
	if !pidGoneWithin(grandchild, 5*time.Second) {
		_ = syscall.Kill(grandchild, syscall.SIGKILL)
		t.Fatalf("grandchild pid %d still alive after leader exit with inherited stdout", grandchild)
	}
}

func waitForPidFile(t *testing.T, path string, timeout time.Duration) int {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		b, err := os.ReadFile(path)
		if err == nil {
			if v, convErr := strconv.Atoi(strings.TrimSpace(string(b))); convErr == nil && v > 0 {
				return v
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for a pid in %s", path)
	return 0
}

// pidGoneWithin reports whether pid stops existing within the window. kill(pid,
// 0) returns ESRCH once the process is gone (the grandchild reparents to init
// after the leader exits, so init reaps it the moment it is SIGKILLed).
func pidGoneWithin(pid int, window time.Duration) bool {
	deadline := time.Now().Add(window)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return syscall.Kill(pid, 0) == syscall.ESRCH
}

func waitForNativeAgentPipeHelperReady(path string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

// escapedStdoutHolder is a script fragment that leaves a session-detached
// process holding the agent's stdout open after the agent exits, so neither
// the process-group kill nor EOF ends the drain and WaitDelay must.
func escapedStdoutHolder(t *testing.T, dir string) string {
	t.Helper()
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("setsid not available")
	}
	pidFile := filepath.Join(dir, "holder.pid")
	t.Cleanup(func() {
		if b, err := os.ReadFile(pidFile); err == nil {
			if pid, convErr := strconv.Atoi(strings.TrimSpace(string(b))); convErr == nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	// The wait matters: until setsid() runs the holder is still in the agent's
	// process group and the exit-time group kill would reap it.
	return "setsid sleep 120 &\nholder=$!\necho $holder > \"" + pidFile + "\"\n" +
		"while [ \"$(ps -o sid= -p $holder)\" = \"$(ps -o sid= -p $$)\" ]; do sleep 0.02; done\n"
}

// The Test step runs its analyzer with RequireCompletedChildren and a result
// schema (runTestAnalyzer). Under exactly those options a cleanly exited agent
// whose result was fully written must finish even when an escaped descendant
// keeps stdout open until WaitDelay force-closes it.
// Keep these native-agent subtests sequential: they write executable fixtures,
// and a concurrent fork can briefly inherit another fixture's writable fd,
// causing exec to fail with ETXTBSY even after the writer closes its copy.
func TestNativeAgents_FinishedResultSurvivesEscapedStdoutHolder(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}`)
	tests := []struct {
		name string
		run  func(t *testing.T, dir, holder string) (*Result, error)
	}{
		{"claude", func(t *testing.T, dir, holder string) (*Result, error) {
			return runFakeClaudeResult(t, dir, holder, schema)
		}},
		{"codex", func(t *testing.T, dir, holder string) (*Result, error) {
			return runFakeCodexResult(t, dir, holder, schema)
		}},
		{"pi", func(t *testing.T, dir, holder string) (*Result, error) {
			return runFakePiResult(t, dir, holder)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			res, err := tt.run(t, dir, escapedStdoutHolder(t, dir))
			if err != nil {
				t.Fatalf("Run = %v, want the finished result", err)
			}
			if res.Text != "ok" && string(res.Output) != `{"ok":true}` {
				t.Fatalf("result = text %q output %q, want the finished result", res.Text, res.Output)
			}
		})
	}
}

func TestNativeAgents_RejectedExitRetainsStructuredObservation(t *testing.T) {
	// The second schema requires a field the answer lacks: the slip must not
	// hide what the agent reported.
	for name, schema := range map[string]string{
		"valid":         `{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}`,
		"contract slip": `{"type":"object","properties":{"ok":{"type":"boolean"},"reason":{"type":"string"}},"required":["ok","reason"]}`,
	} {
		t.Run(name, func(t *testing.T) { testRejectedExitObservation(t, schema) })
	}
}

func testRejectedExitObservation(t *testing.T, schema string) {
	const structured = `{"type":"result","subtype":"success","is_error":false,"result":"ok","structured_output":{"ok":true}}`
	for _, tc := range []struct {
		newAgent func(string) Agent
		events   string
	}{
		{func(bin string) Agent { return &claudeAgent{bin: bin} }, structured},
		{func(bin string) Agent { return &grokAgent{bin: bin} }, structured},
		{func(bin string) Agent { return &codexAgent{bin: bin} }, `{"type":"item.completed","item":{"type":"agent_message","text":"{\"ok\":true}"}}`},
		{func(bin string) Agent { return &piAgent{bin: bin} }, `{"type":"agent_end","messages":[{"role":"assistant","content":[{"type":"text","text":"{\"ok\":true}"}]}]}`},
		{func(bin string) Agent { return &acpxAgent{bin: bin, target: "fixture"} }, `{"method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","text":"{\"ok\":true}"}}}`},
		{func(bin string) Agent { return &antigravityAgent{bin: bin} }, `{"event":"step_update","step_update":{"text_delta":"{\"ok\":true}"}}
{"event":"result","result":{"status":"SUCCESS"}}`},
		{func(bin string) Agent { return &copilotAgent{bin: bin} }, `{"type":"assistant.message","data":{"content":"{\"ok\":true}"}}
{"type":"result","exitCode":0}`},
	} {
		t.Run(tc.newAgent("").Name(), func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "fixture")
			// Emit the normal result, then fail completion without a process-group probe.
			if err := os.WriteFile(bin, []byte("#!/bin/sh\ncat >/dev/null\nprintf '%s\\n' '"+tc.events+"'\nexit 1\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			var attempt Attempt
			_, err := tc.newAgent(bin).Run(t.Context(), RunOpts{
				CWD: dir, Prompt: "p", RequireCompletedChildren: true,
				JSONSchema: json.RawMessage(schema),
				OnAttempt:  func(a Attempt) { attempt = a },
			})
			if err == nil || !strings.Contains(err.Error(), "exited: exit status 1") || attempt.Err == nil {
				t.Fatalf("expected rejected completion, got %v", err)
			}
			if attempt.Result == nil || string(attempt.Result.Output) != `{"ok":true}` {
				t.Fatal("failed attempt lost its structured observation")
			}
		})
	}
}

// RequireCompletedChildren must stay fail-closed on the WaitDelay path: an
// agent that wrote its result but left a child in its own process group still
// running is refused, because the owned-children probe runs before WaitDelay can
// turn the run into a swallowable ErrWaitDelay.
func TestNativeAgents_RequireCompletedChildrenRefusesActiveOwnedChild(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}`)
	tests := []struct {
		name string
		run  func(t *testing.T, dir, holder string) (*Result, error)
	}{
		{"claude", func(t *testing.T, dir, holder string) (*Result, error) {
			return runFakeClaudeResult(t, dir, holder, schema)
		}},
		{"codex", func(t *testing.T, dir, holder string) (*Result, error) {
			return runFakeCodexResult(t, dir, holder, schema)
		}},
		{"pi", func(t *testing.T, dir, holder string) (*Result, error) {
			return runFakePiResult(t, dir, holder)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			_, err := tt.run(t, dir, ownedStdoutHolder(t, dir))
			if errors.Is(err, context.DeadlineExceeded) && strings.Contains(err.Error(), "native check completion is unverified:") {
				// A ps probe that uses up the settle window must also refuse
				// completion, but cannot certify the member's current identity.
				return
			}
			if err == nil || !strings.Contains(err.Error(), "agent exited with active owned children") {
				t.Fatalf("Run error = %v, want refusal for active owned children", err)
			}
			// The refusal must name the surviving member so a wild report
			// identifies which process refused to exit (issue #1614).
			member := waitForPidFile(t, filepath.Join(dir, "owned.pid"), 5*time.Second)
			if !strings.Contains(err.Error(), "pid "+strconv.Itoa(member)) || !strings.Contains(err.Error(), "(sleep 120)") {
				t.Fatalf("Run error = %v, want member pid %d and its command named", err, member)
			}
		})
	}
}

// TestNativeAgents_RequireCompletedChildrenAcceptsFinishingOwnedChild is the
// issue #1614 regression: a member of the agent's own process group that was
// still finishing when the leader exited must not fail the run - the bounded
// re-probe sees it leave inside the settle window. A single-shot probe (the
// old behavior) refused this shape outright.
func TestNativeAgents_RequireCompletedChildrenAcceptsFinishingOwnedChild(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}`)
	tests := []struct {
		name string
		run  func(t *testing.T, dir, holder string) (*Result, error)
	}{
		{"claude", func(t *testing.T, dir, holder string) (*Result, error) {
			return runFakeClaudeResult(t, dir, holder, schema)
		}},
		{"codex", func(t *testing.T, dir, holder string) (*Result, error) {
			return runFakeCodexResult(t, dir, holder, schema)
		}},
		{"pi", func(t *testing.T, dir, holder string) (*Result, error) {
			return runFakePiResult(t, dir, holder)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			res, err := tt.run(t, dir, finishingOwnedChild(t, dir))
			if err != nil {
				t.Fatalf("Run = %v, want the finished result", err)
			}
			if res.Text != "ok" && string(res.Output) != `{"ok":true}` {
				t.Fatalf("result = text %q output %q, want the finished result", res.Text, res.Output)
			}
		})
	}
}

// finishingOwnedChild leaves a member in the agent's own process group that
// outlives the leader by well under the settle window, with its stdio detached
// so it does not hold the agent's pipes - the shape a test runner's last
// worker or a toolchain helper mid-shutdown takes (issue #1614).
func finishingOwnedChild(t *testing.T, dir string) string {
	t.Helper()
	return "( sleep 0.4 ) >/dev/null 2>&1 &\n"
}

// ownedStdoutHolder leaves a child in the agent's own process group holding
// stdout, so the owned-children probe sees it still running.
func ownedStdoutHolder(t *testing.T, dir string) string {
	t.Helper()
	pidFile := filepath.Join(dir, "owned.pid")
	t.Cleanup(func() {
		if b, err := os.ReadFile(pidFile); err == nil {
			if pid, convErr := strconv.Atoi(strings.TrimSpace(string(b))); convErr == nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	return "sleep 120 &\necho $! > \"" + pidFile + "\"\n"
}

func runFakeClaudeResult(t *testing.T, dir, holder string, schema json.RawMessage) (*Result, error) {
	t.Helper()
	const events = `{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"ok"}]}}
{"type":"result","subtype":"success","is_error":false,"result":"ok","structured_output":{"ok":true}}`
	bin := filepath.Join(dir, "claude")
	script := "#!/bin/sh\ncat > /dev/null\n" + holder + "printf '%s\\n' '" + events + "'\nexit 0\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake claude: %v", err)
	}
	return (&claudeAgent{bin: bin}).runOnce(context.Background(), RunOpts{Prompt: "p", CWD: dir, JSONSchema: schema, RequireCompletedChildren: true})
}

func runFakeCodexResult(t *testing.T, dir, holder string, schema json.RawMessage) (*Result, error) {
	t.Helper()
	const message = `{"type":"item.completed","item":{"type":"agent_message","text":"{\"ok\":true}"}}`
	bin := writeFakeCodex(t, dir, "#!/bin/sh\ncat > /dev/null\n"+holder+"printf '%s\\n' '"+message+"'\nexit 0\n", "")
	return (&codexAgent{bin: bin}).Run(context.Background(), RunOpts{Prompt: "p", CWD: dir, JSONSchema: schema, RequireCompletedChildren: true})
}

func runFakePiResult(t *testing.T, dir, holder string) (*Result, error) {
	t.Helper()
	const end = `{"type":"agent_end","messages":[{"role":"assistant","content":[{"type":"text","text":"ok"}]}]}`
	bin := writeFakePi(t, dir, "#!/bin/sh\ncat > /dev/null\n"+holder+"printf '%s\\n' '"+end+"'\nexit 0\n", "")
	return (&piAgent{bin: bin}).Run(context.Background(), RunOpts{Prompt: "p", CWD: dir, RequireCompletedChildren: true})
}

// Without a captured result, the real read failure is reported - not the
// WaitDelay expiry that hid it - and the error says so.
func TestNativeAgents_UnfinishedRunKeepsParseErrorOverWaitDelay(t *testing.T) {
	dir := t.TempDir()
	holder := escapedStdoutHolder(t, dir)
	bin := writeFakeCodex(t, dir, "#!/bin/sh\ncat > /dev/null\n"+holder+"exit 0\n", "")
	_, err := (&codexAgent{bin: bin}).Run(context.Background(), RunOpts{Prompt: "p", CWD: dir})
	if err == nil {
		t.Fatal("Run succeeded without any result")
	}
	if !errors.Is(err, os.ErrClosed) || !strings.Contains(err.Error(), "codex parse events (result received: false): ") {
		t.Fatalf("error = %v, want the parse error leading", err)
	}
}

func TestCodexEmptyResultEventIsReportedAsReceived(t *testing.T) {
	dir := t.TempDir()
	holder := escapedStdoutHolder(t, dir)
	message := `{"type":"item.completed","item":{"type":"agent_message","text":""}}`
	bin := writeFakeCodex(t, dir, "#!/bin/sh\ncat > /dev/null\n"+holder+"printf '%s\\n' '"+message+"'\nexit 0\n", "")
	_, err := (&codexAgent{bin: bin}).Run(context.Background(), RunOpts{Prompt: "p", CWD: dir})
	if err == nil {
		t.Fatal("Run succeeded without usable result text")
	}
	if !strings.Contains(err.Error(), "codex parse events (result received: true): ") {
		t.Fatalf("error = %v, want received result event reported", err)
	}
}
