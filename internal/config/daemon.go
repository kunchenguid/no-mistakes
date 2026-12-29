package config

import "fmt"

// Accepted daemon.service_manager values.
const (
	// DaemonServiceManagerAuto installs and uses the platform's per-user
	// service manager, falling back to a detached daemon when that fails.
	DaemonServiceManagerAuto = "auto"
	// DaemonServiceManagerNever always starts a detached daemon and never
	// installs a service. It is for environments whose service manager is not
	// their own, such as a distrobox container where `systemctl --user` reaches
	// the host.
	DaemonServiceManagerNever = "never"
)

// DaemonConfig is the resolved global-only daemon block.
type DaemonConfig struct {
	ServiceManager string
}

// DaemonConfigRaw is the on-disk daemon block. An unset or empty value keeps
// the default.
type DaemonConfigRaw struct {
	ServiceManager string `yaml:"service_manager"`
}

// resolveDaemonConfig rejects an unknown service_manager rather than falling
// back to auto: a mistyped opt-out would otherwise install the very service the
// operator asked not to have.
func resolveDaemonConfig(raw DaemonConfigRaw) (DaemonConfig, error) {
	switch raw.ServiceManager {
	case "", DaemonServiceManagerAuto:
		return DaemonConfig{ServiceManager: DaemonServiceManagerAuto}, nil
	case DaemonServiceManagerNever:
		return DaemonConfig{ServiceManager: DaemonServiceManagerNever}, nil
	default:
		return DaemonConfig{}, fmt.Errorf("daemon.service_manager must be %q or %q", DaemonServiceManagerAuto, DaemonServiceManagerNever)
	}
}
