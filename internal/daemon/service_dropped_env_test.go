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

func TestSystemdUnitOperatorEnvKeys_WordRulesAndProxyParity(t *testing.T) {
	tests := []struct {
		name      string
		unit      string
		wantKeys  []string
		wantProxy [][2]string
		forbidden []string
	}{
		{
			name:      "escaped space in unquoted value",
			unit:      `Environment=API_KEY=my\ secret`,
			wantKeys:  []string{"API_KEY"},
			forbidden: []string{"secret", "my"},
		},
		{
			name:      "escaped space with equals in value",
			unit:      `Environment=API_KEY=my\ part2=part3`,
			wantKeys:  []string{"API_KEY"},
			forbidden: []string{"part2", "part3", "my"},
		},
		{
			name:      "mid-word double quotes",
			unit:      `Environment=API_KEY="my secret"`,
			wantKeys:  []string{"API_KEY"},
			forbidden: []string{"secret", "secret\"", "my"},
		},
		{
			name:      "mid-word double quotes with equals in value",
			unit:      `Environment=API_KEY="my part2=part3"`,
			wantKeys:  []string{"API_KEY"},
			forbidden: []string{"part2", "part3", "my"},
		},
		{
			name:      "mid-word single quotes and literal backslash",
			unit:      `Environment=API_KEY='my\ 'secret`,
			wantKeys:  []string{"API_KEY"},
			forbidden: []string{"secret", "my", `my\`},
		},
		{
			name:      "escaped quote and escaped backslash in double quotes",
			unit:      `Environment=FIRST="a\"b" SECOND="c\\" THIRD=1`,
			wantKeys:  []string{"FIRST", "SECOND", "THIRD"},
			forbidden: []string{"b", "c"},
		},
		{
			name:      "bare non-assignment token",
			unit:      "Environment=FOO\nEnvironment=\"BAR\"\nEnvironment=REAL=1",
			wantKeys:  []string{"REAL"},
			forbidden: []string{"FOO", "BAR"},
		},
		{
			name:      "invalid variable names rejected",
			unit:      "Environment=1BAD=secret =secret FOO-BAR=secret \"my key\"=secret VALID_2=ok",
			wantKeys:  []string{"VALID_2"},
			forbidden: []string{"1BAD", "FOO-BAR", "my key", "secret"},
		},
		{
			name:      "backslash continuation line",
			unit:      "Environment=\"FOO=1\" \\\n\"BAR=2\"",
			wantKeys:  []string{"FOO", "BAR"},
			forbidden: []string{`\`},
		},
		{
			name:      "continuation skips comment lines",
			unit:      "Environment=\"FOO=1\" \\\n# FAKE=1\n; ALSO_FAKE=2\n\"BAR=2\"",
			wantKeys:  []string{"FOO", "BAR"},
			forbidden: []string{"FAKE", "ALSO_FAKE", `\`},
		},
		{
			name:      "even trailing backslashes do not continue",
			unit:      "Environment=FOO=val\\\\\nEnvironment=BAR=1",
			wantKeys:  []string{"FOO", "BAR"},
			forbidden: []string{"val"},
		},
		{
			name:      "CRLF continuation line",
			unit:      "Environment=\"FOO=1\" \\\r\n\"BAR=2\"\r\n",
			wantKeys:  []string{"FOO", "BAR"},
			forbidden: []string{`\`},
		},
		{
			name:      "continuation ending at EOF",
			unit:      "Environment=FOO=1 \\\n",
			wantKeys:  []string{"FOO"},
			forbidden: []string{`\`},
		},
		{
			name:      "continuation inside double-quoted value",
			unit:      "Environment=\"API_KEY=part1\\\nsecret\"",
			wantKeys:  []string{"API_KEY"},
			forbidden: []string{"secret", "part1"},
		},
		{
			name:      "unquoted HTTPS_PROXY is reported because proxy parser skips it",
			unit:      "Environment=HTTPS_PROXY=http://proxy:8080",
			wantKeys:  []string{"HTTPS_PROXY"},
			forbidden: []string{"http", "proxy", "8080"},
		},
		{
			name:      "single-quoted HTTPS_PROXY is reported because proxy parser skips it",
			unit:      "Environment='HTTPS_PROXY=http://proxy:8080'",
			wantKeys:  []string{"HTTPS_PROXY"},
			forbidden: []string{"http", "proxy", "8080"},
		},
		{
			name:      "multi-assignment HTTPS_PROXY line is reported because proxy parser skips it",
			unit:      `Environment="HTTPS_PROXY=http://proxy:8080" "FOO=1"`,
			wantKeys:  []string{"HTTPS_PROXY", "FOO"},
			forbidden: []string{"http", "proxy", "8080"},
		},
		{
			name:      "unquoted single-quoted and multi-assignment telemetry reported",
			unit:      "Environment=NO_MISTAKES_TELEMETRY=0\nEnvironment='NO_MISTAKES_TELEMETRY=0'\nEnvironment=\"NO_MISTAKES_TELEMETRY=0\" \"EXTRA=1\"",
			wantKeys:  []string{"NO_MISTAKES_TELEMETRY", "EXTRA"},
			forbidden: []string{"0", "1"},
		},
		{
			name:      "continued HTTPS_PROXY line is reported because proxy parser skips it",
			unit:      "Environment=\"HTTPS_PROXY=http://proxy:8080\" \\\n\"FOO=1\"",
			wantKeys:  []string{"HTTPS_PROXY", "FOO"},
			forbidden: []string{"http", "proxy", "8080", `\`},
		},
		{
			name:      "continued single-value HTTPS_PROXY line is reported because proxy parser skips it",
			unit:      "Environment=\"HTTPS_PROXY=http://proxy:8080\\\n\"",
			wantKeys:  []string{"HTTPS_PROXY"},
			forbidden: []string{"http", "proxy", "8080", `\`},
		},
		{
			name:      "trailing backslash on single HTTPS_PROXY line is reported",
			unit:      "Environment=\"HTTPS_PROXY=http://proxy:8080\" \\\n# comment\n",
			wantKeys:  []string{"HTTPS_PROXY"},
			forbidden: []string{"http", "proxy", "8080", `\`},
		},
		{
			name:      "spaced directive around equals",
			unit:      "Environment = API_KEY=x\nEnvironment =FOO=1\nEnvironment= BAR=2\nEnvironment\t=\tTABBED=val",
			wantKeys:  []string{"API_KEY", "FOO", "BAR", "TABBED"},
			forbidden: []string{"x", "1", "2", "val"},
		},
		{
			name:      "spaced HTTPS_PROXY directives are reported because proxy parser skips them",
			unit:      "Environment = \"HTTPS_PROXY=http://proxy:8080\"\nEnvironment =\"HTTPS_PROXY=http://proxy:8080\"\nEnvironment= \"HTTPS_PROXY=http://proxy:8080\"",
			wantKeys:  []string{"HTTPS_PROXY"},
			forbidden: []string{"http", "proxy", "8080"},
		},
		{
			name:      "spaced directive skips HOME and PATH and non-Environment prefix",
			unit:      "Environment = HOME=/other PATH=/other EXTRA=secret\nEnvironmentExtra = NOPE=value",
			wantKeys:  []string{"EXTRA"},
			forbidden: []string{"other", "secret", "NOPE", "value"},
		},
		{
			name:      "single-line double-quoted proxy and telemetry are carried over and skipped",
			unit:      "Environment=\"HTTPS_PROXY=http://proxy:8080\"\nEnvironment=\"NO_MISTAKES_TELEMETRY=0\"\nEnvironment=\"EXTRA=1\"",
			wantKeys:  []string{"EXTRA"},
			wantProxy: [][2]string{{"HTTPS_PROXY", "http://proxy:8080"}, {"NO_MISTAKES_TELEMETRY", "0"}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(tc.unit)
			gotProxy := systemdUnitProxyEnv(data)
			if !reflect.DeepEqual(gotProxy, tc.wantProxy) {
				t.Fatalf("systemdUnitProxyEnv() = %v, want %v", gotProxy, tc.wantProxy)
			}
			gotKeys := systemdUnitOperatorEnvKeys(data)
			if !reflect.DeepEqual(gotKeys, tc.wantKeys) {
				t.Fatalf("systemdUnitOperatorEnvKeys() = %v, want %v", gotKeys, tc.wantKeys)
			}
			for _, bad := range tc.forbidden {
				for _, key := range gotKeys {
					if key == bad || strings.Contains(key, bad) {
						t.Fatalf("unexpected fragment %q in returned keys %v", bad, gotKeys)
					}
				}
			}
		})
	}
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

	edited := strings.Replace(generated, "    <key>HOME</key>", strings.Join([]string{
		"    <key>FOO</key>",
		"    <string>secret &amp; value</string>",
		"    <key>bad key</key>",
		"    <string>leak</string>",
		"    <key>my-var</key>",
		"    <string>dash-val</string>",
		"    <key>MY.VAR</key>",
		"    <string>dot-val</string>",
		"    <key>   </key>",
		"    <string>empty-key-val</string>",
		"    <key>BAR</key>",
		"    <string>2</string>",
		"    <key>FOO</key>",
		"    <string>3</string>",
		"    <key>HOME</key>",
	}, "\n"), 1)
	gotKeys := launchAgentOperatorEnvKeys([]byte(edited))
	wantKeys := []string{"FOO", "bad key", "my-var", "MY.VAR", "BAR"}
	if !reflect.DeepEqual(gotKeys, wantKeys) {
		t.Fatalf("operator keys = %v, want %v", gotKeys, wantKeys)
	}
	for _, bad := range []string{"secret", "value", "leak", "dash-val", "dot-val", "empty-key-val", "2", "3"} {
		for _, key := range gotKeys {
			if key == bad || strings.Contains(key, bad) {
				t.Fatalf("unexpected value text %q in returned keys %v", bad, gotKeys)
			}
		}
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
