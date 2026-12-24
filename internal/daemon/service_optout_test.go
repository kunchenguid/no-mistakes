package daemon

import (
	"errors"
	"os"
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
	p := paths.WithRoot(filepath.Join(t.TempDir(), "nm-home"))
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

// A unit from before the opt-out would start on the host at the next login and
// make Stop go through a service that does not own the detached daemon.
func TestStartServiceManagerNeverRetiresAnInstalledUnit(t *testing.T) {
	for name, systemctlErr := range map[string]error{
		"reachable manager":   nil,
		"unreachable manager": errors.New("Failed to connect to bus"),
	} {
		t.Run(name, func(t *testing.T) {
			p, commands := optOutFixture(t, "linux", optOutConfig)
			unit := systemdUserServicePath(p)
			if err := os.MkdirAll(filepath.Dir(unit), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(unit, []byte("[Unit]\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			record := serviceCommandRunner
			serviceCommandRunner = func(name string, args ...string) ([]byte, error) {
				_, _ = record(name, args...)
				return nil, systemctlErr
			}
			daemonHealthCheck = healthyAfterLaunch(p)

			if err := Start(p); err != nil {
				t.Fatalf("Start: %v", err)
			}
			want := []string{
				"systemctl --user stop " + systemdServiceName(p),
				"systemctl --user disable " + systemdServiceName(p),
			}
			if systemctlErr == nil {
				want = append(want, "systemctl --user daemon-reload")
			}
			if !slices.Equal(*commands, want) {
				t.Fatalf("commands = %v, want %v", *commands, want)
			}
			if managedServiceInstalled(p) {
				t.Fatal("unit file should be removed")
			}
		})
	}
}

// Stop must still reach a service installed before the opt-out was set.
func TestStopServiceManagerNeverStillStopsAnInstalledUnit(t *testing.T) {
	p, commands := optOutFixture(t, "linux", optOutConfig)
	unit := systemdUserServicePath(p)
	if err := os.MkdirAll(filepath.Dir(unit), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unit, []byte("[Unit]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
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
	if err := os.MkdirAll(filepath.Dir(unit), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unit, []byte("stale\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	daemonHealthCheck = func(*paths.Paths) (bool, error) { return true, nil }

	if err := Start(p); err == nil || !strings.Contains(err.Error(), "daemon restart") {
		t.Fatalf("Start error = %v, want it to point at daemon restart", err)
	}
	if err := os.Remove(unit); err != nil {
		t.Fatal(err)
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
