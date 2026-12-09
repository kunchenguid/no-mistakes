package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/shellenv"
)

// antigravityAgent spawns the agy CLI for each invocation.
type antigravityAgent struct {
	subprocessContext
	bin       string
	extraArgs []string
}

func (a *antigravityAgent) Name() string { return "antigravity" }

func (a *antigravityAgent) ReportsAgentAttempts() bool { return true }

// SupportsSessionResume reports antigravity's durable-session capability:
// stream-json events carry the conversation identity, and
// `--conversation <id>` reopens that conversation headless.
func (a *antigravityAgent) SupportsSessionResume() bool { return true }

// SupportsSessionProvider accepts sessions minted under either spelling of
// the provider name, so a session recorded before a config rename still
// resumes.
func (a *antigravityAgent) SupportsSessionProvider(provider string) bool {
	return provider == "antigravity" || provider == "agy"
}

func (a *antigravityAgent) Run(ctx context.Context, opts RunOpts) (*Result, error) {
	useStdin, version := a.supportsStdinPrompt(ctx, opts.CWD)
	if !useStdin {
		msg := fmt.Sprintf(
			"agy %s (< 1.1.15) lacks stdin prompt delivery; falling back to --print argv delivery (large prompts may fail with \"argument list too long\"); upgrade agy to >= 1.1.15 to enable stdin delivery",
			version,
		)
		slog.Warn(msg, "agent", "antigravity", "version", version)
		emitLifecycle(opts, LifecycleEvent{
			Agent:   "antigravity",
			Phase:   LifecyclePhaseFallback,
			Message: msg,
		})
	}
	return runWithRetry(ctx, "antigravity", opts, claudeMaxRetries, classifyTransient, nil, func() (*Result, error) {
		return a.runOnce(ctx, opts, useStdin)
	})
}

func (a *antigravityAgent) Close() error { return nil }

var agyVersionCache sync.Map // map[string]agyVersionEntry, keyed by resolved binary path

type agyVersionEntry struct {
	supportsStdin bool
	version       string
}

var agyStdinMinVersion = [3]int{1, 1, 15}

// supportsStdinPrompt probes `agy --version` once per resolved binary path and
// reports whether stdin stream-json prompt delivery is supported (>= 1.1.15).
// If the version cannot be determined, it defaults to stdin delivery.
func (a *antigravityAgent) supportsStdinPrompt(ctx context.Context, cwd string) (bool, string) {
	bin := a.bin
	if bin == "" {
		bin = "agy"
	}
	resolved := resolveAgyBinaryPath(bin)
	if cached, ok := agyVersionCache.Load(resolved); ok {
		entry := cached.(agyVersionEntry)
		return entry.supportsStdin, entry.version
	}

	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, bin, "--version")
	cmd.Dir = cwd
	cmd.Env = a.gitSafeEnv(cwd)
	shellenv.ConfigureShellCommand(cmd)
	out, err := shellenv.OutputShellCommand(cmd)
	if err != nil {
		// Probe failed (e.g. missing binary or cancelled context): keep stdin
		// delivery without poisoning the cache.
		return true, ""
	}

	major, minor, patch, prerelease, ok := parseAgyVersion(string(out))
	if !ok {
		entry := agyVersionEntry{supportsStdin: true}
		agyVersionCache.Store(resolved, entry)
		return true, ""
	}
	supports := agyVersionAtLeast(major, minor, patch, prerelease, agyStdinMinVersion[0], agyStdinMinVersion[1], agyStdinMinVersion[2])
	ver := fmt.Sprintf("%d.%d.%d", major, minor, patch)
	if prerelease != "" {
		ver += "-" + prerelease
	}
	agyVersionCache.Store(resolved, agyVersionEntry{supportsStdin: supports, version: ver})
	return supports, ver
}

func resolveAgyBinaryPath(bin string) string {
	path := bin
	if !strings.ContainsRune(bin, filepath.Separator) && !filepath.IsAbs(bin) {
		if lookedUp, err := exec.LookPath(bin); err == nil {
			path = lookedUp
		}
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if realPath, err := filepath.EvalSymlinks(path); err == nil {
		return realPath
	}
	return path
}

func parseAgyVersion(output string) (major, minor, patch int, prerelease string, ok bool) {
	for _, field := range strings.Fields(output) {
		trimmed := strings.Trim(field, "(),;:")
		if major, minor, patch, prerelease, ok = parseAgySemverToken(trimmed); ok {
			return major, minor, patch, prerelease, true
		}
		if _, after, hasSlash := strings.Cut(trimmed, "/"); hasSlash {
			if major, minor, patch, prerelease, ok = parseAgySemverToken(after); ok {
				return major, minor, patch, prerelease, true
			}
		}
	}
	return 0, 0, 0, "", false
}

func parseAgySemverToken(token string) (major, minor, patch int, prerelease string, ok bool) {
	s := strings.TrimPrefix(strings.TrimPrefix(token, "v"), "V")
	s, _, _ = strings.Cut(s, "+")
	core, prerelease, hasPre := strings.Cut(s, "-")
	if hasPre && prerelease == "" {
		return 0, 0, 0, "", false
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return 0, 0, 0, "", false
	}
	nums := [3]int{}
	for i, part := range parts {
		if part == "" {
			return 0, 0, 0, "", false
		}
		for j := 0; j < len(part); j++ {
			if part[j] < '0' || part[j] > '9' {
				return 0, 0, 0, "", false
			}
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return 0, 0, 0, "", false
		}
		nums[i] = n
	}
	return nums[0], nums[1], nums[2], prerelease, true
}

func agyVersionAtLeast(major, minor, patch int, prerelease string, minMajor, minMinor, minPatch int) bool {
	if major != minMajor {
		return major > minMajor
	}
	if minor != minMinor {
		return minor > minMinor
	}
	if patch != minPatch {
		return patch > minPatch
	}
	return prerelease == ""
}

func (a *antigravityAgent) buildArgs(schemaPath, sessionID string) []string {
	return a.buildArgsWithPrompt("", schemaPath, sessionID, true)
}

func (a *antigravityAgent) buildArgsWithPrompt(prompt, schemaPath, sessionID string, useStdin bool) []string {
	// Antigravity has strict flag parsing: only --print=/--print, --input-format,
	// --json-schema, --output-format. We append user extraArgs before the strict ones.
	//
	// On agy >= 1.1.15, the prompt never rides argv: one argv element is capped
	// by the OS (Linux MAX_ARG_STRLEN, 128 KiB), so a large review or fix prompt
	// failed with "argument list too long" before agy started. agy rejects
	// plain-text stdin under an empty --print ("empty prompt"), so the prompt is
	// sent as one stream-json user message on stdin (antigravityStdinPrompt),
	// which --input-format stream-json requires pairing with --output-format
	// stream-json. Older agy (< 1.1.15) lacks --input-format stream-json and
	// falls back to --print <prompt> in argv.
	args := make([]string, 0, len(a.extraArgs)+12)
	args = append(args, a.extraArgs...)
	if sessionID != "" {
		args = append(args, "--conversation", sessionID)
	}
	args = append(args, "--dangerously-skip-permissions")
	if !antigravityUserSetPrintTimeout(a.extraArgs) {
		args = append(args, "--print-timeout", "24h")
	}
	if useStdin {
		args = append(args, "--print=", "--input-format", "stream-json")
	} else {
		args = append(args, "--print", prompt)
	}
	if schemaPath != "" {
		args = append(args, "--json-schema", schemaPath)
	}
	args = append(args, "--output-format", "stream-json")
	return args
}

// agyStreamInput is the stream-json user message agy reads from stdin. agy
// runs one turn per NDJSON line; json.Marshal escapes every newline in the
// prompt, so the whole prompt is always exactly one line and one turn.
type agyStreamInput struct {
	Event   string                `json:"event"`
	Message agyStreamInputMessage `json:"message"`
}

type agyStreamInputMessage struct {
	Role    string                  `json:"role"`
	Content []agyStreamInputContent `json:"content"`
}

type agyStreamInputContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// antigravityStdinPrompt encodes prompt as the single NDJSON user message
// written to agy's stdin.
func antigravityStdinPrompt(prompt string) ([]byte, error) {
	line, err := json.Marshal(agyStreamInput{
		Event: "user",
		Message: agyStreamInputMessage{
			Role:    "user",
			Content: []agyStreamInputContent{{Type: "text", Text: prompt}},
		},
	})
	if err != nil {
		return nil, err
	}
	return append(line, '\n'), nil
}

// antigravityUserSetPrintTimeout reports whether extraArgs already specifies
// --print-timeout, in which case buildArgs does not override it.
func antigravityUserSetPrintTimeout(extraArgs []string) bool {
	for i, arg := range extraArgs {
		if arg == "--print-timeout" || strings.HasPrefix(arg, "--print-timeout=") {
			return true
		}
		if strings.HasPrefix(arg, "-t=") || (arg == "-t" && i+1 < len(extraArgs)) {
			return true
		}
	}
	return false
}

func (a *antigravityAgent) runOnce(ctx context.Context, opts RunOpts, useStdin bool) (*Result, error) {
	schemaPath := ""
	if len(opts.JSONSchema) > 0 {
		f, err := os.CreateTemp("", "no-mistakes-antigravity-schema-*.json")
		if err != nil {
			return nil, fmt.Errorf("antigravity schema temp file: %w", err)
		}
		schemaPath = f.Name()
		if _, err := f.Write(opts.JSONSchema); err != nil {
			_ = f.Close()
			_ = os.Remove(schemaPath)
			return nil, fmt.Errorf("antigravity schema temp file write: %w", err)
		}
		if err := f.Close(); err != nil {
			_ = os.Remove(schemaPath)
			return nil, fmt.Errorf("antigravity schema temp file close: %w", err)
		}
		defer os.Remove(schemaPath)
	}

	bin := a.bin
	if bin == "" {
		bin = "agy"
	}
	requestedSession := ""
	if opts.Session != nil {
		requestedSession = opts.Session.ID
	}
	var args []string
	var stdinPrompt []byte
	if useStdin {
		var err error
		stdinPrompt, err = antigravityStdinPrompt(opts.Prompt)
		if err != nil {
			return nil, fmt.Errorf("antigravity encode prompt: %w", err)
		}
		args = a.buildArgs(schemaPath, requestedSession)
	} else {
		args = a.buildArgsWithPrompt(opts.Prompt, schemaPath, requestedSession, false)
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = opts.CWD
	if useStdin {
		// Like claude, codex, and copilot, an in-memory reader keeps prompt bytes
		// out of argv and lets Cmd own the concurrent copy, including EOF,
		// early-child-exit, cancellation, and WaitDelay cleanup paths.
		cmd.Stdin = bytes.NewReader(stdinPrompt)
	}
	cmd.Env = a.gitSafeEnv(opts.CWD)
	shellenv.ConfigureShellCommand(cmd)

	started, err := startNativeAgentCommand(cmd, nativeAgentActivityObserver(opts, "antigravity"), opts.RequireCompletedChildren)
	if err != nil {
		return nil, fmt.Errorf("antigravity start: %w", err)
	}
	defer started.closePipes()
	pid := started.pid()
	emitAgentStarted(opts, "antigravity", pid)

	var stderrBuf []byte
	var stderrWG sync.WaitGroup
	stderrWG.Add(1)
	go func() {
		defer stderrWG.Done()
		stderrBuf, _ = io.ReadAll(started.stderr)
	}()

	pp := &antigravityParser{onChunk: opts.OnChunk}
	if err := pp.parse(ctx, started.stdout); err != nil {
		err = started.waitAfterParseError(err)
		stderrWG.Wait()
		retErr := fmt.Errorf("antigravity parse events: %w", err)
		emitAgentExited(opts, "antigravity", pid, retErr)
		return failedResult(pp.usage, pp.sessionID), retErr
	}

	waitErr := started.wait()
	stderrWG.Wait()
	if waitErr != nil {
		stderr := strings.TrimSpace(string(stderrBuf))
		if stderr != "" {
			retErr := fmt.Errorf("antigravity exited: %w: %s", waitErr, stderr)
			emitAgentExited(opts, "antigravity", pid, retErr)
			return failedResult(pp.usage, pp.sessionID), retErr
		}
		retErr := fmt.Errorf("antigravity exited: %w", waitErr)
		emitAgentExited(opts, "antigravity", pid, retErr)
		return failedResult(pp.usage, pp.sessionID), retErr
	}

	if pp.errorMessage != "" {
		retErr := fmt.Errorf("antigravity reported error: %s", pp.errorMessage)
		emitAgentExited(opts, "antigravity", pid, retErr)
		return failedResult(pp.usage, pp.sessionID), retErr
	}

	text := pp.finalText()
	res, err := finalizeTextResult("antigravity", text, opts.JSONSchema, pp.usage)
	if res != nil && pp.sessionID != "" {
		res.SessionID = pp.sessionID
		res.Provider = "antigravity"
		res.Resumed = requestedSession != "" && requestedSession == pp.sessionID
	}
	emitAgentExited(opts, "antigravity", pid, err)
	return res, err
}

type antigravityParser struct {
	onChunk func(string)

	streamText   string
	sessionID    string
	structured   string
	response     string
	usage        TokenUsage
	errorMessage string
}

// Typed view of `agy --output-format stream-json`. One JSON object per line;
// every event names the conversation serving it.
type agyStreamEvent struct {
	Event          string         `json:"event"`
	ConversationID string         `json:"conversation_id"`
	Init           *agyInitData   `json:"init,omitempty"`
	StepUpdate     *agyStepUpdate `json:"step_update,omitempty"`
	Result         *agyResultData `json:"result,omitempty"`
}

type agyInitData struct {
	CWD   string   `json:"cwd"`
	Tools []string `json:"tools"`
}

type agyStepUpdate struct {
	ConversationID string          `json:"conversation_id"`
	StepIndex      int             `json:"step_index"`
	State          string          `json:"state"`
	StepType       string          `json:"step_type"`
	TextDelta      string          `json:"text_delta"`
	ToolCallDelta  string          `json:"tool_call_delta"`
	InputJSONDelta string          `json:"input_json_delta"`
	ArgumentsDelta string          `json:"arguments_delta"`
	ToolCalls      []agyToolCall   `json:"tool_calls,omitempty"`
	ToolInfo       *agyToolInfo    `json:"tool_info,omitempty"`
	SubagentInfo   json.RawMessage `json:"subagent_info,omitempty"`
	DurationSecs   float64         `json:"duration_seconds"`
	Usage          *agyUsageData   `json:"usage,omitempty"`
}

type agyToolCall struct {
	Delta          string          `json:"delta,omitempty"`
	InputJSONDelta string          `json:"input_json_delta,omitempty"`
	ArgumentsDelta string          `json:"arguments_delta,omitempty"`
	Function       *agyFunctionArg `json:"function,omitempty"`
}

type agyFunctionArg struct {
	Arguments string `json:"arguments,omitempty"`
}

// agyToolInfo carries the invoked tool's parameters either as a pre-rendered
// JSON string or as a structured value, so Parameters stays raw until render.
type agyToolInfo struct {
	Parameters json.RawMessage `json:"parameters,omitempty"`
}

type agyResultData struct {
	ConversationID   string          `json:"conversation_id"`
	Status           string          `json:"status"`
	Response         string          `json:"response"`
	StructuredOutput json.RawMessage `json:"structured_output,omitempty"`
	Error            string          `json:"error,omitempty"`
	DurationSecs     float64         `json:"duration_seconds"`
	NumTurns         int             `json:"num_turns"`
	Usage            *agyUsageData   `json:"usage,omitempty"`
}

// Every counter is a pointer so absence of a key stays distinguishable
// from a provider-reported zero; only keys actually present in a payload
// overwrite the accumulated usage.
type agyUsageData struct {
	InputTokens         *int `json:"input_tokens"`
	OutputTokens        *int `json:"output_tokens"`
	ThinkingTokens      *int `json:"thinking_tokens"`
	CacheReadTokens     *int `json:"cache_read_tokens"`
	CacheCreationTokens *int `json:"cache_creation_tokens"`
	TotalTokens         *int `json:"total_tokens"`
}

// agyPayloadText renders a raw JSON payload for the stream: a JSON string is
// unwrapped verbatim; any other value is compacted in place, preserving the
// field order agy emitted.
func agyPayloadText(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, true
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return "", false
	}
	return buf.String(), true
}

func (p *antigravityParser) parse(ctx context.Context, r io.Reader) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 256*1024*1024)

	var sb strings.Builder

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}

		var event agyStreamEvent
		if err := json.Unmarshal(line, &event); err != nil {
			var typeErr *json.UnmarshalTypeError
			if !errors.As(err, &typeErr) {
				continue
			}
			// A field whose shape drifted still leaves the rest of the
			// event populated (encoding/json decodes past type
			// mismatches), so degrade per-field instead of dropping the
			// whole line.
		}

		// init carries the conversation identity at the top level; every
		// event of the run names the conversation actually serving it.
		if event.ConversationID != "" {
			p.sessionID = event.ConversationID
		}

		switch event.Event {
		case "init":
			// Nothing beyond the top-level conversation identity.
		case "step_update":
			step := event.StepUpdate
			if step == nil {
				continue
			}
			if step.ConversationID != "" {
				p.sessionID = step.ConversationID
			}

			var delta strings.Builder
			delta.WriteString(step.TextDelta)
			delta.WriteString(step.ToolCallDelta)
			delta.WriteString(step.InputJSONDelta)
			delta.WriteString(step.ArgumentsDelta)
			for _, tc := range step.ToolCalls {
				delta.WriteString(tc.Delta)
				delta.WriteString(tc.InputJSONDelta)
				delta.WriteString(tc.ArgumentsDelta)
				if tc.Function != nil {
					delta.WriteString(tc.Function.Arguments)
				}
			}
			// Specialized payloads with newline padding.
			if step.ToolInfo != nil {
				if params, ok := agyPayloadText(step.ToolInfo.Parameters); ok {
					delta.WriteString("\n" + params + "\n")
				}
			}
			if sub, ok := agyPayloadText(step.SubagentInfo); ok {
				delta.WriteString("\n" + sub + "\n")
			}

			if d := delta.String(); d != "" {
				sb.WriteString(d)
				if p.onChunk != nil {
					p.onChunk(d)
				}
			}

			if step.Usage != nil {
				applyAgyUsage(&p.usage, step.Usage, false)
			}
		case "result":
			res := event.Result
			if res == nil {
				continue
			}
			if res.ConversationID != "" {
				p.sessionID = res.ConversationID
			}
			if res.Status == "ERROR" {
				if res.Error != "" {
					p.errorMessage = res.Error
				} else {
					p.errorMessage = "unknown error"
				}
			}
			// The terminal answer is authoritative wherever agy puts it:
			// result.response outranks stream deltas even when some were
			// collected, and structured_output outranks both (finalText).
			if res.Response != "" {
				p.response = res.Response
			}
			if trimmed := strings.TrimSpace(string(res.StructuredOutput)); trimmed != "" && trimmed != "null" {
				var buf bytes.Buffer
				if json.Compact(&buf, res.StructuredOutput) == nil {
					p.structured = buf.String()
				}
			}
			if res.Usage != nil {
				applyAgyUsage(&p.usage, res.Usage, true)
			}
		}
	}

	p.streamText = sb.String()
	return scanner.Err()
}

func (p *antigravityParser) finalText() string {
	switch {
	case p.structured != "":
		return strings.TrimSpace(p.structured)
	case p.response != "":
		return strings.TrimSpace(p.response)
	default:
		return strings.TrimSpace(p.streamText)
	}
}

// applyAgyUsage merges an agy usage payload into TokenUsage: each counter
// overwrites only when this payload reports it, so the last reported value
// wins per field and absent keys never regress earlier values to zero.
// Presence of thinking_tokens or cache_creation_tokens, not their values,
// sets the matching Reported flag so genuine zeros stay distinguishable
// from an adapter that never exposes the field. cache_creation_tokens is
// honored only on the terminal result payload, matching the historical
// step_update handling.
func applyAgyUsage(target *TokenUsage, src *agyUsageData, includeCacheCreation bool) {
	if src == nil {
		return
	}
	target.Reported = true
	if src.InputTokens != nil {
		target.InputTokens = *src.InputTokens
	}
	if src.OutputTokens != nil {
		target.OutputTokens = *src.OutputTokens
	}
	if src.CacheReadTokens != nil {
		target.CacheReadTokens = *src.CacheReadTokens
	}
	if includeCacheCreation && src.CacheCreationTokens != nil {
		target.CacheCreationTokens = *src.CacheCreationTokens
		target.CacheCreationReported = true
	}
	if src.ThinkingTokens != nil {
		target.ReasoningReported = true
		target.ReasoningTokens = *src.ThinkingTokens
	}
}
