package daemon

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/winproc"
)

func serviceDefinitionMatchesRoot(data []byte, p *paths.Paths) bool {
	if len(data) == 0 {
		return false
	}
	if p == nil {
		return true
	}
	root := p.Root()
	text := string(data)
	if strings.Contains(text, "<string>"+xmlEscaped(root)+"</string>") {
		return true
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "WorkingDirectory="+systemdEscapeArg(root) {
			return true
		}
	}
	windowsRoot := quoteWindowsTaskArg(root)
	for _, suffix := range []string{
		"--root " + windowsRoot + "</Arguments>",
		"--root " + xmlEscaped(windowsRoot) + "</Arguments>",
	} {
		if strings.Contains(text, suffix) {
			return true
		}
	}
	return false
}

func xmlEscaped(value string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(value))
	return buf.String()
}

func launchAgentExecutable(data []byte) (string, bool) {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	var sawProgramArguments bool
	var inProgramArguments bool
	for {
		token, err := decoder.Token()
		if err != nil {
			return "", false
		}
		switch t := token.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "key":
				var key string
				if err := decoder.DecodeElement(&key, &t); err != nil {
					return "", false
				}
				sawProgramArguments = strings.TrimSpace(key) == "ProgramArguments"
			case "array":
				if sawProgramArguments {
					inProgramArguments = true
					sawProgramArguments = false
				}
			case "string":
				if !inProgramArguments {
					sawProgramArguments = false
					continue
				}
				var value string
				if err := decoder.DecodeElement(&value, &t); err != nil {
					return "", false
				}
				if strings.TrimSpace(value) == "" {
					return "", false
				}
				return value, true
			default:
				if !inProgramArguments {
					sawProgramArguments = false
				}
			}
		case xml.EndElement:
			if inProgramArguments && t.Name.Local == "array" {
				return "", false
			}
		}
	}
}

func systemdUnitExecutable(data []byte) (string, bool) {
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "ExecStart=") {
			continue
		}
		return firstCommandArg(strings.TrimSpace(strings.TrimPrefix(line, "ExecStart=")))
	}
	return "", false
}

// isProxyEnvKey reports whether key is one of the forwarded proxy variables in
// proxyEnvKeys. The match is exact on case-sensitive platforms (macOS, Linux)
// so HTTP_PROXY and http_proxy stay distinct; on Windows, where env-var names
// are case-insensitive, it matches case-insensitively to mirror serviceProxyEnv.
func isProxyEnvKey(key string) bool {
	for _, k := range proxyEnvKeys {
		if k == key || (runtimeGOOS == "windows" && strings.EqualFold(k, key)) {
			return true
		}
	}
	return false
}

func isServiceEnvKey(key string) bool {
	return key == "NO_MISTAKES_TELEMETRY" || isProxyEnvKey(key)
}

// systemdUnitProxyEnv extracts forwarded proxy and telemetry `Environment=`
// entries from a rendered systemd unit, mirroring systemdUnitExecutable. Entries
// are returned in file order with systemd's `%` -> `%%` doubling undone, so feeding the
// result back through renderSystemdUnitWithProxyEnv reproduces the unit
// byte-for-byte. The fixed HOME/PATH Environment= lines are skipped. This lets
// drift detection and installation preserve stored values through serviceEnv.
func systemdUnitProxyEnv(data []byte) [][2]string {
	var out [][2]string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "Environment=") {
			continue
		}
		assignment, err := strconv.Unquote(strings.TrimPrefix(line, "Environment="))
		if err != nil {
			continue
		}
		// Undo the %% -> % doubling systemdEnvironmentLine applied; keys never
		// contain %, so undoing before the split is safe.
		assignment = strings.ReplaceAll(assignment, "%%", "%")
		key, value, ok := strings.Cut(assignment, "=")
		if !ok || !isServiceEnvKey(key) {
			continue
		}
		out = append(out, [2]string{key, value})
	}
	return out
}

// systemdUnitOperatorEnvKeys returns the names of Environment= assignments in a
// systemd unit that regenerating it would discard: every key except the fixed
// HOME and PATH entries and the forwarded proxy and telemetry keys that
// systemdUnitProxyEnv carries over. A line can hold several space-separated,
// optionally quoted assignments. Only names are returned, never values, because
// a value can hold a credential. Names are unique, in file order.
func systemdUnitOperatorEnvKeys(data []byte) []string {
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "Environment=")
		if !ok {
			continue
		}
		for _, assignment := range splitSystemdAssignments(rest) {
			key, _, _ := strings.Cut(assignment, "=")
			out = appendOperatorEnvKey(out, key)
		}
	}
	return out
}

// splitSystemdAssignments splits the value of an Environment= line into its
// assignments: whitespace separates them, and a double or single quoted
// assignment may itself contain whitespace.
func splitSystemdAssignments(value string) []string {
	var out []string
	for {
		value = strings.TrimLeft(value, " \t")
		if value == "" {
			return out
		}
		if quote := value[0]; quote == '"' || quote == '\'' {
			end := -1
			for i := 1; i < len(value); i++ {
				if value[i] == '\\' && quote == '"' {
					i++
					continue
				}
				if value[i] == quote {
					end = i
					break
				}
			}
			if end < 0 {
				return append(out, value[1:])
			}
			out = append(out, value[1:end])
			value = value[end+1:]
			continue
		}
		end := strings.IndexAny(value, " \t")
		if end < 0 {
			return append(out, value)
		}
		out = append(out, value[:end])
		value = value[end:]
	}
}

// appendOperatorEnvKey adds key to keys when regenerating a service definition
// would discard it: it is non-empty, not one of the fixed or forwarded keys, and
// not already listed.
func appendOperatorEnvKey(keys []string, key string) []string {
	key = strings.TrimSpace(key)
	if key == "" || key == "HOME" || key == "PATH" || isServiceEnvKey(key) {
		return keys
	}
	for _, existing := range keys {
		if existing == key {
			return keys
		}
	}
	return append(keys, key)
}

// launchAgentProxyEnv extracts the forwarded proxy and telemetry entries from the
// EnvironmentVariables <dict> of a rendered launchd plist, mirroring
// launchAgentExecutable. Pairs are returned in file order with XML escaping
// undone by the decoder; the fixed HOME/PATH keys are skipped. Feeding the
// result back through renderLaunchAgentWithProxyEnv reproduces the plist. See
// serviceEnv.
func launchAgentProxyEnv(data []byte) [][2]string {
	var out [][2]string
	for _, kv := range launchAgentEnvPairs(data) {
		if isServiceEnvKey(kv[0]) {
			out = append(out, kv)
		}
	}
	return out
}

// launchAgentOperatorEnvKeys returns the names of EnvironmentVariables entries
// in a launchd plist that regenerating it would discard: every key except the
// fixed HOME and PATH entries and the forwarded proxy and telemetry keys that
// launchAgentProxyEnv carries over. Only names are returned, never values,
// because a value can hold a credential. Names are unique, in file order.
func launchAgentOperatorEnvKeys(data []byte) []string {
	var out []string
	for _, kv := range launchAgentEnvPairs(data) {
		out = appendOperatorEnvKey(out, kv[0])
	}
	return out
}

// launchAgentEnvPairs returns every key/value pair of the EnvironmentVariables
// <dict> of a launchd plist in file order, with XML escaping undone by the
// decoder.
func launchAgentEnvPairs(data []byte) [][2]string {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	var out [][2]string
	var sawEnvVarsKey bool // the most recent <key> was "EnvironmentVariables"
	var inEnvDict bool     // currently inside the EnvironmentVariables <dict>
	var pendingKey string
	var havePendingKey bool
	for {
		token, err := decoder.Token()
		if err != nil {
			return out
		}
		switch t := token.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "key":
				var key string
				if err := decoder.DecodeElement(&key, &t); err != nil {
					return out
				}
				key = strings.TrimSpace(key)
				if inEnvDict {
					pendingKey = key
					havePendingKey = true
				} else {
					sawEnvVarsKey = key == "EnvironmentVariables"
				}
			case "dict":
				if sawEnvVarsKey {
					inEnvDict = true
					sawEnvVarsKey = false
				}
			case "string":
				if !inEnvDict || !havePendingKey {
					continue
				}
				var value string
				if err := decoder.DecodeElement(&value, &t); err != nil {
					return out
				}
				out = append(out, [2]string{pendingKey, value})
				havePendingKey = false
			}
		case xml.EndElement:
			if inEnvDict && t.Name.Local == "dict" {
				return out
			}
		}
	}
}

func firstCommandArg(command string) (string, bool) {
	if command == "" {
		return "", false
	}
	if command[0] != '"' {
		fields := strings.Fields(command)
		if len(fields) == 0 || fields[0] == "" {
			return "", false
		}
		return fields[0], true
	}
	escaped := false
	for i := 1; i < len(command); i++ {
		c := command[i]
		if escaped {
			escaped = false
			continue
		}
		if c == '\\' {
			escaped = true
			continue
		}
		if c == '"' {
			value, err := strconv.Unquote(command[:i+1])
			if err != nil || value == "" {
				return "", false
			}
			return value, true
		}
	}
	return "", false
}

func runServiceCommand(name string, args ...string) ([]byte, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(path, args...)
	winproc.Harden(cmd)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return output, fmt.Errorf("%s %s: %w: %s", path, strings.Join(args, " "), err, strings.TrimSpace(string(output)))
	}
	return output, nil
}
