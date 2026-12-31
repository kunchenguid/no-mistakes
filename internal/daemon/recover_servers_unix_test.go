//go:build !windows

package daemon

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/paths"
)

// spawnSleepProcess launches `sleep 30` in its own process group so that a
// reap test that kills the pgroup can't take out the go test runner. The
// returned *exec.Cmd lets the caller clean up with killAndWait.
func spawnSleepProcess(t *testing.T) (*exec.Cmd, int) {
	t.Helper()
	bin, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("sleep not available")
	}
	cmd := exec.Command(bin, "30")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start sleep: %v", err)
	}
	return cmd, cmd.Process.Pid
}

func killAndWait(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
	_, _ = cmd.Process.Wait()
}

func waitForPIDExit(pid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		alive, _ := processRunning(pid)
		if !alive {
			return true
		}
		time.Sleep(25 * time.Millisecond)
	}
	return false
}

// TestReapOrphanedServers_KillsLiveMatchingProcess proves the full reap
// flow: a PID file whose recorded StartedAt matches the subprocess's real
// start time triggers a kill, and the PID file is removed.
func TestReapOrphanedServers_KillsLiveMatchingProcess(t *testing.T) {
	cmd, pid := spawnSleepProcess(t)
	t.Cleanup(func() { killAndWait(cmd) })

	started, err := processStartTime(pid)
	if err != nil {
		t.Fatalf("read start time: %v", err)
	}

	p := paths.WithRoot(t.TempDir())
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	path := writePIDRecord(t, p.ServerPIDsDir(), "opencode-live.json", agent.ServerPIDInfo{
		PID:       pid,
		Agent:     "opencode",
		Bin:       "/bin/sleep",
		StartedAt: started,
	})

	reapOrphanedServers(p)

	if !waitForPIDExit(pid, 5*time.Second) {
		t.Errorf("expected pid %d to be terminated", pid)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("pid file should be removed after reap, got err=%v", err)
	}
}

// TestReapOrphanedServers_SkipsWhenDaemonAlive verifies that if the daemon
// PID file points at a running process, reaping is skipped entirely -
// protects a concurrently-running old daemon's legitimate servers.
func TestReapOrphanedServers_SkipsWhenDaemonAlive(t *testing.T) {
	p := paths.WithRoot(t.TempDir())
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}

	other, otherPID := spawnSleepProcess(t)
	t.Cleanup(func() { killAndWait(other) })
	startedAt, err := processStartTime(otherPID)
	if err != nil {
		t.Fatalf("processStartTime: %v", err)
	}

	writeDaemonPIDRecord(t, p.PIDFile(), daemonPIDFile{PID: otherPID, StartedAt: startedAt})

	path := writePIDRecord(t, p.ServerPIDsDir(), "opencode-999999.json", agent.ServerPIDInfo{
		PID:       999999,
		Agent:     "opencode",
		StartedAt: time.Now().UTC(),
	})

	reapOrphanedServers(p)

	if _, err := os.Stat(path); err != nil {
		t.Errorf("pid file should be untouched when a daemon is alive, got err=%v", err)
	}
}

// TestReapOrphanedServers_SkipsKillWhenStartTimeMismatched simulates PID
// reuse: the PID file's StartedAt doesn't match the live process's actual
// start time, so the reaper must NOT send signals - it just drops the
// stale file.
func TestReapOrphanedServers_SkipsKillWhenStartTimeMismatched(t *testing.T) {
	cmd, pid := spawnSleepProcess(t)
	t.Cleanup(func() { killAndWait(cmd) })

	p := paths.WithRoot(t.TempDir())
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	// Bogus StartedAt far in the past makes this look like a reused PID.
	path := writePIDRecord(t, p.ServerPIDsDir(), "opencode-reused.json", agent.ServerPIDInfo{
		PID:       pid,
		Agent:     "opencode",
		Bin:       "/bin/sleep",
		StartedAt: time.Now().UTC().Add(-24 * time.Hour),
	})

	reapOrphanedServers(p)

	// The process must still be alive - we didn't own it.
	alive, err := processRunning(pid)
	if err != nil {
		t.Fatalf("processRunning: %v", err)
	}
	if !alive {
		t.Error("reaper killed a process whose start time did not match the pid record")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("stale pid file should still be removed, got err=%v", err)
	}
}

func TestReapOrphanedServers_KeepsPIDFileWhenTerminateFails(t *testing.T) {
	cmd, pid := spawnSleepProcess(t)
	t.Cleanup(func() { killAndWait(cmd) })

	started, err := processStartTime(pid)
	if err != nil {
		t.Fatalf("read start time: %v", err)
	}

	p := paths.WithRoot(t.TempDir())
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	path := writePIDRecord(t, p.ServerPIDsDir(), "opencode-live.json", agent.ServerPIDInfo{
		PID:       pid,
		Agent:     "opencode",
		Bin:       "/bin/sleep",
		StartedAt: started,
	})

	old := terminateOrphanProcessGroupFunc
	terminateOrphanProcessGroupFunc = func(info agent.ServerPIDInfo) error {
		return errors.New("boom")
	}
	t.Cleanup(func() { terminateOrphanProcessGroupFunc = old })

	reapOrphanedServers(p)

	if _, err := os.Stat(path); err != nil {
		t.Errorf("pid file should be kept for retry after terminate failure, got err=%v", err)
	}
	if alive, err := processRunning(pid); err != nil {
		t.Fatalf("processRunning: %v", err)
	} else if !alive {
		t.Error("process should remain alive when terminate hook fails")
	}
}

func TestReapOrphanedServers_KeepsPIDFileWhenStartTimeCheckFails(t *testing.T) {
	cmd, pid := spawnSleepProcess(t)
	t.Cleanup(func() { killAndWait(cmd) })

	p := paths.WithRoot(t.TempDir())
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	path := writePIDRecord(t, p.ServerPIDsDir(), "opencode-live.json", agent.ServerPIDInfo{
		PID:       pid,
		Agent:     "opencode",
		Bin:       "/bin/sleep",
		StartedAt: time.Now().UTC(),
	})

	old := processStartTimeFunc
	processStartTimeFunc = func(gotPID int) (time.Time, error) {
		if gotPID != pid {
			t.Fatalf("unexpected pid %d", gotPID)
		}
		return time.Time{}, errors.New("boom")
	}
	t.Cleanup(func() { processStartTimeFunc = old })

	reapOrphanedServers(p)

	if _, err := os.Stat(path); err != nil {
		t.Errorf("pid file should be kept for retry after start time check failure, got err=%v", err)
	}
	if alive, err := processRunning(pid); err != nil {
		t.Fatalf("processRunning: %v", err)
	} else if !alive {
		t.Error("process should remain alive when start time check fails")
	}
}

func TestReapOrphanedServers_ReapsWizardOwnedRecordWhenWizardGone(t *testing.T) {
	cmd, pid := spawnSleepProcess(t)
	t.Cleanup(func() { killAndWait(cmd) })

	started, err := processStartTime(pid)
	if err != nil {
		t.Fatalf("read start time: %v", err)
	}

	p := paths.WithRoot(t.TempDir())
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	path := writePIDRecord(t, p.ServerPIDsDir(), "opencode-wizard-live.json", agent.ServerPIDInfo{
		PID:       pid,
		Owner:     agent.ServerPIDOwnerWizard,
		OwnerPID:  999999,
		Agent:     "opencode",
		Bin:       "/bin/sleep",
		StartedAt: started,
	})

	reapOrphanedServers(p)

	if !waitForPIDExit(pid, 5*time.Second) {
		t.Errorf("expected pid %d to be terminated", pid)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("pid file should be removed after reap, got err=%v", err)
	}
}

func TestReapOrphanedServers_KillsChildAfterLeaderExits(t *testing.T) {
	for _, mode := range []string{"live leader", "zombie leader", "identity changed before escalation"} {
		t.Run(mode, func(t *testing.T) {
			zombie := mode == "zombie leader"
			ready := filepath.Join(t.TempDir(), "child-pid")
			cmd := exec.Command(os.Args[0], "-test.run=^TestOrphanServerGroupHelper$")
			cmd.Env = append(os.Environ(), "NM_TEST_ORPHAN_GROUP=leader", "NM_TEST_ORPHAN_READY="+ready)
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			if !zombie {
				go func() { _ = cmd.Wait(); close(done) }()
			}
			t.Cleanup(func() {
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				if zombie {
					_ = cmd.Wait()
				} else {
					<-done
				}
			})
			child := 0
			deadline := time.Now().Add(10 * time.Second)
			for time.Now().Before(deadline) {
				if data, err := os.ReadFile(ready); err == nil {
					child, _ = strconv.Atoi(string(data))
					if child > 0 {
						break
					}
				}
				time.Sleep(10 * time.Millisecond)
			}
			if child == 0 {
				t.Fatal("server child did not become ready")
			}
			if group, err := syscall.Getpgid(child); err != nil || group != cmd.Process.Pid {
				t.Fatalf("child group=%d err=%v; want server group %d", group, err, cmd.Process.Pid)
			}
			started, err := processStartTime(cmd.Process.Pid)
			if err != nil {
				t.Fatal(err)
			}
			p := paths.WithRoot(t.TempDir())
			if err := p.EnsureDirs(); err != nil {
				t.Fatal(err)
			}
			path := writePIDRecord(t, p.ServerPIDsDir(), "opencode-child.json", agent.ServerPIDInfo{
				PID: cmd.Process.Pid, Agent: "opencode", StartedAt: started,
			})
			if zombie {
				if err := cmd.Process.Kill(); err != nil {
					t.Fatal(err)
				}
				deadline := time.Now().Add(5 * time.Second)
				for time.Now().Before(deadline) {
					state, err := processState(cmd.Process.Pid)
					if err == nil && strings.HasPrefix(state, "Z") {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
				if state, err := processState(cmd.Process.Pid); err != nil || !strings.HasPrefix(state, "Z") {
					t.Fatalf("leader must be an identifiable zombie: state=%q err=%v", state, err)
				}
			}
			if mode == "identity changed before escalation" {
				original := processStartTimeFunc
				t.Cleanup(func() { processStartTimeFunc = original })
				checks := 0
				processStartTimeFunc = func(pid int) (time.Time, error) {
					checks++
					if checks >= 3 {
						return started.Add(time.Hour), nil
					}
					return original(pid)
				}
			}
			reapOrphanedServers(p)
			if mode == "identity changed before escalation" {
				if alive, err := processRunning(child); err != nil || !alive {
					t.Fatalf("unverified group was signalled after identity changed: alive=%v err=%v", alive, err)
				}
				if _, err := os.Stat(path); err != nil {
					t.Fatalf("unresolved record was discarded: %v", err)
				}
				return
			}
			if !waitForPIDExit(child, 5*time.Second) {
				t.Fatalf("child %d survived startup reaping after its leader exited", child)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("successful group reaping left its PID record: %v", err)
			}
		})
	}
}

func TestOrphanServerGroupHelper(t *testing.T) {
	switch os.Getenv("NM_TEST_ORPHAN_GROUP") {
	case "leader":
		cmd := exec.Command(os.Args[0], "-test.run=^TestOrphanServerGroupHelper$")
		cmd.Env = append(os.Environ(), "NM_TEST_ORPHAN_GROUP=child")
		cmd.Dir = filepath.Dir(os.Getenv("NM_TEST_ORPHAN_READY"))
		if err := cmd.Run(); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	case "child":
		signal.Ignore(syscall.SIGTERM)
		if err := os.WriteFile(os.Getenv("NM_TEST_ORPHAN_READY"), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
			os.Exit(1)
		}
		time.Sleep(time.Minute)
		os.Exit(0)
	}
}
