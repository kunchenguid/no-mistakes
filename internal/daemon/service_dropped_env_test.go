package daemon

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/paths"
)

func TestSystemdUnitOperatorEnvKeys(t *testing.T) {
	p := paths.WithRoot(filepath.Join(t.TempDir(), "nm-home"))
	proxyEnv := [][2]string{{"HTTPS_PROXY", "http://user:pass@127.0.0.1:7897"}, {"NO_MISTAKES_TELEMETRY", "0"}}
	generated := renderSystemdUnitWithProxyEnv("/usr/local/bin/no-mistakes", p, "/home/u", proxyEnv)

	if keys := systemdUnitOperatorEnvKeys([]byte(generated)); len(keys) != 0 {
		t.Fatalf("a generated unit has no operator variables, got %v", keys)
	}
	if keys := systemdUnitOperatorEnvKeys(nil); keys != nil {
		t.Fatalf("no unit has no operator variables, got %v", keys)
	}

	edited := strings.Replace(generated, "Restart=always", strings.Join([]string{
		"Environment=FOO=secret-value",
		`Environment="BAZ=qux quux" "QUX=1" HOME=/other`,
		"Environment='SINGLE=x y'",
		"Environment=FOO=again",
		"Environment=",
		"Environment=  SPACED=1   TAB=2",
		"Restart=always",
	}, "\n"), 1)
	got := systemdUnitOperatorEnvKeys([]byte(edited))
	want := []string{"FOO", "BAZ", "QUX", "SINGLE", "SPACED", "TAB"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("operator keys = %v, want %v", got, want)
	}

	// A malformed, unterminated quote must not panic or loop.
	_ = systemdUnitOperatorEnvKeys([]byte("Environment=\"A=1 B=2\nEnvironment='X=\n"))
}

func TestLaunchAgentOperatorEnvKeys(t *testing.T) {
	p := paths.WithRoot(filepath.Join(t.TempDir(), "nm-home"))
	proxyEnv := [][2]string{{"HTTPS_PROXY", "http://user:pass@127.0.0.1:7897"}, {"NO_MISTAKES_TELEMETRY", "0"}}
	generated := renderLaunchAgentWithProxyEnv("/usr/local/bin/no-mistakes", p, "/Users/u", proxyEnv)

	if keys := launchAgentOperatorEnvKeys([]byte(generated)); len(keys) != 0 {
		t.Fatalf("a generated plist has no operator variables, got %v", keys)
	}
	if got := launchAgentProxyEnv([]byte(generated)); !reflect.DeepEqual(got, proxyEnv) {
		t.Fatalf("proxy env = %v, want %v", got, proxyEnv)
	}

	edited := strings.Replace(generated, "    <key>HOME</key>", "    <key>FOO</key>\n    <string>secret &amp; value</string>\n    <key>BAR</key>\n    <string>2</string>\n    <key>FOO</key>\n    <string>3</string>\n    <key>HOME</key>", 1)
	if got, want := launchAgentOperatorEnvKeys([]byte(edited)), []string{"FOO", "BAR"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("operator keys = %v, want %v", got, want)
	}
	if got := launchAgentProxyEnv([]byte(edited)); !reflect.DeepEqual(got, proxyEnv) {
		t.Fatalf("operator variables must not change the inherited proxy env, got %v", got)
	}
}

func TestInstallSystemdUserServiceWarnsAboutDroppedOperatorEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the systemd unit is only generated on Linux")
	}
	p := paths.WithRoot(filepath.Join(t.TempDir(), "nm-home"))
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()

	cleanup := stubServiceRuntime(t)
	defer cleanup()
	runtimeGOOS = "linux"
	serviceUserHomeDir = func() (string, error) { return home, nil }
	serviceCommandRunner = func(string, ...string) ([]byte, error) { return nil, nil }
	var warnings bytes.Buffer
	oldWarnings := serviceWarningOutput
	t.Cleanup(func() { serviceWarningOutput = oldWarnings })
	serviceWarningOutput = &warnings

	unitPath := filepath.Join(home, ".config", "systemd", "user", systemdServiceName(p))
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, key := range proxyEnvKeys {
		t.Setenv(key, "")
	}
	edited := strings.Replace(renderSystemdUnit("/old/no-mistakes", p, home), "Restart=always", "Environment=FOO=secret-value\nEnvironment=\"BAR=1\"\nRestart=always", 1)
	if err := os.WriteFile(unitPath, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := installSystemdUserService(p, "/usr/local/bin/no-mistakes"); err != nil {
		t.Fatal(err)
	}
	out := warnings.String()
	if !strings.Contains(out, "warning:") || !strings.Contains(out, unitPath) || !strings.Contains(out, "FOO, BAR") {
		t.Fatalf("expected a warning naming the file and the dropped variables, got %q", out)
	}
	if strings.Contains(out, "secret-value") {
		t.Fatalf("the warning must not print variable values, got %q", out)
	}
	data, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "FOO=") {
		t.Fatalf("the rewritten unit should not carry the operator variable:\n%s", data)
	}

	// The rewritten unit has nothing left to drop, so the next install is quiet.
	warnings.Reset()
	if err := installSystemdUserService(p, "/usr/local/bin/no-mistakes"); err != nil {
		t.Fatal(err)
	}
	if warnings.Len() != 0 {
		t.Fatalf("a second install should not warn, got %q", warnings.String())
	}
}

func TestInstallSystemdUserServiceStaysQuietForAnUneditedUnit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the systemd unit is only generated on Linux")
	}
	p := paths.WithRoot(filepath.Join(t.TempDir(), "nm-home"))
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()

	cleanup := stubServiceRuntime(t)
	defer cleanup()
	runtimeGOOS = "linux"
	serviceUserHomeDir = func() (string, error) { return home, nil }
	serviceCommandRunner = func(string, ...string) ([]byte, error) { return nil, nil }
	var warnings bytes.Buffer
	oldWarnings := serviceWarningOutput
	t.Cleanup(func() { serviceWarningOutput = oldWarnings })
	serviceWarningOutput = &warnings

	for _, key := range proxyEnvKeys {
		t.Setenv(key, "")
	}
	t.Setenv("HTTPS_PROXY", "http://user:pass@127.0.0.1:7897")
	unitPath := filepath.Join(home, ".config", "systemd", "user", systemdServiceName(p))
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		t.Fatal(err)
	}
	// First install: no unit exists. Second install: the unit carries the
	// forwarded proxy, which regeneration keeps, so neither run warns.
	for i := 0; i < 2; i++ {
		if err := installSystemdUserService(p, "/usr/local/bin/no-mistakes"); err != nil {
			t.Fatal(err)
		}
	}
	if warnings.Len() != 0 {
		t.Fatalf("an unedited unit should not warn, got %q", warnings.String())
	}
}

func TestInstallLaunchAgentWarnsAboutDroppedOperatorEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the launchd plist is only generated on macOS")
	}
	p := paths.WithRoot(filepath.Join(t.TempDir(), "nm-home"))
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()

	cleanup := stubServiceRuntime(t)
	defer cleanup()
	runtimeGOOS = "darwin"
	serviceUserHomeDir = func() (string, error) { return home, nil }
	serviceCommandRunner = func(string, ...string) ([]byte, error) { return nil, nil }
	var warnings bytes.Buffer
	oldWarnings := serviceWarningOutput
	t.Cleanup(func() { serviceWarningOutput = oldWarnings })
	serviceWarningOutput = &warnings

	for _, key := range proxyEnvKeys {
		t.Setenv(key, "")
	}
	plistPath := launchAgentPath(p)
	if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(renderLaunchAgent("/old/no-mistakes", p, home), "    <key>HOME</key>", "    <key>FOO</key>\n    <string>secret-value</string>\n    <key>HOME</key>", 1)
	if err := os.WriteFile(plistPath, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := installLaunchAgent(p, "/usr/local/bin/no-mistakes"); err != nil {
		t.Fatal(err)
	}
	out := warnings.String()
	if !strings.Contains(out, "warning:") || !strings.Contains(out, plistPath) || !strings.Contains(out, "FOO") {
		t.Fatalf("expected a warning naming the file and the dropped variable, got %q", out)
	}
	if strings.Contains(out, "secret-value") {
		t.Fatalf("the warning must not print variable values, got %q", out)
	}
}
