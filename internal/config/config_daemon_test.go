package config

import (
	"strings"
	"testing"
)

func TestDaemonServiceManager(t *testing.T) {
	for name, tc := range map[string]struct{ yaml, want string }{
		"absent":      {"{}\n", DaemonServiceManagerAuto},
		"empty block": {"daemon:\n", DaemonServiceManagerAuto},
		"auto":        {"daemon:\n  service_manager: auto\n", DaemonServiceManagerAuto},
		"never":       {"daemon:\n  service_manager: never\n", DaemonServiceManagerNever},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := LoadGlobalFromBytes([]byte(tc.yaml))
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Daemon.ServiceManager != tc.want {
				t.Fatalf("daemon.service_manager = %q, want %q", cfg.Daemon.ServiceManager, tc.want)
			}
		})
	}
}

// A mistyped opt-out must fail the config, not silently install the service.
func TestDaemonServiceManagerRejectsUnknownValue(t *testing.T) {
	for _, value := range []string{"off", "false", "Never", "nevr"} {
		_, err := LoadGlobalFromBytes([]byte("daemon:\n  service_manager: " + value + "\n"))
		if err == nil || !strings.Contains(err.Error(), "daemon.service_manager") {
			t.Fatalf("service_manager %q: error = %v, want it to name daemon.service_manager", value, err)
		}
	}
}
