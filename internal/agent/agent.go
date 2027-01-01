package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/big"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/kunchenguid/no-mistakes/internal/agentcfg"
	"github.com/kunchenguid/no-mistakes/internal/runenv"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// Agent is the interface for running AI agent tasks.
//
// Run may return a non-nil Result together with an error: a failed or
// cancelled invocation still carries the usage the adapter parsed, so
// instrumentation records honest token counts instead of a fabricated zero.
// A non-nil Result is therefore not a success signal; callers must check the
// error.
type Agent interface {
	Name() string
	Run(ctx context.Context, opts RunOpts) (*Result, error)
	Close() error
}

// RunOpts configures a single agent invocation.
type RunOpts struct {
	Prompt string
	// RequireCompletedChildren refuses a successful native agent exit if its
	// owned process group or job still has children after the bounded settle
	// window, or completion cannot be verified. Claude turns are also refused
	// when the CLI's own events show lost background work (claudeBackgroundTasks).
	// It does not verify detached checks or their exit statuses.
	RequireCompletedChildren bool
	// Env appends invocation-scoped environment entries to the agent process.
	// Entries later in the slice override inherited values.
	Env []string
	// PrivateEnv keeps Env out of every other turn, and every other turn's
	// environment out of this one. A server-backed adapter otherwise serves a
	// turn from the server an earlier turn started, which keeps the environment
	// it was started with. One-shot adapters start a process per turn and
	// ignore this, except Antigravity, which passes Env on only when it is set.
	PrivateEnv  bool
	CWD         string
	JSONSchema  json.RawMessage      // structured output schema (optional)
	OnChunk     func(text string)    // streaming text callback (optional)
	OnLifecycle func(LifecycleEvent) // native agent lifecycle callback (optional)
	// Session, when non-nil, asks a session-capable adapter (see
	// SessionResumer) to start or resume a durable native session. Adapters
	// without session support ignore it and run cold; the caller detects the
	// fallback via an empty Result.SessionID.
	Session *SessionRef
	// SessionFallback marks this invocation as the fresh-session retry after
	// a failed resume. Instrumentation only; adapters ignore it.
	SessionFallback bool
	// Purpose labels the pipeline duty this invocation serves (review,
	// review-fix, test-evidence, ...). The review-role router uses review and
	// review-fix to select a harness; concrete adapters ignore it.
	Purpose string
	// Round is the 1-based review-loop round this invocation belongs to, or 0
	// when the caller does not number rounds. The review-role router uses it to
	// apply an operator-configured later-round role override; concrete adapters
	// ignore it. An unknown round always keeps the primary role selection.
	Round int
	// SessionFallbackReason is the low-cardinality reason a failed resume forced
	// this fresh-session retry (see db.FallbackReason*). Set only when
	// SessionFallback is true. Instrumentation only; adapters ignore it.
	SessionFallbackReason string
	// Workload, when non-nil, records the bounded size of the change this
	// invocation is working over (files and net lines), so review/fix telemetry
	// can be normalized without external git archaeology. Instrumentation only;
	// adapters ignore it.
	Workload *InvocationWorkload
	// OnAttempt receives each concrete adapter attempt, including retries and
	// fallback-provider attempts, after it completes. It is instrumentation
	// only and must not change invocation behavior.
	OnAttempt       func(Attempt)
	ConfiguredModel string
}

// IsStructuredOutputRejected reports whether an invocation completed but its
// final structured response was absent, malformed, or rejected by the requested
// schema. Callers may use this distinction to ask the same agent to correct its
// response without treating provider, process, or timeout failures as bad JSON.
func IsStructuredOutputRejected(err error) bool {
	var rejection interface {
		StructuredOutputRejected() bool
	}
	return errors.As(err, &rejection) && rejection.StructuredOutputRejected()
}

// IsUsageLimitReached reports the adapter's terminal usage-limit signal. The
// signal remains matchable through pipeline error wrappers, even when a
// timeout diagnostic bounds the adapter's displayed error text.
func IsUsageLimitReached(err error) bool {
	var limit interface {
		UsageLimitReached() bool
	}
	return errors.As(err, &limit) && limit.UsageLimitReached()
}

func IsTerminalProviderError(err error) bool {
	var terminal interface {
		TerminalProviderError() bool
	}
	return errors.As(err, &terminal) && terminal.TerminalProviderError()
}

type structuredOutputRejection struct{ err error }

func (e *structuredOutputRejection) Error() string                { return e.err.Error() }
func (e *structuredOutputRejection) Unwrap() error                { return e.err }
func (*structuredOutputRejection) StructuredOutputRejected() bool { return true }

// RejectStructuredOutput marks absent, malformed, or schema-rejected final
// output without changing its diagnostic or underlying error chain.
func RejectStructuredOutput(err error) error {
	if err == nil || IsStructuredOutputRejected(err) {
		return err
	}
	return &structuredOutputRejection{err: err}
}

// Attempt describes one completed concrete adapter attempt for an agent
// invocation. An Agent may make several attempts when it retries transient
// failures or moves to a fallback provider.
type Attempt struct {
	ConfiguredModel string
	Agent           string
	Result          *Result
	Err             error
	StartedAt       time.Time
	CompletedAt     time.Time
	Session         *SessionRef
	SessionFallback bool
}

// SessionRef identifies a durable adapter-native session for RunOpts.Session.
type SessionRef struct {
	// ID is the adapter-native session identity to resume. Empty starts a
	// new resumable session whose identity is reported via Result.SessionID.
	ID    string
	Agent string
}

// SessionResumer is the optional adapter capability for durable native
// session resume across invocations. Decorators must forward it; callers use
// SupportsSessionResume so wrapping never hides the capability.
type SessionResumer interface {
	SupportsSessionResume() bool
}

// SupportsSessionResume reports whether a (possibly wrapped) agent can start
// and resume durable native sessions.
func SupportsSessionResume(a Agent) bool {
	r, ok := a.(SessionResumer)
	return ok && r.SupportsSessionResume()
}

// SessionProviderMatcher reports whether an agent can resume sessions minted
// by a particular provider. Fallback wrappers implement it so callers do not
// mistake the wrapper's name for the provider that owns a session identity.
type SessionProviderMatcher interface {
	SupportsSessionProvider(string) bool
}

// SupportsSessionProvider reports whether a (possibly wrapped) agent can
// resume a session minted by provider.
func SupportsSessionProvider(a Agent, provider string) bool {
	if provider == "" {
		return false
	}
	if matcher, ok := a.(SessionProviderMatcher); ok {
		return matcher.SupportsSessionProvider(provider)
	}
	return a != nil && a.Name() == provider && SupportsSessionResume(a)
}

// AttemptReporter is the optional adapter capability for reporting every
// concrete attempt, including internal retries and fallback providers.
type AttemptReporter interface {
	ReportsAgentAttempts() bool
}

// ReportsAgentAttempts reports whether a (possibly wrapped) agent emits an
// Attempt callback for each concrete adapter attempt.
func ReportsAgentAttempts(a Agent) bool {
	r, ok := a.(AttemptReporter)
	return ok && r.ReportsAgentAttempts()
}

// GateInstructionNeutralizer is the optional adapter capability that reports the
// adapter neutralizes the target repository's project agent-instruction files
// (AGENTS.md/CLAUDE.md) for this invocation, so they cannot install a governing
// identity on the gate agent.
//
// A gate agent runs with cmd.Dir set to the target checkout and a free shell. If
// the checkout is itself an agent-orchestration harness (for example firstmate),
// its AGENTS.md can otherwise convince the gate agent it is the fleet captain and
// drive it to spawn a crew and reset the branch it is validating (the
// ambient-authority incident). Only adapters whose suppression knob is
// empirically verified implement this and return true, and only while that knob
// is actually in effect for the invocation (an operator override that defeats the
// knob must report false so the gate fails closed rather than launching
// unneutralized).
type GateInstructionNeutralizer interface {
	NeutralizesGateInstructions() bool
}

// NeutralizesGateInstructions reports whether a (possibly wrapped) agent
// neutralizes the target repo's project agent-instruction files during a gate
// run. It fails closed: an adapter that does not implement the capability, a
// nil agent, or a wrapper any member of which does not neutralize, is reported
// as NOT neutralized.
func NeutralizesGateInstructions(a Agent) bool {
	if a == nil {
		return false
	}
	n, ok := a.(GateInstructionNeutralizer)
	return ok && n.NeutralizesGateInstructions()
}

// EnsureGateNeutralized fails closed when the agent that will run gate steps in
// the target checkout does not neutralize that checkout's project
// agent-instruction files. Callers must invoke it before launching any gate
// agent so an unverified harness is refused with a clear error rather than run
// unneutralized in the target checkout. Only codex, claude, pi, and acp:omp have
// a verified neutralization knob today.
func EnsureGateNeutralized(a Agent) error {
	if a == nil {
		return fmt.Errorf("no gate agent configured")
	}
	if NeutralizesGateInstructions(a) {
		return nil
	}
	return fmt.Errorf("gate agent %q does not neutralize the target repository's project "+
		"agent-instruction files (AGENTS.md/CLAUDE.md); refusing to launch it in the target "+
		"checkout. Only codex, claude, pi, and acp:omp have a verified neutralization knob (and only "+
		"when it is not overridden by agent_args_override or an acp_registry_overrides entry); set "+
		"'agent' to codex, claude, pi, or acp:omp in ~/.no-mistakes/config.yaml", a.Name())
}

// LifecycleEvent describes process-level activity for an agent invocation.
// The pipeline records these as step log lines and active-step heartbeats.
type LifecycleEvent struct {
	Agent   string
	Phase   string
	PID     int
	Message string
	// NextAgent names the agent a LifecyclePhaseQuotaSwitch event moves the
	// run to, so the executor can record the switch on the run's quota-routing
	// record without parsing the prose. Empty on every other phase.
	NextAgent string
}

// Result holds the output of an agent invocation.
type Result struct {
	// Output is structured JSON returned by the agent. Text-parsed fallback
	// results are validated before return, and optional fields may be
	// nullable there.
	Output json.RawMessage
	// Text is the raw text output.
	Text string
	// Usage tracks token consumption for the invocation.
	Usage         TokenUsage
	UsageReported bool
	// SessionID is the adapter-native session identity of this invocation
	// when the adapter reports one. Callers persist it to resume later.
	SessionID string
	// Resumed reports whether this invocation resumed opts.Session.ID.
	Resumed         bool
	ResumeRetryable *bool
	// Model is the model the adapter reported serving this invocation, when
	// available. Instrumentation records it, and eval replay validates it
	// against the requested candidate.
	Model string
	// ModelProvider is the provider that served the model (e.g. "openai",
	// "anthropic"), when the adapter can report it. Instrumentation records it
	// as telemetry; eval model identity matching deliberately ignores it.
	ModelProvider string
	// Provider is the adapter provider that served this invocation. It lets
	// fallback wrappers persist a session against the provider that minted it.
	Provider string
	// Metrics is the bounded per-invocation activity evidence the adapter
	// extracted from its event stream (round-trips, tool calls + categories,
	// subprocess wait time). Nil means the adapter reported nothing, which is
	// recorded as unknown (NULL) rather than a fabricated zero.
	Metrics *InvocationMetrics
	// CacheCreationReported reports whether Usage.CacheCreationTokens is a
	// meaningful value. Adapters whose provider does not surface cache-creation
	// cost (codex) leave it false so the field is recorded as unknown instead of
	// a fabricated zero.
	CacheCreationReported bool
	// SessionUsageCumulative reports that Usage accumulates across a resumed
	// durable session, so round N's counters include rounds 1..N-1. The pipeline
	// uses it to record correct per-round token deltas (see PerRoundTokens).
	SessionUsageCumulative bool
}

// TokenUsage tracks token consumption for an agent invocation.
type TokenUsage struct {
	InputTokens         int
	OutputTokens        int
	CacheReadTokens     int
	CacheCreationTokens int
	// ReasoningTokens is the output tokens the model spent on hidden reasoning,
	// when the provider reports it separately. Zero when not reported.
	ReasoningTokens int
	// ReasoningReported distinguishes a genuine zero from an adapter that does
	// not expose reasoning usage.
	ReasoningReported     bool
	Reported              bool
	CacheCreationReported bool
}

// InvocationWorkload is the bounded size of the change an invocation works
// over: changed files and net changed lines. It carries no paths or content.
type InvocationWorkload struct {
	Files int
	Lines int
}

// Options configures backend-specific agent construction behavior.
// ACPRegistryOverrides maps acpx target names, including first-class alias
// targets, to raw ACP agent commands.
type Options struct {
	ACPRegistryOverrides map[string]string
	Environment          runenv.Overlay
	// DisableProjectSettings, when true, asks a supported adapter (codex,
	// claude, pi, and the acp:omp target) to launch with the target repo's
	// project-level agent settings/instructions suppressed. It is the resolved,
	// trusted-only opt-out from config.Config; adapters without a verified
	// suppression knob ignore it and are refused separately by
	// EnsureGateNeutralized when the opt-out is on.
	DisableProjectSettings bool
	// Profile is the harness-neutral model/effort selection (see
	// internal/agentcfg). NewWithOptions maps it down to whatever mechanism the
	// named harness actually uses - injected argv flags for most CLIs, the
	// session-message body for opencode, acpx's own --model for ACP targets -
	// and refuses a knob the harness cannot express. A zero Profile leaves every
	// harness on its own defaults, which is what every configuration that
	// predates the common layer resolves to.
	Profile agentcfg.Profile
}

// resultFromUsage returns a Result carrying the adapter's parsed usage so a
// failed or cancelled invocation can still record honest token counts. Nil
// when the adapter did not report usage, which recording stores as unknown
// rather than a fabricated zero.
func resultFromUsage(usage TokenUsage) *Result {
	if !usage.Reported && !usage.CacheCreationReported {
		return nil
	}
	return &Result{
		Usage:                 usage,
		UsageReported:         usage.Reported,
		CacheCreationReported: usage.CacheCreationReported,
	}
}

// failedResult returns the Result a failed turn should carry: the adapter's
// parsed usage, plus the session the turn actually ran in. The served session
// justifies a Result on its own, because one that differs from the requested
// session is proof of a silent replacement whether or not the turn failed, and
// resultFromUsage returns nil when the adapter reported no usage at all.
func failedResult(usage TokenUsage, sessionID string) *Result {
	res := resultFromUsage(usage)
	if sessionID == "" {
		return res
	}
	if res == nil {
		res = &Result{}
	}
	res.SessionID = sessionID
	return res
}

func textResult(text string, usage TokenUsage) *Result {
	return &Result{
		Text:                  text,
		Usage:                 usage,
		UsageReported:         usage.Reported,
		CacheCreationReported: usage.CacheCreationReported,
	}
}

func finalizeTextResult(agentName, text string, schema json.RawMessage, usage TokenUsage) (*Result, error) {
	if text == "" {
		err := fmt.Errorf("%s returned no text output", agentName)
		if len(schema) > 0 {
			return resultFromUsage(usage), RejectStructuredOutput(err)
		}
		return resultFromUsage(usage), err
	}
	if len(schema) == 0 {
		return textResult(text, usage), nil
	}

	output, err := parseStructuredTextOutput(text, schema, strings.HasPrefix(agentName, "acp:"))
	if err != nil {
		return resultFromUsage(usage), RejectStructuredOutput(fmt.Errorf("%s output parse: %w (output snippet: %q)", agentName, err, outputSnippet(text)))
	}

	res := textResult(text, usage)
	res.Output = output
	return res, nil
}

// outputSnippet returns a trimmed, length-capped excerpt of agent output for
// inclusion in parse-failure errors. Without it, errors like "invalid
// character 'N'" are undiagnosable without separately capturing agent stdout.
func outputSnippet(text string) string {
	const max = 200
	trimmed := strings.TrimSpace(text)
	runes := []rune(trimmed)
	if len(runes) > max {
		return string(runes[:max]) + "…"
	}
	return trimmed
}

func parseStructuredTextOutput(text string, schema json.RawMessage, preferTerminal bool) (json.RawMessage, error) {
	validationSchema, err := textValidationSchema(schema)
	if err != nil {
		return nil, err
	}

	output, rawErr := parseStructuredCandidate([]byte(text), validationSchema)
	if rawErr == nil {
		return output, nil
	}

	closed, openCands := fencedJSONCandidates(text)

	var candidateErr error
	parseCandidates := func(cands []string) []json.RawMessage {
		var parsed []json.RawMessage
		for _, candidate := range cands {
			fenced, err := parseStructuredCandidate([]byte(candidate), validationSchema)
			if err == nil {
				parsed = append(parsed, fenced)
				continue
			}
			if candidateErr == nil {
				candidateErr = err
			}
		}
		return parsed
	}
	// Closed fences are the canonical structured-output shape and win over
	// open (unclosed, pi JSONL) candidates: prose that quotes ```json as an
	// inline example never shadows a real trailing block, and an unclosed
	// fence never competes with a closed one. Only when no closed fence
	// parses do we consult the open candidates.
	closedParsed := parseCandidates(closed)
	if len(closedParsed) > 1 {
		return nil, fmt.Errorf("multiple JSON code fences found in output")
	}
	openParsed := parseCandidates(openCands)
	if len(openParsed) > 1 {
		return nil, fmt.Errorf("multiple JSON code fences found in output")
	}

	var fenced json.RawMessage
	if len(closedParsed) == 1 {
		fenced = closedParsed[0]
	} else if len(openParsed) == 1 {
		fenced = openParsed[0]
	}

	bareParsed, bareErr := bareJSONObjects(text, validationSchema)
	if len(bareParsed) > 1 {
		if !preferTerminal {
			return nil, fmt.Errorf("multiple bare JSON objects found in output")
		}
		bareParsed = bareParsed[len(bareParsed)-1:]
	}
	if fenced != nil && len(bareParsed) == 1 {
		if !jsonEqual(fenced, bareParsed[0]) {
			return nil, fmt.Errorf("conflicting JSON candidates found in output")
		}
		return fenced, nil
	}
	if fenced != nil {
		return fenced, nil
	}
	if len(bareParsed) == 1 {
		return bareParsed[0], nil
	}
	if candidateErr == nil && bareErr != nil {
		candidateErr = bareErr
	}

	if candidateErr != nil {
		return nil, candidateErr
	}
	if _, err := decodeJSONValue([]byte(text)); err == nil {
		return nil, rawErr
	}

	trimmedText := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmedText, "{") {
		return nil, fmt.Errorf("ended its turn with prose instead of the required JSON object")
	}
	return nil, rawErr
}

func textValidationSchema(schema json.RawMessage) (json.RawMessage, error) {
	if len(schema) == 0 {
		return nil, nil
	}

	var value any
	if err := json.Unmarshal(schema, &value); err != nil {
		return nil, err
	}
	allowOptionalSchemaNulls(value)
	return json.Marshal(value)
}

// fencedJSONCandidates extracts JSON bodies from ```json ... ``` fences.
// Fence markers may appear anywhere in the text, including glued to the end
// of a preceding line (e.g. "...behavior.```json"), which is a shape real
// codex/GPT-5 output regularly produces.
//
// Candidates are split into two groups. closed holds bodies of fences with
// a matching closing fence (the canonical shape); open holds bodies of
// fences with no closing fence, where the body runs to the end of the text
// (the pi JSONL shape). The scan never stops at the first opener: an opener
// whose candidate spans unrelated prose (e.g. prose quoting ```json as an
// inline example) must not swallow a later, real fence block.
func fencedJSONCandidates(text string) (closed, open []string) {
	rest := text
	for {
		marker := strings.Index(rest, "```")
		if marker < 0 {
			return closed, open
		}
		contentStart, info := fenceContentStart(rest, marker)
		if !strings.EqualFold(strings.TrimSpace(info), "json") {
			// Not a JSON fence: skip it (or its whole block) and keep
			// scanning for a real opener.
			after := skipFenceBlock(rest[contentStart:])
			if after < 0 {
				after = 0
			}
			rest = rest[contentStart+after:]
			continue
		}
		body := rest[contentStart:]
		end, _ := indexJSONFenceClose(body)
		if end < 0 {
			// No closing fence: the JSON body runs to the end of the output
			// (pi JSONL shape). Take everything after the opener as an open
			// candidate; parseStructuredCandidate validates it later and
			// only adopts it when it is actually valid JSON.
			open = append(open, body)
			return closed, open
		}
		closed = append(closed, body[:end])
		// Resume after the opener marker, not after this candidate's closing
		// fence: an unvalidated candidate may span unrelated text, and a
		// later real block must still be discovered on its own.
		rest = rest[marker+3:]
	}
}

// fenceContentStart returns the byte offset where a fence's content begins
// (immediately after the info token and any following newline) plus the
// parsed info token itself.
func fenceContentStart(text string, fenceStart int) (int, string) {
	after := text[fenceStart+3:]
	lineEnd := strings.IndexByte(after, '\n')
	if lineEnd >= 0 {
		after = after[:lineEnd]
	}
	info, rest := fenceInfoToken(after)
	start := fenceStart + 3 + rest
	if start < len(text) && text[start] == '\n' {
		start++
	}
	return start, info
}

// fenceInfoToken returns the leading info token of a fence line (the part
// after ```) together with its end offset within s. The token is a word
// made of letters/digits/`-`/`_`; anything else (whitespace, `{`, `[`, …)
// terminates it. This tolerates ```json glued directly to a JSON body on
// the same line (e.g. ```json{"findings":[]}) — a shape real pi JSONL
// streams produce when content blocks are concatenated without separators.
func fenceInfoToken(s string) (string, int) {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	start := i
	for i < len(s) {
		c := s[i]
		isWord := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_'
		if !isWord {
			break
		}
		i++
	}
	return s[start:i], i
}

func skipFenceBlock(text string) int {
	depth := 1
	for lineStart := 0; lineStart < len(text); {
		lineEnd := strings.IndexByte(text[lineStart:], '\n')
		if lineEnd < 0 {
			lineEnd = len(text)
		} else {
			lineEnd += lineStart
		}
		line := text[lineStart:lineEnd]
		trimmed := strings.TrimLeft(line, " \t")
		if strings.HasPrefix(trimmed, "```") {
			if strings.TrimSpace(trimmed[3:]) == "" {
				depth--
				if depth == 0 {
					return lineStart + (len(line) - len(trimmed)) + 3
				}
			} else {
				depth++
			}
		}
		if lineEnd == len(text) {
			break
		}
		lineStart = lineEnd + 1
	}
	return -1
}

func indexJSONFenceClose(text string) (int, int) {
	for lineStart := 0; lineStart < len(text); {
		lineEnd := strings.IndexByte(text[lineStart:], '\n')
		if lineEnd < 0 {
			lineEnd = len(text)
		} else {
			lineEnd += lineStart
		}
		line := text[lineStart:lineEnd]
		trimmed := strings.TrimLeft(line, " \t")
		if strings.HasPrefix(trimmed, "```") {
			indent := len(line) - len(trimmed)
			return lineStart, lineStart + indent + 3
		}
		if lineEnd == len(text) {
			break
		}
		lineStart = lineEnd + 1
	}
	trimmed := strings.TrimRight(text, " \t\r\n")
	if strings.HasSuffix(trimmed, "```") {
		return len(trimmed) - 3, len(trimmed)
	}
	return -1, -1
}

// bareObject is one balanced {...} span found outside code fences, with the
// schema-validated object (nil when the span failed validation) and its byte
// span.
type bareObject struct {
	obj        json.RawMessage
	raw        []byte
	startIndex int
	endIndex   int
}

// bareJSONObjects scans text for balanced {...} substrings outside code fences
// that parse as JSON and validate against the schema. Only concluding objects
// are candidates; an incidental object followed by substantive prose is not a
// verdict, and provider protocol residue after a complete object is. A
// concluding run of adjacent value-identical objects collapses to that single
// object (see identicalConcludingBareObjects). A single answer split across
// adjacent objects - nothing between them but whitespace or a single comma -
// is returned as their union when their keys are disjoint and the union
// validates (see fuseAdjacentBareObjects).
func bareJSONObjects(text string, schema json.RawMessage) ([]json.RawMessage, error) {
	var valid []bareObject
	var objects []bareObject
	var lastErr error
	for i := 0; i < len(text); i++ {
		if strings.HasPrefix(text[i:], "```") {
			contentStart, _ := fenceContentStart(text, i)
			next := skipFenceBlock(text[contentStart:])
			if next < 0 {
				// An unpaired fence marker (e.g. ```json quoted inside prose)
				// must not abort the scan of the whole output; skip the marker
				// itself and keep looking for a bare object.
				i += 2
				continue
			}
			i = contentStart + next - 1
			continue
		}
		if text[i] != '{' {
			continue
		}
		end, ok := scanBalancedObject(text, i)
		if !ok {
			continue
		}
		candidate := text[i:end]
		entry := bareObject{raw: []byte(candidate), startIndex: i, endIndex: end}
		obj, err := parseStructuredCandidate([]byte(candidate), schema)
		if err == nil {
			entry.obj = obj
			valid = append(valid, entry)
			lastErr = nil
		} else if lastErr == nil {
			lastErr = err
		}
		objects = append(objects, entry)
		i = end - 1
	}
	if len(valid) > 1 {
		if identicalConcludingBareObjects(text, valid) {
			return []json.RawMessage{valid[0].obj}, nil
		}
		parsed := make([]json.RawMessage, 0, len(valid))
		for _, candidate := range valid {
			parsed = append(parsed, candidate.obj)
		}
		return parsed, nil
	}
	if len(valid) == 1 && trailingNonJSONResidue(text[valid[0].endIndex:]) {
		return []json.RawMessage{valid[0].obj}, nil
	}
	if len(valid) == 0 {
		fused, err := fuseAdjacentBareObjects(text, objects, schema)
		if err != nil {
			return nil, err
		}
		if fused != nil {
			return []json.RawMessage{fused}, nil
		}
	}
	return nil, lastErr
}

// identicalConcludingBareObjects reports whether valid is a concluding run of
// adjacent, value-identical bare objects. Adjacent uses the same separator rule
// as fuseAdjacentBareObjects (whitespace or a single comma), and concluding
// uses the same trailingNonJSONResidue check as a single bare object.
func identicalConcludingBareObjects(text string, valid []bareObject) bool {
	if len(valid) < 2 || !trailingNonJSONResidue(text[valid[len(valid)-1].endIndex:]) {
		return false
	}
	for i := 1; i < len(valid); i++ {
		if !isBareObjectSeparator(text[valid[i-1].endIndex:valid[i].startIndex]) {
			return false
		}
		if !jsonEqual(valid[0].obj, valid[i].obj) {
			return false
		}
	}
	return true
}

// trailingNonJSONResidue reports whether rest - the text following a single
// schema-valid bare object - is provider protocol residue rather than a second
// structured answer or a prose continuation. Providers occasionally append
// stray closing tool-call delimiters after a complete JSON object (DeepSeek's
// DSML markers with full-width separators are the observed case). A prose
// sentence, or anything containing another JSON object or a code fence, is
// never treated as residue.
func trailingNonJSONResidue(rest string) bool {
	trimmed := strings.TrimSpace(rest)
	if trimmed == "" {
		return true
	}
	if strings.Contains(rest, "{") || strings.Contains(rest, "```") {
		return false
	}
	for _, token := range strings.Fields(trimmed) {
		if isProtocolResidueToken(token) {
			continue
		}
		return false
	}
	return true
}

// isProtocolResidueToken accepts one whitespace-delimited piece of provider
// tool-protocol residue: markup whose text outside its tags carries no letters
// or digits, such as a closing delimiter </invoke> or </parameter> (optionally
// carrying DeepSeek's full-width DSML separators), or a run of punctuation with
// no letters or digits at all, such as a stray closing brace. Markup that wraps
// real content - <b>note</b>, 1<2>0 - and every ordinary prose word is not
// residue, so a prose continuation is still rejected.
func isProtocolResidueToken(token string) bool {
	rest, sawTag := stripMarkupTags(token)
	if !sawTag {
		return !containsAlphanumeric(token)
	}
	return !containsAlphanumeric(rest)
}

// stripMarkupTags removes every <...> span from token and reports whether it
// found at least one.
func stripMarkupTags(token string) (string, bool) {
	var rest strings.Builder
	sawTag := false
	for i := 0; i < len(token); {
		if token[i] == '<' {
			if end := strings.IndexByte(token[i:], '>'); end >= 0 {
				sawTag = true
				i += end + 1
				continue
			}
		}
		rest.WriteByte(token[i])
		i++
	}
	return rest.String(), sawTag
}

func containsAlphanumeric(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsDigit(r)
	})
}

// errSplitBareObjects marks a split answer whose adjacent objects have disjoint
// keys but still do not validate once merged (the model left the answer
// incomplete). It is deliberately distinct from a generic schema error so the
// retry classifier can retry it: the step's real work is done and only the
// final text shape is wrong.
var errSplitBareObjects = errors.New("split bare JSON objects could not be fused into one valid object")

// errDuplicateBareObjectKey marks adjacent bare objects that share a top-level
// key. That is competing values for one field rather than halves of one answer,
// so it stays terminal and is never retried.
var errDuplicateBareObjectKey = errors.New("adjacent bare JSON objects share a top-level key")

// fuseAdjacentBareObjects merges runs of adjacent top-level objects whose keys
// are disjoint, returning the merged object when it validates against the full
// schema. Models sometimes split one structured answer across two objects (for
// example {"findings":...} then {"risk_level":...}); each half fails
// validation alone while the union satisfies it. Adjacent means nothing
// separates the objects but whitespace or a single comma, and no key may repeat
// across the run, so two competing verdicts embedded in prose are never fused.
// A run counts only when it is concluding, on the same rule as the
// single-object path: anything other than protocol residue after the run means
// the objects were quoted mid-answer, not answered. A concluding run that
// cannot be fused reports errSplitBareObjects rather than the generic schema
// error. A run whose keys repeat is competing values, not a recoverable split,
// and falls through to the generic schema error so it stays terminal.
func fuseAdjacentBareObjects(text string, objects []bareObject, schema json.RawMessage) (json.RawMessage, error) {
	for i := 0; i < len(objects); {
		j := i
		for j+1 < len(objects) && isBareObjectSeparator(text[objects[j].endIndex:objects[j+1].startIndex]) {
			j++
		}
		if j > i && trailingNonJSONResidue(text[objects[j].endIndex:]) {
			fused, err := fuseBareObjects(objects[i:j+1], schema)
			if err == nil {
				return fused, nil
			}
			if errors.Is(err, errSplitBareObjects) {
				return nil, errSplitBareObjects
			}
			// Competing values for one key, or a span that is not a JSON object
			// at all: not a recoverable split, so fall through to the generic
			// schema error and stay terminal.
			return nil, nil
		}
		i = j + 1
	}
	return nil, nil
}

// isBareObjectSeparator reports whether the text between two bare objects marks
// them as halves of one split answer rather than separate statements: nothing
// but whitespace, or a single comma.
func isBareObjectSeparator(gap string) bool {
	trimmed := strings.TrimSpace(gap)
	return trimmed == "" || trimmed == ","
}

func fuseBareObjects(objects []bareObject, schema json.RawMessage) (json.RawMessage, error) {
	merged := make(map[string]json.RawMessage)
	for _, object := range objects {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(object.raw, &fields); err != nil {
			return nil, err
		}
		for key, value := range fields {
			if _, exists := merged[key]; exists {
				return nil, errDuplicateBareObjectKey
			}
			merged[key] = value
		}
	}
	fused, err := json.Marshal(merged)
	if err != nil {
		return nil, err
	}
	out, err := parseStructuredCandidate(fused, schema)
	if err != nil {
		return nil, errSplitBareObjects
	}
	return out, nil
}

func jsonEqual(a, b json.RawMessage) bool {
	if bytes.Equal(bytes.TrimSpace(a), bytes.TrimSpace(b)) {
		return true
	}
	valA, err := decodeJSONValue(a)
	if err != nil {
		return false
	}
	valB, err := decodeJSONValue(b)
	if err != nil {
		return false
	}
	return jsonValuesEqual(valA, valB)
}

func jsonValuesEqual(a, b any) bool {
	switch valueA := a.(type) {
	case json.Number:
		valueB, ok := b.(json.Number)
		if !ok {
			return false
		}
		return jsonNumbersEqual(valueA, valueB)
	case map[string]any:
		valueB, ok := b.(map[string]any)
		if !ok || len(valueA) != len(valueB) {
			return false
		}
		for key, childA := range valueA {
			childB, ok := valueB[key]
			if !ok || !jsonValuesEqual(childA, childB) {
				return false
			}
		}
		return true
	case []any:
		valueB, ok := b.([]any)
		if !ok || len(valueA) != len(valueB) {
			return false
		}
		for i := range valueA {
			if !jsonValuesEqual(valueA[i], valueB[i]) {
				return false
			}
		}
		return true
	default:
		return reflect.DeepEqual(a, b)
	}
}

type jsonDecimal struct {
	negative bool
	digits   string
	power    *big.Int
}

func jsonNumbersEqual(a, b json.Number) bool {
	decimalA, ok := parseJSONDecimal(a)
	if !ok {
		return false
	}
	decimalB, ok := parseJSONDecimal(b)
	if !ok {
		return false
	}
	if decimalA.digits == "" || decimalB.digits == "" {
		return decimalA.digits == decimalB.digits
	}
	if decimalA.negative != decimalB.negative {
		return false
	}

	orderA := decimalOrder(decimalA)
	orderB := decimalOrder(decimalB)
	if orderA.Cmp(orderB) != 0 {
		return false
	}

	maxDigits := len(decimalA.digits)
	if len(decimalB.digits) > maxDigits {
		maxDigits = len(decimalB.digits)
	}
	for i := 0; i < maxDigits; i++ {
		digitA, digitB := byte('0'), byte('0')
		if i < len(decimalA.digits) {
			digitA = decimalA.digits[i]
		}
		if i < len(decimalB.digits) {
			digitB = decimalB.digits[i]
		}
		if digitA != digitB {
			return false
		}
	}
	return true
}

func parseJSONDecimal(number json.Number) (jsonDecimal, bool) {
	raw := number.String()
	negative := strings.HasPrefix(raw, "-")
	if negative {
		raw = raw[1:]
	}

	exponent := new(big.Int)
	mantissa := raw
	if exponentIndex := strings.IndexAny(raw, "eE"); exponentIndex >= 0 {
		mantissa = raw[:exponentIndex]
		exponentText := raw[exponentIndex+1:]
		if strings.HasPrefix(exponentText, "+") {
			exponentText = exponentText[1:]
		}
		if exponentText == "" {
			return jsonDecimal{}, false
		}
		if _, ok := exponent.SetString(exponentText, 10); !ok {
			return jsonDecimal{}, false
		}
	}

	fractionalPart := ""
	if dotIndex := strings.IndexByte(mantissa, '.'); dotIndex >= 0 {
		fractionalPart = mantissa[dotIndex+1:]
		mantissa = mantissa[:dotIndex] + fractionalPart
	}

	digits := strings.TrimLeft(mantissa, "0")
	if digits == "" {
		return jsonDecimal{}, true
	}
	trimmedDigits := strings.TrimRight(digits, "0")
	trailingZeros := len(digits) - len(trimmedDigits)
	power := new(big.Int).Sub(exponent, big.NewInt(int64(len(fractionalPart))))
	power.Add(power, big.NewInt(int64(trailingZeros)))
	return jsonDecimal{negative: negative, digits: trimmedDigits, power: power}, true
}

func decimalOrder(decimal jsonDecimal) *big.Int {
	order := new(big.Int).Set(decimal.power)
	return order.Add(order, big.NewInt(int64(len(decimal.digits))))
}

// scanBalancedObject returns the exclusive end index of a brace-balanced
// substring starting at text[start] == '{', or (0, false) if no balanced
// closing brace exists. It respects JSON string literals so braces inside
// strings do not affect the depth count.
func scanBalancedObject(text string, start int) (int, bool) {
	depth := 0
	inString := false
	escape := false
	for i := start; i < len(text); i++ {
		c := text[i]
		if inString {
			if escape {
				escape = false
				continue
			}
			switch c {
			case '\\':
				escape = true
			case '"':
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i + 1, true
			}
		}
	}
	return 0, false
}

func parseStructuredCandidate(candidate, schema []byte) (json.RawMessage, error) {
	var output json.RawMessage
	if err := json.Unmarshal(candidate, &output); err != nil {
		return nil, err
	}
	if err := validateStructuredOutput(output, schema); err != nil {
		return nil, err
	}
	return output, nil
}

func validateStructuredOutput(output, schema json.RawMessage) error {
	if len(schema) == 0 {
		return nil
	}

	var parsedSchema any
	if err := json.Unmarshal(schema, &parsedSchema); err != nil {
		return err
	}

	value, err := decodeJSONValue(output)
	if err != nil {
		return err
	}

	if err := validateJSONValue(value, parsedSchema, "", ""); err != nil {
		return fmt.Errorf("JSON output %w", err)
	}
	return nil
}

func allowOptionalSchemaNulls(value any) {
	schema, ok := value.(map[string]any)
	if !ok {
		return
	}

	required := requiredSet(schema)
	if properties, ok := schema["properties"].(map[string]any); ok {
		for name, property := range properties {
			allowOptionalSchemaNulls(property)
			if !required[name] {
				allowSchemaNull(property)
			}
		}
	}
	if items, ok := schema["items"]; ok {
		allowOptionalSchemaNulls(items)
	}
}

func decodeJSONValue(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, err
	}
	if err := dec.Decode(&struct{}{}); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return value, nil
}

// SchemaViolation is a structured output's rejection by the requested schema.
// Field names the schema field that failed as a dotted path without array
// indices (so the same field fails under one name whichever array element
// carried it); it is empty when the failure is the whole output's own type.
type SchemaViolation struct {
	Field   string
	Message string
}

func (e *SchemaViolation) Error() string { return e.Message }

func schemaViolation(field, format string, args ...any) error {
	return &SchemaViolation{Field: field, Message: fmt.Sprintf(format, args...)}
}

func validateJSONValue(value, schema any, path, field string) error {
	schemaMap, ok := schema.(map[string]any)
	if !ok {
		return nil
	}

	if enum, ok := schemaMap["enum"].([]any); ok && !matchesEnum(value, enum) {
		return schemaViolation(field, "%smust match one of the allowed values", formatJSONPath(path))
	}

	if types, ok := schemaTypes(schemaMap); ok && !matchesAnyType(value, types) {
		return schemaViolation(field, "%smust be %s", formatJSONPath(path), strings.Join(types, " or "))
	}

	if object, ok := value.(map[string]any); ok {
		if err := validateJSONObject(object, schemaMap, path, field); err != nil {
			return err
		}
	}
	if array, ok := value.([]any); ok {
		if err := validateJSONArray(array, schemaMap, path, field); err != nil {
			return err
		}
	}
	return nil
}

func validateJSONObject(object map[string]any, schema map[string]any, path, field string) error {
	required := stringSlice(schema["required"])
	for _, key := range required {
		if _, ok := object[key]; !ok {
			return schemaViolation(joinJSONPath(field, key), "%smissing required field %q", formatJSONPath(path), key)
		}
	}

	// Keys are checked in sorted order so the same output always reports the
	// same violation; map order would let an unchanged retry name a different
	// field and read as a distinct failure.
	properties, _ := schema["properties"].(map[string]any)
	if additional, ok := schema["additionalProperties"].(bool); ok && !additional {
		for _, key := range slices.Sorted(maps.Keys(object)) {
			if _, ok := properties[key]; !ok {
				return schemaViolation(joinJSONPath(field, key), "%scontains unknown field %q", formatJSONPath(path), key)
			}
		}
	}

	for _, key := range slices.Sorted(maps.Keys(properties)) {
		child, ok := object[key]
		if !ok {
			continue
		}
		if err := validateJSONValue(child, properties[key], joinJSONPath(path, key), joinJSONPath(field, key)); err != nil {
			return err
		}
	}
	return nil
}

func validateJSONArray(array []any, schema map[string]any, path, field string) error {
	itemsSchema, ok := schema["items"]
	if !ok {
		return nil
	}
	for i, item := range array {
		if err := validateJSONValue(item, itemsSchema, fmt.Sprintf("%s[%d]", path, i), field); err != nil {
			return err
		}
	}
	return nil
}

func schemaTypes(schema map[string]any) ([]string, bool) {
	switch raw := schema["type"].(type) {
	case string:
		return []string{raw}, true
	case []any:
		types := stringSlice(raw)
		return types, len(types) > 0
	default:
		return nil, false
	}
}

func stringSlice(raw any) []string {
	items, ok := raw.([]any)
	if !ok {
		if single, ok := raw.([]string); ok {
			return single
		}
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		str, ok := item.(string)
		if !ok {
			continue
		}
		out = append(out, str)
	}
	return out
}

func matchesAnyType(value any, types []string) bool {
	for _, typ := range types {
		if matchesType(value, typ) {
			return true
		}
	}
	return false
}

func matchesType(value any, typ string) bool {
	switch typ {
	case "object":
		_, ok := value.(map[string]any)
		return ok
	case "array":
		_, ok := value.([]any)
		return ok
	case "string":
		_, ok := value.(string)
		return ok
	case "integer":
		number, ok := value.(json.Number)
		return ok && isJSONInteger(number)
	case "number":
		_, ok := value.(json.Number)
		return ok
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "null":
		return value == nil
	default:
		return true
	}
}

func isJSONInteger(number json.Number) bool {
	_, err := number.Int64()
	return err == nil
}

func matchesEnum(value any, allowed []any) bool {
	valueJSON, err := json.Marshal(value)
	if err != nil {
		return false
	}
	for _, candidate := range allowed {
		candidateJSON, err := json.Marshal(candidate)
		if err != nil {
			continue
		}
		if bytes.Equal(valueJSON, candidateJSON) {
			return true
		}
	}
	return false
}

func joinJSONPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func formatJSONPath(path string) string {
	if path == "" {
		return ""
	}
	return path + " "
}

// Total returns input + output tokens (the billing-relevant total).
func (u TokenUsage) Total() int {
	return u.InputTokens + u.OutputTokens
}

// Add accumulates another usage into this one.
func (u *TokenUsage) Add(other TokenUsage) {
	u.InputTokens += other.InputTokens
	u.OutputTokens += other.OutputTokens
	u.CacheReadTokens += other.CacheReadTokens
	u.CacheCreationTokens += other.CacheCreationTokens
	u.ReasoningTokens += other.ReasoningTokens
	u.ReasoningReported = u.ReasoningReported || other.ReasoningReported
	u.Reported = u.Reported || other.Reported
	u.CacheCreationReported = u.CacheCreationReported || other.CacheCreationReported
}

// New creates an agent by name with the given binary path.
// For native agents, extraArgs are user CLI flags from agent_args_override that
// are injected into the underlying tool's argv ahead of no-mistakes' managed flags.
// ACP agents and aliases ignore extraArgs; use NewWithOptions to provide
// registry overrides and the harness-neutral model/effort Profile.
func New(name types.AgentName, bin string, extraArgs []string) (Agent, error) {
	return NewWithOptions(name, bin, extraArgs, Options{})
}

// NewWithOptions creates an agent by name with additional backend-specific options.
func NewWithOptions(name types.AgentName, bin string, extraArgs []string, opts Options) (Agent, error) {
	// Fail closed on a knob this harness cannot express. Config load performs
	// the same check, but this is the funnel every caller reaches - including
	// eval replay and programmatic callers that build a profile directly - so a
	// run can never report a model or effort it did not actually use.
	if err := agentcfg.Validate(name, opts.Profile); err != nil {
		return nil, err
	}
	if target, ok := types.ACPTargetFor(name); ok {
		rawCommand := types.ACPRawCommand(target, opts.ACPRegistryOverrides)
		return &acpxAgent{bin: bin, target: target, rawCommand: rawCommand, model: opts.Profile.Model, disableProjectSettings: opts.DisableProjectSettings, subprocessContext: newSubprocessContext(opts.Environment)}, nil
	}
	// Mapped flags follow the operator's raw agent_args_override flags, so they
	// still precede no-mistakes' managed flags in every adapter's argv. A knob
	// the raw args already pin natively is not emitted at all (see agentcfg),
	// which is what keeps pre-existing configurations byte-identical.
	if mapped := agentcfg.NativeArgs(name, opts.Profile, extraArgs); len(mapped) > 0 {
		merged := make([]string, 0, len(extraArgs)+len(mapped))
		merged = append(merged, extraArgs...)
		merged = append(merged, mapped...)
		extraArgs = merged
	}
	switch name {
	case types.AgentClaude:
		return &claudeAgent{bin: bin, extraArgs: extraArgs, disableProjectSettings: opts.DisableProjectSettings, subprocessContext: newSubprocessContext(opts.Environment)}, nil
	case types.AgentCodex:
		return &codexAgent{bin: bin, extraArgs: extraArgs, disableProjectSettings: opts.DisableProjectSettings, subprocessContext: newSubprocessContext(opts.Environment)}, nil
	case types.AgentGrok:
		return &grokAgent{bin: bin, extraArgs: extraArgs, disableProjectSettings: opts.DisableProjectSettings, subprocessContext: newSubprocessContext(opts.Environment)}, nil
	case types.AgentRovoDev:
		return &rovodevAgent{bin: bin, extraArgs: extraArgs, subprocessContext: newSubprocessContext(opts.Environment)}, nil
	case types.AgentOpenCode:
		return &opencodeAgent{bin: bin, extraArgs: extraArgs, profile: opts.Profile, subprocessContext: newSubprocessContext(opts.Environment)}, nil
	case types.AgentPi:
		return &piAgent{
			bin:                    bin,
			extraArgs:              extraArgs,
			disableProjectSettings: opts.DisableProjectSettings,
			subprocessContext:      newSubprocessContext(opts.Environment),
		}, nil
	case types.AgentCopilot:
		return &copilotAgent{bin: bin, extraArgs: extraArgs, subprocessContext: newSubprocessContext(opts.Environment)}, nil
	case types.AgentAntigravity:
		return &antigravityAgent{bin: bin, extraArgs: extraArgs, subprocessContext: newSubprocessContext(opts.Environment)}, nil
	default:
		return nil, fmt.Errorf("unknown agent %q; valid options: auto, claude, codex, grok, rovodev, opencode, pi, copilot, cursor, devin, antigravity, acp:<target> (set 'agent' in ~/.no-mistakes/config.yaml)", name)
	}
}

// NewNoop returns an agent that does nothing. Used for demo mode where
// mock steps handle all logic without calling a real agent.
func NewNoop() Agent { return &noopAgent{} }

type noopAgent struct{}

func (n *noopAgent) Name() string                                      { return "noop" }
func (n *noopAgent) Run(_ context.Context, _ RunOpts) (*Result, error) { return &Result{}, nil }
func (n *noopAgent) Close() error                                      { return nil }
