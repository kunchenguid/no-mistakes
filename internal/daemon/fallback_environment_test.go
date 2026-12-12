package daemon

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/paths"
)

type capturedLaunch struct {
	Dir string
	Env []string
}

// A caller of `daemon start` can be an agent host whose environment carries
// its own Git credential overrides, commit identity and session markers, run
// from a worktree the host removes when it is done.
var agentCallerEnv = map[string]string{
	"GIT_CONFIG_PARAMETERS":    "'credential.https://github.com.helper='",
	"GIT_ASKPASS":              "/agent-host/askpass",
	"GIT_AUTHOR_NAME":          "agent-host",
	"CLAUDECODE":               "1",
	"USER":                     "tester",
	"LOGNAME":                  "tester",
	"SHELL":                    "/bin/zsh",
	"TMPDIR":                   "/var/folders/tester/T/",
	"SSH_AUTH_SOCK":            "/private/tmp/ssh-agent.sock",
	"LANG":                     "en_US.UTF-8",
	"XDG_RUNTIME_DIR":          "/run/user/1000",
	"DBUS_SESSION_BUS_ADDRESS": "unix:path=/run/user/1000/bus",
	"NO_MISTAKES_TELEMETRY":    "0",
}

// Issue: a daemon started by the detached fallback ran in the caller's
// directory with the caller's whole environment, and the managed failure it
// replaced was not reported. The fallback must get what the service manager
// gives a managed daemon: the definition's HOME and PATH, the forwarded proxy
// and telemetry values, and the manager's own session variables.
func TestStartFallbackAfterManagedFailureRunsInRootWithManagedEnvironment(t *testing.T) {
	const callerProxy = "http://caller-proxy.invalid:3128"
	const definitionProxy = "http://definition-proxy.invalid:3128"
	tests := []struct {
		name             string
		goos             string
		managedError     string
		installError     string
		definitionProxy  bool
		wantSessionKeys  []string
		wantProxy        string
		wantFailureMatch string
	}{
		{
			name:             "launchd kickstart fails",
			goos:             "darwin",
			managedError:     `exit status 113: Could not find service "com.kunchenguid.no-mistakes.daemon" in domain for user gui: 501`,
			wantSessionKeys:  []string{"USER", "LOGNAME", "SHELL", "TMPDIR", "SSH_AUTH_SOCK"},
			wantProxy:        callerProxy,
			wantFailureMatch: "Could not find service",
		},
		{
			name:             "launchd proxy only in the installed definition",
			goos:             "darwin",
			managedError:     "exit status 113: Could not find service",
			definitionProxy:  true,
			wantSessionKeys:  []string{"USER", "LOGNAME", "SHELL", "TMPDIR", "SSH_AUTH_SOCK"},
			wantProxy:        definitionProxy,
			wantFailureMatch: "Could not find service",
		},
		{
			name:             "systemd start fails",
			goos:             "linux",
			managedError:     "Failed to connect to bus: No medium found",
			wantSessionKeys:  []string{"USER", "LOGNAME", "SHELL", "LANG", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"},
			wantProxy:        callerProxy,
			wantFailureMatch: "No medium found",
		},
		{
			name:             "systemd proxy only in the installed definition",
			goos:             "linux",
			managedError:     "Failed to connect to bus: No medium found",
			definitionProxy:  true,
			wantSessionKeys:  []string{"USER", "LOGNAME", "SHELL", "LANG", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"},
			wantProxy:        definitionProxy,
			wantFailureMatch: "No medium found",
		},
		{
			name:             "systemd unit install fails",
			goos:             "linux",
			installError:     "Failed to reload daemon: Access denied",
			wantSessionKeys:  []string{"USER", "LOGNAME", "SHELL", "LANG", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"},
			wantProxy:        callerProxy,
			wantFailureMatch: "install managed service: systemctl daemon-reload: Failed to reload daemon: Access denied",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := paths.WithRoot(filepath.Join(t.TempDir(), "nm-home"))
			if err := p.EnsureDirs(); err != nil {
				t.Fatal(err)
			}
			home := t.TempDir()
			capturePath := filepath.Join(t.TempDir(), "launch.json")

			cleanup := stubServiceRuntime(t)
			defer cleanup()
			runtimeGOOS = tt.goos
			serviceUserHomeDir = func() (string, error) { return home, nil }
			serviceCurrentUser = func() (*user.User, error) { return &user.User{Uid: "501"}, nil }
			const exe = "/opt/no-mistakes/bin/no-mistakes"
			serviceExecutablePath = func() (string, error) { return exe, nil }

			for _, key := range proxyEnvKeys {
				t.Setenv(key, "")
			}
			for key, value := range agentCallerEnv {
				t.Setenv(key, value)
			}
			if tt.definitionProxy {
				proxyEnv := [][2]string{{"https_proxy", definitionProxy}}
				var path, content string
				if tt.goos == "darwin" {
					path, content = launchAgentPath(p), renderLaunchAgentWithProxyEnv(exe, p, home, proxyEnv)
				} else {
					path, content = systemdUserServicePath(p), renderSystemdUnitWithProxyEnv(exe, p, home, proxyEnv)
				}
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				t.Setenv("https_proxy", callerProxy)
			}
			t.Setenv("NM_DAEMON_HELPER_PROCESS", "capture-env")
			t.Setenv("NM_CAPTURE_LAUNCH_FILE", capturePath)

			serviceCommandRunner = func(name string, args ...string) ([]byte, error) {
				command := name + " " + strings.Join(args, " ")
				switch {
				case tt.installError != "" && command == "systemctl --user daemon-reload":
					return []byte(tt.installError), fmt.Errorf("%s", tt.installError)
				case command == "launchctl kickstart -k gui/501/"+launchdServiceLabel(p),
					command == "systemctl --user start "+systemdServiceName(p):
					return []byte(tt.managedError), fmt.Errorf("%s", tt.managedError)
				case strings.HasPrefix(command, "launchctl bootout "):
					return []byte("Boot-out failed: 3: No such process"), fmt.Errorf("exit status 3: Boot-out failed: 3: No such process")
				default:
					return nil, nil
				}
			}
			daemonHealthCheck = func(*paths.Paths) (bool, error) {
				_, err := os.Stat(capturePath)
				return err == nil, nil
			}

			result, err := StartGuarded(p, nil)
			if err != nil {
				t.Fatalf("StartGuarded should fall back to a detached daemon: %v", err)
			}
			if result.ManagedFailure == nil || !strings.Contains(result.ManagedFailure.Error(), tt.wantFailureMatch) {
				t.Fatalf("ManagedFailure = %v, want the managed start error containing %q", result.ManagedFailure, tt.wantFailureMatch)
			}

			launch := readCapturedLaunch(t, capturePath)
			assertSameDir(t, launch.Dir, p.Root())

			want := map[string]string{
				"HOME":                  home,
				"PATH":                  managedServicePath(home),
				"NM_HOME":               p.Root(),
				"https_proxy":           tt.wantProxy,
				"NO_MISTAKES_TELEMETRY": "0",
			}
			for _, key := range tt.wantSessionKeys {
				want[key] = agentCallerEnv[key]
			}
			assertLaunchEnv(t, launch.Env, want)
		})
	}
}

// A detached start that is the only start (no service manager, or one
// bypassed as NM_TEST_START_DAEMON=1 does) keeps the caller's environment,
// which the e2e harness and demos depend on, but still runs in NM_HOME.
func TestStartWithoutServiceManagerKeepsCallerEnvironmentAndRunsInRoot(t *testing.T) {
	p := paths.WithRoot(filepath.Join(t.TempDir(), "nm-home"))
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	capturePath := filepath.Join(t.TempDir(), "launch.json")

	cleanup := stubServiceRuntime(t)
	defer cleanup()
	serviceManagerBypassed = func() bool { return true }
	t.Setenv("NM_TEST_CALLER_MARKER", "kept")
	t.Setenv("NM_DAEMON_HELPER_PROCESS", "capture-env")
	t.Setenv("NM_CAPTURE_LAUNCH_FILE", capturePath)
	daemonHealthCheck = func(*paths.Paths) (bool, error) {
		_, err := os.Stat(capturePath)
		return err == nil, nil
	}

	result, err := StartGuarded(p, nil)
	if err != nil {
		t.Fatalf("StartGuarded: %v", err)
	}
	if result.ManagedFailure != nil {
		t.Fatalf("ManagedFailure = %v, want nil when no service manager is used", result.ManagedFailure)
	}

	launch := readCapturedLaunch(t, capturePath)
	assertSameDir(t, launch.Dir, p.Root())
	if !slices.Contains(launch.Env, "NM_TEST_CALLER_MARKER=kept") {
		t.Fatalf("daemon environment lost the caller's variables: %v", launch.Env)
	}
}

func readCapturedLaunch(t *testing.T, path string) capturedLaunch {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read captured launch: %v", err)
	}
	var launch capturedLaunch
	if err := json.Unmarshal(data, &launch); err != nil {
		t.Fatalf("decode captured launch %q: %v", data, err)
	}
	return launch
}

func assertSameDir(t *testing.T, got, want string) {
	t.Helper()
	gotInfo, err := os.Stat(got)
	if err != nil {
		t.Fatalf("stat daemon working directory %q: %v", got, err)
	}
	wantInfo, err := os.Stat(want)
	if err != nil {
		t.Fatalf("stat %q: %v", want, err)
	}
	if !os.SameFile(gotInfo, wantInfo) {
		t.Fatalf("daemon working directory = %q, want NM_HOME %q", got, want)
	}
}

// assertLaunchEnv requires the daemon's environment to be exactly want,
// apart from the variables this test binary needs to run as the daemon.
func assertLaunchEnv(t *testing.T, env []string, want map[string]string) {
	t.Helper()
	got := make(map[string]string, len(env))
	for _, kv := range env {
		key, value, _ := strings.Cut(kv, "=")
		switch {
		case key == "NM_DAEMON_HELPER_PROCESS", key == "NM_CAPTURE_LAUNCH_FILE":
			continue
		// os/exec adds SYSTEMROOT to every Windows child environment.
		case runtime.GOOS == "windows" && strings.EqualFold(key, "SYSTEMROOT"):
			continue
		}
		got[key] = value
	}
	var extra, missing []string
	for key := range got {
		if _, ok := want[key]; !ok {
			extra = append(extra, key)
		}
	}
	for key, value := range want {
		if got[key] != value {
			missing = append(missing, fmt.Sprintf("%s=%q (got %q)", key, value, got[key]))
		}
	}
	sort.Strings(extra)
	sort.Strings(missing)
	if len(extra) > 0 || len(missing) > 0 {
		t.Fatalf("daemon environment differs from the managed environment:\n  not expected: %v\n  wrong or missing: %v", extra, missing)
	}
}

// A Linux host where `systemctl --user` cannot reach a user manager (a
// container, WSL without systemd, a CI job without a user session) counts as
// having no service manager. The checks are what systemctl itself needs.
func TestSystemdUserManagerReachable(t *testing.T) {
	tests := []struct {
		name         string
		systemctl    bool
		booted       bool
		runtimeDir   []string
		busAddress   string
		noRuntimeDir bool
		want         bool
	}{
		{name: "no systemctl binary", booted: true, runtimeDir: []string{"systemd/private"}, want: false},
		{name: "systemd is not the init system", systemctl: true, runtimeDir: []string{"systemd/private"}, want: false},
		{name: "no runtime dir and no session bus", systemctl: true, booted: true, noRuntimeDir: true, want: false},
		{name: "runtime dir without a user manager", systemctl: true, booted: true, runtimeDir: []string{}, want: false},
		{name: "user manager private socket", systemctl: true, booted: true, runtimeDir: []string{"systemd/private"}, want: true},
		{name: "user bus socket", systemctl: true, booted: true, runtimeDir: []string{"bus"}, want: true},
		{name: "session bus address", systemctl: true, booted: true, noRuntimeDir: true, busAddress: "unix:path=/run/user/1000/bus", want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			oldLookPath, oldMarker := systemdLookPath, systemdBootedMarker
			t.Cleanup(func() { systemdLookPath, systemdBootedMarker = oldLookPath, oldMarker })
			systemdLookPath = func(file string) (string, error) {
				if tt.systemctl && file == "systemctl" {
					return "/usr/bin/systemctl", nil
				}
				return "", exec.ErrNotFound
			}
			systemdBootedMarker = filepath.Join(t.TempDir(), "run", "systemd", "system")
			if tt.booted {
				if err := os.MkdirAll(systemdBootedMarker, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("DBUS_SESSION_BUS_ADDRESS", tt.busAddress)
			if tt.noRuntimeDir {
				t.Setenv("XDG_RUNTIME_DIR", "")
			} else {
				runtimeDir := t.TempDir()
				for _, name := range tt.runtimeDir {
					path := filepath.Join(runtimeDir, filepath.FromSlash(name))
					if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, nil, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
			}

			if got := defaultSystemdUserManagerReachable(); got != tt.want {
				t.Fatalf("defaultSystemdUserManagerReachable() = %v, want %v", got, tt.want)
			}
		})
	}
}

// On a Linux host without a systemd user manager the detached daemon is the
// primary start. It keeps the caller's environment, reports no managed
// failure, installs no unit, and still runs in NM_HOME. The systemctl errors
// are what such a host prints if the install is tried anyway.
func TestStartOnLinuxWithoutSystemdUserManagerIsThePrimaryDetachedStart(t *testing.T) {
	tests := []struct {
		name           string
		systemctl      bool
		systemctlError string
	}{
		{
			name:           "systemctl missing",
			systemctlError: `exec: "systemctl": executable file not found in $PATH`,
		},
		{
			name:           "user bus unreachable",
			systemctl:      true,
			systemctlError: "exit status 1: Failed to connect to bus: No such file or directory",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := paths.WithRoot(filepath.Join(t.TempDir(), "nm-home"))
			if err := p.EnsureDirs(); err != nil {
				t.Fatal(err)
			}
			home := t.TempDir()
			capturePath := filepath.Join(t.TempDir(), "launch.json")

			cleanup := stubServiceRuntime(t)
			defer cleanup()
			stubLinuxHostWithoutUserManager(t, tt.systemctl)
			serviceUserHomeDir = func() (string, error) { return home, nil }
			serviceExecutablePath = func() (string, error) { return "/opt/no-mistakes/bin/no-mistakes", nil }
			var commands []string
			serviceCommandRunner = func(name string, args ...string) ([]byte, error) {
				commands = append(commands, name+" "+strings.Join(args, " "))
				if name == "systemctl" {
					return []byte(tt.systemctlError), fmt.Errorf("%s", tt.systemctlError)
				}
				return nil, nil
			}
			t.Setenv("GIT_CONFIG_PARAMETERS", agentCallerEnv["GIT_CONFIG_PARAMETERS"])
			t.Setenv("NM_DAEMON_HELPER_PROCESS", "capture-env")
			t.Setenv("NM_CAPTURE_LAUNCH_FILE", capturePath)
			daemonHealthCheck = func(*paths.Paths) (bool, error) {
				_, err := os.Stat(capturePath)
				return err == nil, nil
			}

			result, err := StartGuarded(p, nil)
			if err != nil {
				t.Fatalf("StartGuarded: %v", err)
			}
			if result.ManagedFailure != nil {
				t.Fatalf("ManagedFailure = %v, want nil on a host without a systemd user manager", result.ManagedFailure)
			}
			for _, command := range commands {
				if strings.HasPrefix(command, "systemctl ") {
					t.Fatalf("ran %q on a host without a systemd user manager; all commands: %v", command, commands)
				}
			}
			if _, err := os.Stat(systemdUserServicePath(p)); !os.IsNotExist(err) {
				t.Fatalf("systemd unit written on a host without a user manager, stat err = %v", err)
			}

			launch := readCapturedLaunch(t, capturePath)
			assertSameDir(t, launch.Dir, p.Root())
			if want := "GIT_CONFIG_PARAMETERS=" + agentCallerEnv["GIT_CONFIG_PARAMETERS"]; !slices.Contains(launch.Env, want) {
				t.Fatalf("daemon environment lost the caller's variables, want %q in %v", want, launch.Env)
			}
		})
	}
}

// A Linux host without a user manager keeps the unit file an older version
// wrote before its daemon-reload failed. With a daemon running, a drift of
// that unit is not a managed refresh: `daemon start` reports the running
// daemon without the active-run guard, systemctl or a rewrite.
func TestStartWithRunningDaemonLeavesAStaleUnitAloneWithoutSystemdUserManager(t *testing.T) {
	p := paths.WithRoot(filepath.Join(t.TempDir(), "nm-home"))
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()

	cleanup := stubServiceRuntime(t)
	defer cleanup()
	stubLinuxHostWithoutUserManager(t, true)
	serviceUserHomeDir = func() (string, error) { return home, nil }
	serviceExecutablePath = func() (string, error) { return "/opt/no-mistakes/bin/no-mistakes", nil }
	unitPath := systemdUserServicePath(p)
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		t.Fatal(err)
	}
	const stale = "[Service]\nExecStart=/old/no-mistakes daemon run\n"
	if err := os.WriteFile(unitPath, []byte(stale), 0o644); err != nil {
		t.Fatal(err)
	}
	var commands []string
	serviceCommandRunner = func(name string, args ...string) ([]byte, error) {
		commands = append(commands, name+" "+strings.Join(args, " "))
		if name == "systemctl" {
			const msg = "exit status 1: Failed to connect to bus: No such file or directory"
			return []byte(msg), fmt.Errorf("%s", msg)
		}
		return nil, nil
	}
	daemonHealthCheck = func(*paths.Paths) (bool, error) { return true, nil }
	guardCalls := 0

	_, err := StartGuarded(p, func() error {
		guardCalls++
		return nil
	})
	if err == nil || err.Error() != "daemon already running" {
		t.Fatalf("StartGuarded error = %v, want daemon already running", err)
	}
	if guardCalls != 0 {
		t.Fatalf("ran the active-run guard %d times for a unit no service manager can load", guardCalls)
	}
	if len(commands) != 0 {
		t.Fatalf("ran service commands on a host without a systemd user manager: %v", commands)
	}
	data, readErr := os.ReadFile(unitPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(data) != stale {
		t.Fatalf("unit file = %q, want the stale unit left as it was", data)
	}
}

// stubLinuxHostWithoutUserManager makes the real reachability check see a
// Linux host booted with systemd where `systemctl --user` reaches no user
// manager: no session bus address and an empty runtime dir, with or without
// the systemctl binary. Call it after stubServiceRuntime, whose cleanup
// restores runtimeGOOS and systemdUserManagerReachable.
func stubLinuxHostWithoutUserManager(t *testing.T, systemctl bool) {
	t.Helper()
	oldLookPath, oldMarker := systemdLookPath, systemdBootedMarker
	t.Cleanup(func() { systemdLookPath, systemdBootedMarker = oldLookPath, oldMarker })
	runtimeGOOS = "linux"
	systemdUserManagerReachable = defaultSystemdUserManagerReachable
	systemdLookPath = func(file string) (string, error) {
		if systemctl && file == "systemctl" {
			return "/usr/bin/systemctl", nil
		}
		return "", exec.ErrNotFound
	}
	systemdBootedMarker = filepath.Join(t.TempDir(), "run", "systemd", "system")
	if err := os.MkdirAll(systemdBootedMarker, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
}
