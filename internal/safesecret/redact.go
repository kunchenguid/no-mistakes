// Package safesecret replaces likely credentials in text with [REDACTED].
//
// It is a leaf package so every boundary can share one set of patterns:
// intent.RedactSecrets (prompt and intent text), the evidence branch publish
// (evidence.Publish), and the PR testing section's artifact content and
// embedded evidence text. internal/evidence cannot import internal/intent
// (intent -> db -> integration -> evidence), which is why the patterns live
// here and not in intent.
package safesecret

import (
	"regexp"
	"strings"
)

// patterns are intentionally loose - we'd rather redact a few innocent strings
// than leak a real key.
var patterns = []*regexp.Regexp{
	// A value assigned to a name ending in _KEY, _SECRET, _TOKEN or
	// _PASSWORD. These run first so the generic pattern below cannot cut such
	// a value at its first symbol and leave the tail. The quoted form, in
	// source, JSON or YAML (SOME_SERVICE_ROLE_KEY: '...', "name_secret":
	// "...", DEPLOY_TOKEN = "..."), takes the value up to the closing quote;
	// a backslash-escaped character, an escaped quote included, is part of
	// the value. A backslash can also be a literal character (single-quoted
	// YAML, a shell double-quoted string), so a value that reaches 12
	// characters only when each backslash counts on its own, up to the first
	// quote, is a match too. In a single-quoted value a doubled quote ('') is
	// part of the value (YAML's escape, shell concatenation).
	regexp.MustCompile(`(?i)\b` + secretSuffixName + `['"]?\s*[:=]\s*(?:'(?:[^'\\\r\n]|\\.|''){12,}|'(?:[^'\r\n]|''){12,}|"(?:[^"\\\r\n]|\\.){12,}|"[^"\r\n]{12,})`),
	// The dotenv / shell form, NAME_TOKEN=..., with no space around the '=',
	// so code such as SESSION_TOKEN = newToken() stays. A leading $ is a
	// reference to another variable, not a value.
	regexp.MustCompile(`(?i)\b` + secretSuffixName + `=[^\s'"$][^\s'"]{11,}`),
	regexp.MustCompile(`(?i)(api[_-]?key|access[_-]?token|secret[_-]?(?:key|token)?|password|passwd|bearer|authorization)\s*[:=]\s*['"]?([A-Za-z0-9_\-./+=]{12,})`),
	regexp.MustCompile(`sk-[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`ghp_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`gho_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`xox[abprs]-[A-Za-z0-9-]{10,}`),
	regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
	regexp.MustCompile(`eyJ[A-Za-z0-9_\-]+\.[A-Za-z0-9_\-]+\.[A-Za-z0-9_\-]+`),
	// Supabase secret keys. The sb_publishable_ keys are public.
	regexp.MustCompile(`sb_secret_[A-Za-z0-9_\-]{16,}`),
}

// unquotedYAMLAssignment is the unquoted YAML form, DEPLOY_TOKEN: opaque...,
// where the value is the last thing on its line (a trailing # comment aside).
// A value that starts with $ (${{ secrets.X }}, $VAR) is a reference. It runs
// before patterns so the generic pattern cannot cut the value at a symbol.
var unquotedYAMLAssignment = regexp.MustCompile(`(?im)\b` + secretSuffixName + `['"]?:[ \t]+([^\s'"$]\S{11,})(?:[ \t]+#[^\r\n]*)?[ \t\r]*$`)

// codeReference is a value that is code, not a literal, when it ends in ',',
// ';' or ')': an identifier with at least one member access, index or call
// (process.env.X_KEY, os.environ["X"], newToken()). A value with no such
// access, such as opaque1234567890abcdef), is a literal plain YAML value.
var codeReference = regexp.MustCompile(`^[A-Za-z_][\w$]*(?:\??\.[A-Za-z_$][\w$]*|\[.*\]|\(.*\))+[,;]?$`)

// secretSuffixName needs at least one word before the suffix, so a bare
// "key:" or "token =" is left to the generic pattern.
const secretSuffixName = `[a-z0-9]+(?:_[a-z0-9]+)*_(?:key|secret|token|password)`

// headerPatterns redact the whole value of an HTTP header that carries a
// session or auth token, whatever the scheme ("Bearer", "Basic", "SSWS",
// "Bot", "ApiKey", ...), from the first non-space character after the ':' or
// '=' to the end of that line. The \b also covers Proxy-Authorization, and
// the name may be quoted, as in a JSON log or a printed request object
// ({"Authorization": "Bearer ..."}). As in the generic patterns, the space
// after the separator may span a line break, so a value on the next line
// ("Cookie:\n  sid=...") is redacted too. The last two patterns cover the HAR
// / Playwright header entry {"name": "Cookie", "value": "..."} with its keys
// in either order and other fields between them (harOtherFields never leaves
// the entry's object); a HAR file's separate request/response "cookies"
// arrays are not covered.
//
// They fail closed: in a one-line JSON file the rest of the line goes with the
// value. So they are applied only to captured evidence, never to intent or
// prompt text, where a line such as "Authorization: only admins may delete
// projects" is a requirement, not a credential.
var headerPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bauthorization['"]?\s*[:=]\s*\S[^\r\n]*`),
	regexp.MustCompile(`(?i)\b(?:set-)?cookie['"]?\s*:\s*\S[^\r\n]*`),
	regexp.MustCompile(`(?i)\bx-auth-token['"]?\s*[:=]\s*\S[^\r\n]*`),
	regexp.MustCompile(`(?i)` + harName + harOtherFields + harValue),
	regexp.MustCompile(`(?i)` + harValue + harOtherFields + harName),
}

const (
	harName  = `"name"\s*:\s*"(?:(?:proxy-)?authorization|(?:set-)?cookie|x-auth-token)"`
	harValue = `"value"\s*:\s*"(?:[^"\\]|\\.)*"`
	// harOtherFields is anything between the two keys of one entry: whole
	// JSON strings, or characters that are not a brace or a quote.
	harOtherFields = `(?:[^{}"]|"(?:[^"\\]|\\.)*")*?`
)

// Redact returns text with likely credentials replaced by [REDACTED].
func Redact(text string) string {
	text = unquotedYAMLAssignment.ReplaceAllStringFunc(text, func(m string) string {
		value := unquotedYAMLAssignment.FindStringSubmatch(m)[1]
		if strings.ContainsAny(value[len(value)-1:], ",;)") && codeReference.MatchString(value) {
			return m
		}
		return "[REDACTED]"
	})
	for _, pat := range patterns {
		text = pat.ReplaceAllString(text, "[REDACTED]")
	}
	return text
}

// terminalEscape matches whole terminal escape sequences: CSI, OSC
// (terminated by BEL or ST) and two-byte escapes.
var terminalEscape = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)|[@-Z\\-_])`)

// StripTerminalEscapes drops every terminal escape sequence (colour, cursor,
// OSC) from s.
func StripTerminalEscapes(s string) string {
	return terminalEscape.ReplaceAllString(s, "")
}

// RedactEvidence is Redact plus whole-value redaction of credential-bearing
// HTTP headers (Authorization, Cookie, Set-Cookie, X-Auth-Token). Use it for
// agent-captured evidence (logs, traces, saved pages) before it leaves the
// machine. Terminal escapes are dropped first: colored output such as
// "Authorization\x1b[0m: Bearer ..." matches no pattern until they are gone,
// and the PR body drops them anyway, which would publish the clean header.
// The header patterns then run before Redact: the generic authorization
// pattern replaces only the name and first token, which would hide the
// header name and let the rest of a multi-part value through.
func RedactEvidence(text string) string {
	text = StripTerminalEscapes(text)
	for _, pat := range headerPatterns {
		text = pat.ReplaceAllString(text, "[REDACTED]")
	}
	return Redact(text)
}
