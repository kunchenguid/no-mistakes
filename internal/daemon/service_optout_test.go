package daemon

import (
	"bytes"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/paths"
)

// optOutFixture stubs the service runtime for goos with the given global config
// and records every service-manager command. The detached child is the test
// binary itself, parked by NM_DAEMON_HELPER_PROCESS.
func optOutFixture(t *testing.T, goos, configYAML string) (*paths.Paths, *[]string) {
	t.Helper()
	// t.TempDir embeds the test name, which overflows the macOS socket path limit.
	root, err := os.MkdirTemp("", "dtest")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	p := paths.WithRoot(root)
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.ConfigFile(), []byte(configYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stubServiceRuntime(t))
	oldList := daemonListDaemonProcesses
	t.Cleanup(func() { daemonListDaemonProcesses = oldList })
	daemonListDaemonProcesses = func() ([]daemonProcessInfo, error) { return nil, nil }
	t.Setenv("NM_DAEMON_HELPER_PROCESS", "1")
	runtimeGOOS = goos
	home := t.TempDir()
	serviceUserHomeDir = func() (string, error) { return home, nil }
	serviceExecutablePath = func() (string, error) { return "/usr/local/bin/no-mistakes", nil }

	commands := &[]string{}
	serviceCommandRunner = func(name string, args ...string) ([]byte, error) {
		*commands = append(*commands, name+" "+strings.Join(args, " "))
		if name == "schtasks" && args[0] == "/Query" {
			return nil, errors.New("task not found")
		}
		return nil, nil
	}
	return p, commands
}

// healthyAfterLaunch reports the daemon down until the detached launch opened
// its bootstrap log, so success proves the detached path ran.
func healthyAfterLaunch(p *paths.Paths) func(*paths.Paths) (bool, error) {
	return func(*paths.Paths) (bool, error) {
		_, err := os.Stat(p.DaemonBootstrapLog())
		return err == nil, nil
	}
}

const optOutConfig = "daemon:\n  service_manager: never\n"

func TestStartServiceManagerNeverStartsDetachedAndInstallsNothing(t *testing.T) {
	for _, goos := range []string{"linux", "darwin", "windows"} {
		t.Run(goos, func(t *testing.T) {
			p, commands := optOutFixture(t, goos, optOutConfig)
			daemonHealthCheck = healthyAfterLaunch(p)

			if err := EnsureDaemon(p); err != nil {
				t.Fatalf("EnsureDaemon: %v", err)
			}
			for _, command := range *commands {
				if !strings.HasPrefix(command, "schtasks /Query ") {
					t.Errorf("unexpected service-manager command %q", command)
				}
			}
			for _, path := range []string{systemdUserServicePath(p), launchAgentPath(p)} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Errorf("service definition %s exists (stat err %v)", path, err)
				}
			}
		})
	}
}

func writeServiceDefinition(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A definition from before the opt-out would start on the host at the next
// login, so it is removed, but only once its service was stopped: systemd and
// launchd keep restarting a loaded service whose file is gone.
func TestStartServiceManagerNeverRetiresAnInstalledService(t *testing.T) {
	scopedUnit := func(p *paths.Paths) string { return systemdUserServicePath(p) }
	scopedPlist := func(p *paths.Paths) string { return launchAgentPath(p) }
	legacyUnit := func(*paths.Paths) string { return legacySystemdUserServicePath() }
	legacyPlist := func(*paths.Paths) string { return legacyLaunchAgentPath() }
	for _, tc := range []struct {
		name, goos string
		definition func(*paths.Paths) string
		failing    string
		failure    string
		wantVerbs  []string
		wantKept   bool
	}{
		{name: "systemd", goos: "linux", definition: scopedUnit, wantVerbs: []string{"stop", "disable", "daemon-reload"}},
		{name: "systemd unreachable", goos: "linux", definition: scopedUnit, failing: "systemctl", failure: "Failed to connect to bus", wantVerbs: []string{"stop"}, wantKept: true},
		{name: "systemd disable fails", goos: "linux", definition: scopedUnit, failing: "systemctl --user disable", failure: "access denied", wantVerbs: []string{"stop", "disable"}, wantKept: true},
		{name: "launchd", goos: "darwin", definition: scopedPlist, wantVerbs: []string{"bootout"}},
		{name: "launchd not loaded", goos: "darwin", definition: scopedPlist, failing: "launchctl bootout", failure: "exit status 3: No such process", wantVerbs: []string{"bootout"}},
		{name: "launchd bootout fails", goos: "darwin", definition: scopedPlist, failing: "launchctl bootout", failure: "exit status 5: Input/output error", wantVerbs: []string{"bootout"}, wantKept: true},
		{name: "legacy systemd", goos: "linux", definition: legacyUnit, wantVerbs: []string{"stop", "disable"}},
		{name: "legacy systemd unreachable", goos: "linux", definition: legacyUnit, failing: "systemctl", failure: "Failed to connect to bus", wantVerbs: []string{"stop", "disable"}, wantKept: true},
		{name: "legacy launchd bootout fails", goos: "darwin", definition: legacyPlist, failing: "launchctl bootout", failure: "exit status 5: Input/output error", wantVerbs: []string{"bootout"}, wantKept: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, commands := optOutFixture(t, tc.goos, optOutConfig)
			serviceCurrentUser = func() (*user.User, error) { return &user.User{Uid: "501"}, nil }
			var warnings bytes.Buffer
			oldWarnings := serviceWarningOutput
			t.Cleanup(func() { serviceWarningOutput = oldWarnings })
			serviceWarningOutput = &warnings
			definition := tc.definition(p)
			writeServiceDefinition(t, definition, "WorkingDirectory="+systemdEscapeArg(p.Root())+"\n")
			record := serviceCommandRunner
			serviceCommandRunner = func(name string, args ...string) ([]byte, error) {
				_, _ = record(name, args...)
				if tc.failing != "" && strings.HasPrefix(name+" "+strings.Join(args, " "), tc.failing) {
					return nil, errors.New(tc.failure)
				}
				return nil, nil
			}
			daemonHealthCheck = healthyAfterLaunch(p)

			if err := Start(p); err != nil {
				t.Fatalf("Start: %v", err)
			}
			var verbs []string
			for _, command := range *commands {
				verbs = append(verbs, strings.Fields(strings.Replace(command, " --user", "", 1))[1])
			}
			if !slices.Equal(verbs, tc.wantVerbs) {
				t.Errorf("commands = %v, want verbs %v", *commands, tc.wantVerbs)
			}
			_, statErr := os.Stat(definition)
			if kept := statErr == nil; kept != tc.wantKept {
				t.Errorf("definition kept = %v, want %v", kept, tc.wantKept)
			}
			warned := strings.Contains(warnings.String(), definition) && strings.Contains(warnings.String(), "by hand") && strings.Contains(warnings.String(), "on the host")
			if warned != tc.wantKept || (!tc.wantKept && warnings.Len() != 0) {
				t.Errorf("warning = %q, want one only when the definition is kept (%v)", warnings.String(), tc.wantKept)
			}
		})
	}
}

func TestStartServiceManagerNeverNamesAKeptScheduledTask(t *testing.T) {
	p, commands := optOutFixture(t, "windows", optOutConfig)
	var warnings bytes.Buffer
	oldWarnings := serviceWarningOutput
	t.Cleanup(func() { serviceWarningOutput = oldWarnings })
	serviceWarningOutput = &warnings
	record := serviceCommandRunner
	serviceCommandRunner = func(name string, args ...string) ([]byte, error) {
		_, _ = record(name, args...)
		if args[0] == "/End" {
			return nil, errors.New("access denied")
		}
		return nil, nil
	}
	daemonHealthCheck = healthyAfterLaunch(p)

	if err := Start(p); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !strings.Contains(warnings.String(), windowsTaskName(p)) {
		t.Errorf("warning = %q, want it to name task %s", warnings.String(), windowsTaskName(p))
	}
	for _, command := range *commands {
		if strings.HasPrefix(command, "schtasks /Delete ") {
			t.Errorf("task deleted after a failed stop: %q", command)
		}
	}
}

// The service of a kept definition can be stopped while a detached daemon, not
// owned by it, serves the root. Stop has to end that daemon as well, whatever the
// config says by then. The daemon runs in this process, so only a graceful
// shutdown can end it: Stop refuses to kill its own PID.
func TestStopShutsDownADetachedDaemonBesideAnInstalledUnit(t *testing.T) {
	for name, configYAML := range map[string]string{
		"never":       optOutConfig,
		"auto":        "daemon:\n  service_manager: auto\n",
		"unparseable": "daemon: [invalid\n",
	} {
		t.Run(name, func(t *testing.T) {
			p, _ := startTestDaemon(t)
			t.Cleanup(stubServiceRuntime(t))
			runtimeGOOS = "linux"
			home := t.TempDir()
			serviceUserHomeDir = func() (string, error) { return home, nil }
			serviceCommandRunner = func(string, ...string) ([]byte, error) { return nil, nil }
			if err := os.WriteFile(p.ConfigFile(), []byte(configYAML), 0o644); err != nil {
				t.Fatal(err)
			}
			writeServiceDefinition(t, systemdUserServicePath(p), "[Unit]\n")

			if err := Stop(p); err != nil {
				t.Fatalf("Stop: %v", err)
			}
			if alive, err := IsRunning(p); err != nil || alive {
				t.Fatalf("daemon running = %v, %v after Stop", alive, err)
			}
		})
	}
}

// Stop must still reach a service installed before the opt-out was set.
func TestStopServiceManagerNeverStillStopsAnInstalledUnit(t *testing.T) {
	p, commands := optOutFixture(t, "linux", optOutConfig)
	unit := systemdUserServicePath(p)
	writeServiceDefinition(t, unit, "[Unit]\n")
	daemonHealthCheck = func(*paths.Paths) (bool, error) { return false, nil }

	if err := Stop(p); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if want := []string{"systemctl --user stop " + systemdServiceName(p)}; !slices.Equal(*commands, want) {
		t.Fatalf("commands = %v, want %v", *commands, want)
	}
}

func TestStartServiceManagerNeverDoesNotRefreshAServiceUnderARunningDaemon(t *testing.T) {
	p, commands := optOutFixture(t, "linux", optOutConfig)
	unit := systemdUserServicePath(p)
	daemonHealthCheck = func(*paths.Paths) (bool, error) { return true, nil }

	for _, definition := range []string{unit, legacySystemdUserServicePath()} {
		writeServiceDefinition(t, definition, "WorkingDirectory="+systemdEscapeArg(p.Root())+"\n")
		err := Start(p)
		if err == nil {
			t.Fatal("Start succeeded, want already running")
		}
		for _, want := range []string{definition, "daemon restart", "on the host", "by hand"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("Start error = %v, want it to mention %q", err, want)
			}
		}
		if err := os.Remove(definition); err != nil {
			t.Fatal(err)
		}
	}
	if err := Start(p); err == nil || err.Error() != "daemon already running" {
		t.Fatalf("Start error = %v, want plain already running once no service is installed", err)
	}
	if len(*commands) != 0 {
		t.Fatalf("unexpected service-manager commands %v", *commands)
	}
}

// An unreadable config may hide the opt-out, so it must not install a service.
func TestStartRefusesUnreadableConfigBeforeInstallingAService(t *testing.T) {
	p, commands := optOutFixture(t, "linux", "daemon:\n  service_manager: nevr\n")
	daemonHealthCheck = func(*paths.Paths) (bool, error) { return false, nil }

	if err := Start(p); err == nil || !strings.Contains(err.Error(), "daemon.service_manager") {
		t.Fatalf("Start error = %v, want the config error", err)
	}
	if len(*commands) != 0 || managedServiceInstalled(p) {
		t.Fatalf("service touched despite unreadable config: %v", *commands)
	}
}
