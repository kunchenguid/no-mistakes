package update

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/daemon"
	"github.com/kunchenguid/no-mistakes/internal/paths"
)

type daemonResetError struct {
	err           error
	daemonOffline bool
}

func (e *daemonResetError) Error() string {
	return e.err.Error()
}

func (e *daemonResetError) Unwrap() error {
	return e.err
}

func (u *updater) ensureDaemonUsesCurrentExecutable() error {
	if u == nil || u.paths == nil || u.executablePath == "" {
		return nil
	}
	alive, err := daemonIsRunning(u.paths)
	if err != nil || !alive {
		return nil
	}
	runningPath, err := daemonExecutablePath(u.paths)
	if err != nil || runningPath == "" {
		if err != nil {
			return fmt.Errorf("cannot determine daemon executable path: %w", err)
		}
		return errors.New("cannot determine daemon executable path")
	}
	currentPath := resolveExecutablePath(u.executablePath)
	runningPath = resolveExecutablePath(runningPath)
	if executablePathsMatch(currentPath, runningPath) {
		return nil
	}
	if u.restartWhenIdle && u.runsWereActive {
		// The daemon restarts through its own executable file, which this
		// update would not replace.
		return fmt.Errorf("daemon is running from %s, but update is running from %s; with active runs, run update using the binary that started the daemon, or pass --force", runningPath, currentPath)
	}
	u.restartWhenIdle = false
	if u.confirmDaemonTakeover(runningPath, currentPath) {
		return nil
	}
	return fmt.Errorf("daemon is running from %s, but update is running from %s; run update using the same binary that started the daemon, or restart the daemon from this binary first", runningPath, currentPath)
}

func (u *updater) confirmDaemonTakeover(runningPath, currentPath string) bool {
	if u.assumeYes {
		fmt.Fprintf(u.stderrWriter(), "daemon is running from %s, but update is running from %s; replacing the running daemon because -y was provided\n", runningPath, currentPath)
		return true
	}

	fmt.Fprintf(u.stderrWriter(), "daemon is running from %s, but update is running from %s\n", runningPath, currentPath)
	fmt.Fprint(u.stderrWriter(), "Replace the running daemon with this binary? [y/N] ")
	return readYes(u.stdin)
}

func executablePathsMatch(a, b string) bool {
	if currentGOOS != "windows" {
		return a == b
	}
	a = filepath.Clean(strings.ReplaceAll(a, `\`, "/"))
	b = filepath.Clean(strings.ReplaceAll(b, `\`, "/"))
	return strings.EqualFold(a, b)
}

// defaultResetDaemon restarts the daemon. daemonExpected records that daemon
// artifacts existed before update's first probe, which may have cleared a dead
// daemon's socket and PID file; that daemon is still started again.
//
// On Linux and macOS the start runs the newly installed binary at exe as a
// child: the in-process daemon.Start is the old version's code and would
// reinstall the systemd unit or LaunchAgent from the old template, so new
// service settings would never land.
func defaultResetDaemon(p *paths.Paths, daemonExpected bool, exe string) error {
	if p == nil {
		return nil
	}
	alive, err := daemonIsRunning(p)
	if err == nil && !alive && !daemonExpected && !daemonArtifactsExist(p) {
		return nil
	}
	if err := daemonStop(p); err != nil {
		return fmt.Errorf("stop daemon: %w", err)
	}
	start := func() error { return daemonStart(p) }
	if exe != "" && (currentGOOS == "linux" || currentGOOS == "darwin") {
		start = func() error { return daemonStartExecutable(exe) }
	}
	if err := start(); err != nil {
		running, checkErr := daemonIsRunning(p)
		offline := checkErr == nil && !running
		return &daemonResetError{err: fmt.Errorf("start daemon: %w", err), daemonOffline: offline}
	}
	return nil
}

// runDaemonStart starts the daemon through `exe daemon start` and waits for it.
// Warnings from a successful start are passed on to stderr.
func runDaemonStart(exe string) error {
	cmd := exec.Command(exe, "daemon", "start")
	cmd.Env = append(os.Environ(), noUpdateCheckEnv+"=1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stdout.String() + stderr.String()); msg != "" {
			return fmt.Errorf("%s daemon start: %w: %s", exe, err, msg)
		}
		return fmt.Errorf("%s daemon start: %w", exe, err)
	}
	_, _ = os.Stderr.Write(stderr.Bytes())
	return nil
}

func daemonArtifactsExist(p *paths.Paths) bool {
	for _, path := range []string{p.Socket(), p.PIDFile()} {
		if _, err := os.Stat(path); err == nil {
			return true
		}
	}
	return false
}

func runningDaemonExecutablePath(p *paths.Paths) (string, error) {
	if p == nil {
		return "", fmt.Errorf("resolve daemon executable: nil paths")
	}
	pid, err := daemon.ReadPID(p)
	if err != nil {
		return "", fmt.Errorf("resolve daemon executable: %w", err)
	}
	path, err := executablePathForPID(pid)
	if err != nil {
		return "", fmt.Errorf("resolve daemon executable: %w", err)
	}
	if path == "" {
		return "", fmt.Errorf("resolve daemon executable: empty process command")
	}
	return resolveExecutablePath(path), nil
}

func executablePathForPID(pid int) (string, error) {
	if currentGOOS == "linux" {
		return os.Readlink(filepath.Join("/proc", strconv.Itoa(pid), "exe"))
	}
	if currentGOOS == "windows" {
		return windowsExecutablePathForPID(pid)
	}
	cmd := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "comm=")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func resolveExecutablePath(path string) string {
	if path == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}
