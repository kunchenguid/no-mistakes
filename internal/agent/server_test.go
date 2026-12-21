package agent

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/runenv"
)

// TestStartServerWithPort_DetectsEarlyExit verifies that when the spawned
// server exits before becoming healthy (e.g. `acli` not installed, bad
// flags, or port bind failure), startup fails fast instead of waiting the
// full health-check deadline.
func TestStartServerWithPort_DetectsEarlyExit(t *testing.T) {
	bin, err := exec.LookPath("true")
	if err != nil {
		t.Skip("true binary not available")
	}

	start := time.Now()
	srv, err := startServerWithPort(context.Background(), "test", bin, nil, t.TempDir(), "/healthcheck", 1, newSubprocessContext(runenv.Overlay{}, nil))
	elapsed := time.Since(start)

	if err == nil {
		srv.shutdown()
		t.Fatal("expected error when server exits before becoming healthy")
	}
	if !strings.Contains(err.Error(), "exit") || !strings.Contains(err.Error(), "status 0") {
		t.Errorf("error should mention the early clean exit status, got: %v", err)
	}
	if strings.Contains(err.Error(), "%!") {
		t.Errorf("error contains an invalid formatting diagnostic: %v", err)
	}
	if elapsed > 5*time.Second {
		t.Errorf("should fail fast on early exit, waited %v", elapsed)
	}
}

func TestStartServerWithPortAppliesForgeEnvironment(t *testing.T) {
	dir := t.TempDir()
	capture := filepath.Join(dir, "env.txt")
	name := "fake-server"
	script := "#!/bin/sh\nprintf 'config:%s token:%s disable:%s\\n' \"$GLAB_CONFIG_DIR\" \"${GITLAB_TOKEN:+set}\" \"$COMPACT_ADVISER_DISABLE\" > \"$CAPTURE_FILE\"\nexit 1\n"
	if runtime.GOOS == "windows" {
		name += ".cmd"
		script = "@echo off\r\nset TOKENSTATE=\r\nif defined GITLAB_TOKEN set TOKENSTATE=set\r\necho config:%GLAB_CONFIG_DIR% token:%TOKENSTATE% disable:%COMPACT_ADVISER_DISABLE%>\"%CAPTURE_FILE%\"\r\nexit /b 1\r\n"
	}
	bin := filepath.Join(dir, name)
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GITLAB_TOKEN", "ambient-must-not-leak")
	t.Setenv(CompactAdviserDisableEnvVar, "0")

	_, err := startServerWithPort(context.Background(), "test", bin, nil, dir, "/healthcheck", 1, newSubprocessContext(runenv.Overlay{
		Set: map[string]string{
			"CAPTURE_FILE":    capture,
			"GLAB_CONFIG_DIR": "/profiles/work",
		},
		Unset: []string{"GITLAB_TOKEN"},
	}, nil))
	if err == nil {
		t.Fatal("expected fake server to exit")
	}
	data, readErr := os.ReadFile(capture)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if got := strings.TrimSpace(string(data)); got != "config:/profiles/work token: disable:1" {
		t.Fatalf("managed server environment = %q", got)
	}
}

// TestStartServerWithPortAppliesEnvScrub spawns a managed server and observes
// that agent_env_scrub removed the named variables from its environment, even
// when the ambient environment, the run overlay, and the adapter's own extra
// environment all carry them.
func TestStartServerWithPortAppliesEnvScrub(t *testing.T) {
	dir := t.TempDir()
	capture := filepath.Join(dir, "env.txt")
	name := "fake-server"
	script := "#!/bin/sh\nprintf 'sock:%s pid:%s gate:%s\\n' \"${SSH_AUTH_SOCK:+set}\" \"${SSH_AGENT_PID:+set}\" \"$NO_MISTAKES_GATE\" > \"$CAPTURE_FILE\"\nexit 1\n"
	if runtime.GOOS == "windows" {
		name += ".cmd"
		script = "@echo off\r\nset SOCKSTATE=\r\nset PIDSTATE=\r\nif defined SSH_AUTH_SOCK set SOCKSTATE=set\r\nif defined SSH_AGENT_PID set PIDSTATE=set\r\necho sock:%SOCKSTATE% pid:%PIDSTATE% gate:%NO_MISTAKES_GATE%>\"%CAPTURE_FILE%\"\r\nexit /b 1\r\n"
	}
	bin := filepath.Join(dir, name)
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSH_AUTH_SOCK", "/run/user/ambient/agent.sock")

	_, err := startServerWithPort(context.Background(), "test", bin, nil, dir, "/healthcheck", 1, newSubprocessContext(runenv.Overlay{
		Set: map[string]string{
			"CAPTURE_FILE":  capture,
			"SSH_AGENT_PID": "4242",
		},
	}, []string{"SSH_AUTH_SOCK", "SSH_AGENT_PID"}), []string{"SSH_AUTH_SOCK=/tmp/adapter.sock"})
	if err == nil {
		t.Fatal("expected fake server to exit")
	}
	data, readErr := os.ReadFile(capture)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if got := strings.TrimSpace(string(data)); got != "sock: pid: gate:1" {
		t.Fatalf("managed server environment = %q, want both ssh agent variables removed and the gate marker kept", got)
	}
}

// TestDefaultHealthTimeout pins the cold-start budget for a freshly spawned
// managed server. Bumped to 60s to absorb opencode boots of 15s+ when the
// host is under load.
func TestDefaultHealthTimeout(t *testing.T) {
	if defaultHealthTimeout != 60*time.Second {
		t.Errorf("defaultHealthTimeout = %v, want 60s", defaultHealthTimeout)
	}
}

// TestWaitForHealth_TimesOut verifies that when the process stays alive but
// never answers its health endpoint, waitForHealth gives up after the
// configured healthTimeout and reports the duration it waited.
func TestWaitForHealth_TimesOut(t *testing.T) {
	bin, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("sleep binary not available")
	}

	cmd := exec.Command(bin, "30")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start sleep: %v", err)
	}
	defer func() { _ = cmd.Process.Kill() }()

	// Port 1 has nothing listening, so health probes fail with connection
	// refused but the process never exits — exercising the deadline path.
	srv := &managedServer{cmd: cmd, port: 1, exited: make(chan struct{}), healthTimeout: 100 * time.Millisecond}
	go func() {
		srv.waitErr = cmd.Wait()
		close(srv.exited)
	}()

	start := time.Now()
	err = srv.waitForHealth(context.Background(), "/healthcheck")
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected timeout error")
	}
	if !strings.Contains(err.Error(), "health check timed out") {
		t.Errorf("error should mention health-check timeout, got: %v", err)
	}
	if elapsed < 100*time.Millisecond {
		t.Errorf("returned before deadline, waited only %v", elapsed)
	}
	if elapsed > 5*time.Second {
		t.Errorf("waited far past short deadline: %v", elapsed)
	}
}

func TestSetManagedServerOutput_RoutesSubprocessOutput(t *testing.T) {
	// Use `sh -c` to emit known bytes to both stdout and stderr, then exit.
	// This exercises the same fd-inheritance path startServerWithPort uses.
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not available")
	}

	var buf bytes.Buffer
	SetManagedServerOutput(&buf)
	t.Cleanup(func() { SetManagedServerOutput(nil) })

	// Reproduce the fd-wiring startServerWithPort does so we can assert the
	// writer is honored without needing a real health endpoint.
	cmd := exec.Command(sh, "-c", "echo hello-out; echo hello-err 1>&2")
	cmd.Stdin = nil
	out := currentManagedServerOutput()
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Run(); err != nil {
		t.Fatalf("run subprocess: %v", err)
	}

	got := buf.String()
	if !strings.Contains(got, "hello-out") || !strings.Contains(got, "hello-err") {
		t.Fatalf("managed-server writer did not capture subprocess output, got: %q", got)
	}
}

func TestManagedServerOutputIsSeparatedFromLifecycleFailureSummary(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not available")
	}

	var managedOutput bytes.Buffer
	SetManagedServerOutput(&managedOutput)
	t.Cleanup(func() { SetManagedServerOutput(nil) })
	var lifecycle bytes.Buffer
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&lifecycle, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(previousLogger) })

	_, err = startServerWithPort(
		context.Background(),
		"opencode",
		sh,
		[]string{"-c", "echo verbose-managed-output; echo managed-failure 1>&2; exit 17"},
		t.TempDir(),
		"/healthcheck",
		1,
		newSubprocessContext(runenv.Overlay{}, nil),
	)
	if err == nil {
		t.Fatal("expected managed server startup failure")
	}
	for _, want := range []string{"verbose-managed-output", "managed-failure"} {
		if !strings.Contains(managedOutput.String(), want) {
			t.Errorf("managed output missing %q: %s", want, managedOutput.String())
		}
		if strings.Contains(lifecycle.String(), want) {
			t.Errorf("lifecycle log leaked raw managed output %q: %s", want, lifecycle.String())
		}
	}
	for _, want := range []string{
		"managed agent server started",
		"managed agent server exited",
		"managed agent server startup failed",
	} {
		if !strings.Contains(lifecycle.String(), want) {
			t.Errorf("lifecycle log missing %q: %s", want, lifecycle.String())
		}
	}
}

func TestSetManagedServerOutput_NilResetsToDefault(t *testing.T) {
	SetManagedServerOutput(&bytes.Buffer{})
	SetManagedServerOutput(nil)
	if currentManagedServerOutput() != os.Stderr {
		t.Fatal("nil should reset to os.Stderr")
	}
}

// TestStartServerWithPort_RemovesPIDFileOnEarlyExit proves that when a
// server exits before passing its health check, shutdown() still cleans up
// the tracking file so recovery won't later try to reap a non-existent PID.
func TestStartServerWithPort_RemovesPIDFileOnEarlyExit(t *testing.T) {
	bin, err := exec.LookPath("true")
	if err != nil {
		t.Skip("true binary not available")
	}

	pidsDir := t.TempDir()
	SetServerPIDsDir(pidsDir)
	t.Cleanup(func() { SetServerPIDsDir("") })

	srv, err := startServerWithPort(context.Background(), "test", bin, nil, t.TempDir(), "/healthcheck", 1, newSubprocessContext(runenv.Overlay{}, nil))
	if err == nil {
		srv.shutdown()
		t.Fatal("expected error when server exits before becoming healthy")
	}

	entries, rdErr := os.ReadDir(pidsDir)
	if rdErr != nil {
		t.Fatalf("read pids dir: %v", rdErr)
	}
	if len(entries) != 0 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("expected no leftover pid files, got %v", names)
	}
}

// TestManagedServerShutdown_RemovesPIDFile covers the graceful-shutdown
// happy path: a running subprocess whose PID file gets cleaned once the
// process exits.
func TestManagedServerShutdown_RemovesPIDFile(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not available")
	}

	pidsDir := t.TempDir()
	SetServerPIDsDir(pidsDir)
	t.Cleanup(func() { SetServerPIDsDir("") })

	cmd := exec.Command(sh, "-c", "sleep 30")
	configureManagedServerCmd(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start sh: %v", err)
	}

	pidFile := writeServerPIDFile(pidsDir, ServerPIDInfo{
		PID:       cmd.Process.Pid,
		Agent:     "test",
		Bin:       sh,
		Port:      0,
		StartedAt: time.Now().UTC(),
	})
	if pidFile == "" {
		t.Fatal("expected pid file path")
	}

	srv := &managedServer{cmd: cmd, pidFile: pidFile, exited: make(chan struct{})}
	go func() {
		srv.waitErr = cmd.Wait()
		close(srv.exited)
	}()

	srv.shutdown()

	if _, err := os.Stat(pidFile); !os.IsNotExist(err) {
		t.Errorf("pid file should be removed after shutdown, got err=%v", err)
	}
}
