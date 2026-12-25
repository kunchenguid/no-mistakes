package types

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
)

// RunStatus represents the lifecycle state of a pipeline run.
type RunStatus string

const (
	RunPending   RunStatus = "pending"
	RunRunning   RunStatus = "running"
	RunCompleted RunStatus = "completed"
	RunFailed    RunStatus = "failed"
	RunCancelled RunStatus = "cancelled"
	// RunChecksPassed means the run reached its validation verdict and finished
	// with every CI check green (or a trusted no_ci declaration) while the PR
	// was still open. It is a success, distinct from RunCompleted so a caller
	// can tell "checks passed, waiting on a human merge decision" apart from
	// "the PR merged or closed"; the merge itself is never observed by this
	// run, because the gate does not own the merge decision.
	RunChecksPassed RunStatus = "checks_passed"
	// RunHandedOff means the operator ended green CI monitoring for human review.
	// The PR remains open; this does not imply that it was merged.
	RunHandedOff RunStatus = "handed_off"
	// RunCIMonitorInterrupted means the daemon restarted while babysitting an
	// already-created PR. The PR remains intact, so this is not a pipeline
	// failure.
	RunCIMonitorInterrupted RunStatus = "ci_monitor_interrupted"
)

const (
	// StepErrorAbortedByUser is the error a step records when an operator
	// aborts it at its approval gate. A reason, when given, follows it after
	// ": " (see UserAbortStepError).
	StepErrorAbortedByUser = "aborted by user"

	RunCancelReasonAbortedByUser  = "cancelled: aborted by user"
	RunCancelReasonSuperseded     = "cancelled: superseded by new push"
	RunCIMonitorInterruptedReason = "ci monitor interrupted by daemon restart; PR remains open"

	// RunCancelReasonAwaitingAgentTimeout is recorded when a run parked at a
	// gate outlived the opt-in worktree.awaiting_agent_ttl with no response.
	RunCancelReasonAwaitingAgentTimeout = "cancelled: awaiting_agent_timeout"
)

// UserAbortStepError returns the error recorded on a step an operator aborted
// at its gate, with their reason when one was given.
func UserAbortStepError(reason string) string {
	if reason = strings.TrimSpace(reason); reason != "" {
		return StepErrorAbortedByUser + ": " + reason
	}
	return StepErrorAbortedByUser
}

// IsUserAbortStepError reports whether a step error records an operator's gate
// abort, with or without a reason.
func IsUserAbortStepError(stepError string) bool {
	return stepError == StepErrorAbortedByUser || strings.HasPrefix(stepError, StepErrorAbortedByUser+": ")
}

// Terminal reports whether the run has reached a final state the daemon will
// never advance further. This is the single source of truth for "is this run
// terminal": every enumeration of terminal statuses (branchsync custody
// recovery, the axi drive outcome check, the e2e harness wait loop) routes
// through it so a newly added terminal status can never drift out of sync.
// RunCIMonitorInterrupted is terminal - the daemon restarted mid-CI-monitor
// and the run is never resumed (issue #361) - so it must classify exactly like
// completed/failed/cancelled/handed_off. RunChecksPassed is terminal for the same kind of
// reason: the monitor stopped on a green head and the run is never resumed, so
// the merge it stopped waiting for cannot move it again.
func (s RunStatus) Terminal() bool {
	switch s {
	case RunCompleted, RunFailed, RunCancelled, RunChecksPassed, RunCIMonitorInterrupted, RunHandedOff:
		return true
	default:
		return false
	}
}

// StepName identifies a pipeline step.
type StepName string

const (
	StepIntent   StepName = "intent"
	StepRebase   StepName = "rebase"
	StepReview   StepName = "review"
	StepTest     StepName = "test"
	StepDocument StepName = "document"
	StepLint     StepName = "lint"
	StepPush     StepName = "push"
	StepPR       StepName = "pr"
	StepCI       StepName = "ci"
)

func normalizeStepName(s StepName) StepName {
	if s == "babysit" {
		return StepCI
	}
	return s
}

func (s *StepName) UnmarshalJSON(data []byte) error {
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*s = normalizeStepName(StepName(raw))
	return nil
}

func (s *StepName) Scan(src any) error {
	switch v := src.(type) {
	case string:
		*s = normalizeStepName(StepName(v))
		return nil
	case []byte:
		*s = normalizeStepName(StepName(v))
		return nil
	case nil:
		*s = ""
		return nil
	default:
		return fmt.Errorf("scan StepName from %T", src)
	}
}

func (s StepName) Value() (driver.Value, error) {
	return string(s), nil
}

// StepOrder returns the fixed execution order for a step (1-indexed).
// A custom gate shares its anchor's order: it runs immediately after that core
// step, and a restart that resets from the anchor must reset the gate with it.
func (s StepName) Order() int {
	if anchor, ok := s.CustomGateAnchor(); ok {
		return anchor.Order()
	}
	switch s {
	case StepIntent:
		return 1
	case StepRebase:
		return 2
	case StepReview:
		return 3
	case StepTest:
		return 4
	case StepDocument:
		return 5
	case StepLint:
		return 6
	case StepPush:
		return 7
	case StepPR:
		return 8
	case StepCI:
		return 9
	default:
		return 0
	}
}

// AllSteps returns all core pipeline steps in execution order.
func AllSteps() []StepName {
	return []StepName{StepIntent, StepRebase, StepReview, StepTest, StepDocument, StepLint, StepPush, StepPR, StepCI}
}

func (s StepName) IsCustomGateAnchor() bool {
	switch s {
	case StepRebase, StepReview, StepTest, StepDocument, StepLint:
		return true
	default:
		return false
	}
}

func CustomGateAnchors() []StepName {
	anchors := make([]StepName, 0, 5)
	for _, step := range AllSteps() {
		if step.IsCustomGateAnchor() {
			anchors = append(anchors, step)
		}
	}
	return anchors
}

// CustomGateStepPrefix marks a step name as a repository-declared extra gate
// rather than one of the fixed core steps, and CustomGateStepSeparator joins
// the encoded anchor to the gate's label.
//
// The separator is '.' rather than ':' because a step name is used verbatim as
// a filename: the executor derives each step's log path from it, and Win32
// parses '<name>:<stream>:<type>' as an NTFS alternate data stream, so a
// colon-bearing name fails to open on Windows and takes the whole run down
// with it. '.' is a legal filename character on every supported platform, and
// neither a core step name nor a well-formed gate label can contain one, so
// the encoding stays reversible.
const (
	CustomGateStepPrefix    = "gate."
	CustomGateStepSeparator = "."
)

// MaxCustomGateLabelLen bounds a gate label so the derived step name stays a
// short, valid filename and a compact entry in the step tables, the PR body,
// and the attestation payload.
const MaxCustomGateLabelLen = 40

// ValidCustomGateLabel reports whether label is a well-formed gate label:
// non-empty, at most MaxCustomGateLabelLen bytes, and lowercase letters,
// digits, and inner hyphens only.
//
// This is the single owner of that syntax, because it is what makes a gate
// step name safe to join onto a path. Both the config that mints gate names
// and CustomGateAnchor, which decides whether an arbitrary string IS a gate
// step, answer from here, so a name that reports true for IsCustomGate can
// never carry a separator or a traversal segment into a log path.
func ValidCustomGateLabel(label string) bool {
	if label == "" || len(label) > MaxCustomGateLabelLen {
		return false
	}
	for i, r := range label {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case r == '-' && i > 0 && i < len(label)-1:
		default:
			return false
		}
	}
	return true
}

// CustomGateStepName encodes a gate's anchor into its step name so Order can
// place the gate without consulting the configuration that declared it.
func CustomGateStepName(anchor StepName, name string) StepName {
	return StepName(CustomGateStepPrefix + string(anchor) + CustomGateStepSeparator + name)
}

// decodeCustomGate reverses CustomGateStepName and is the single owner of that
// decoding: IsCustomGate, CustomGateAnchor, and CustomGateLabel all answer from
// here, so the separator handling lives in one place and the three can never
// disagree about whether a name is a gate. It reports false for a core step,
// and for any name whose encoded anchor is not allowed or whose label is not
// well-formed, so a malformed name can never be ordered, or turned into a log
// path, as if it were valid.
func decodeCustomGate(s StepName) (StepName, string, bool) {
	rest, ok := strings.CutPrefix(string(s), CustomGateStepPrefix)
	if !ok {
		return "", "", false
	}
	anchor, label, ok := strings.Cut(rest, CustomGateStepSeparator)
	if !ok || !ValidCustomGateLabel(label) {
		return "", "", false
	}
	if !StepName(anchor).IsCustomGateAnchor() {
		return "", "", false
	}
	return StepName(anchor), label, true
}

// IsCustomGate reports whether the step is a repository-declared extra gate.
func (s StepName) IsCustomGate() bool {
	_, _, ok := decodeCustomGate(s)
	return ok
}

// CustomGateAnchor returns the core step a custom gate runs after.
func (s StepName) CustomGateAnchor() (StepName, bool) {
	anchor, _, ok := decodeCustomGate(s)
	return anchor, ok
}

// CustomGateLabel returns the repository-declared name of a custom gate, or
// empty for a core step or a malformed gate name.
func (s StepName) CustomGateLabel() string {
	_, label, _ := decodeCustomGate(s)
	return label
}

// IsCoreStepName reports whether the name is one of the fixed core steps.
func IsCoreStepName(s StepName) bool {
	for _, step := range AllSteps() {
		if step == s {
			return true
		}
	}
	return false
}

// StepStatus represents the lifecycle state of a pipeline step.
type StepStatus string

const (
	StepStatusPending          StepStatus = "pending"
	StepStatusRunning          StepStatus = "running"
	StepStatusAwaitingApproval StepStatus = "awaiting_approval"
	StepStatusFixing           StepStatus = "fixing"
	StepStatusFixReview        StepStatus = "fix_review"
	StepStatusCompleted        StepStatus = "completed"
	StepStatusSkipped          StepStatus = "skipped"
	StepStatusFailed           StepStatus = "failed"
)

// OperatorSkipReason is the skip_reason recorded when an operator skipped a
// step explicitly (`--skip` at run start, or a skip response at its gate). It
// keeps that decision apart from an automatic skip, which records its own
// cause, and from a step skipped because the branch had nothing to validate,
// which records none.
const OperatorSkipReason = "skipped by operator"

// IsOperatorSkipReason reports whether a recorded skip_reason marks an
// explicit operator skip.
func IsOperatorSkipReason(reason string) bool {
	return reason == OperatorSkipReason
}

// ApprovalAction represents user responses at approval points.
type ApprovalAction string

const (
	ActionApprove          ApprovalAction = "approve"
	ActionFix              ApprovalAction = "fix"
	ActionSkip             ApprovalAction = "skip"
	ActionAbort            ApprovalAction = "abort"
	ActionCompleteCoverage ApprovalAction = "complete-coverage"
	// ActionAnswer releases a review gate that parked on the reviewer's own
	// open questions, once every one of them is answered. It is neither a
	// verdict on the round nor a request to fix anything: the same reviewer
	// session is resumed with the answers so it can finish its pass. It is
	// never a valid response to any other gate - the daemon sends it, not an
	// operator (see docs concepts/review-conversation).
	ActionAnswer ApprovalAction = "answer"
)

// AgentName identifies a supported agent backend. Explicit ACP targets use
// dynamic acp:<target> values; first-class ACP aliases have constants below.
type AgentName string

const (
	AgentAuto        AgentName = "auto"
	AgentClaude      AgentName = "claude"
	AgentCodex       AgentName = "codex"
	AgentGrok        AgentName = "grok"
	AgentRovoDev     AgentName = "rovodev"
	AgentOpenCode    AgentName = "opencode"
	AgentPi          AgentName = "pi"
	AgentCopilot     AgentName = "copilot"
	AgentCursor      AgentName = "cursor"
	AgentDevin       AgentName = "devin"
	AgentAntigravity AgentName = "antigravity"
)

// IsRovoCLIBinary reports whether bin is the Rovo CLI (`rovo`), which runs
// Rovo Dev's commands directly instead of under `acli rovodev`.
func IsRovoCLIBinary(bin string) bool {
	base := strings.ToLower(filepath.Base(bin))
	for _, ext := range []string{".exe", ".cmd", ".bat"} {
		base = strings.TrimSuffix(base, ext)
	}
	return base == "rovo"
}

// ACPAlias describes a first-class agent name that resolves to an ACP target.
type ACPAlias struct {
	Name           AgentName
	Target         string
	DefaultCommand string
}

var acpAliases = []ACPAlias{
	{Name: AgentCursor, Target: "cursor", DefaultCommand: "cursor-agent acp"},
	{Name: AgentDevin, Target: "devin", DefaultCommand: "devin acp"},
}

// ACPAliasFor returns the ACP alias metadata for a first-class agent name.
func ACPAliasFor(name AgentName) (ACPAlias, bool) {
	for _, alias := range acpAliases {
		if alias.Name == name {
			return alias, true
		}
	}
	return ACPAlias{}, false
}

// ACPAliasForTarget returns the ACP alias metadata for a raw ACP target.
func ACPAliasForTarget(target string) (ACPAlias, bool) {
	for _, alias := range acpAliases {
		if alias.Target == target {
			return alias, true
		}
	}
	return ACPAlias{}, false
}

// ACPAliases returns all first-class ACP aliases.
func ACPAliases() []ACPAlias {
	out := make([]ACPAlias, len(acpAliases))
	copy(out, acpAliases)
	return out
}

// DefaultCommandBinary returns the executable named by the alias default command.
func (a ACPAlias) DefaultCommandBinary() string {
	fields := strings.Fields(a.DefaultCommand)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

// ACPTargetFor resolves the ACP target an agent name drives: the alias target
// for a first-class alias, or the parsed target of an explicit acp:<target>
// name. Returns false for non-ACP agent names.
func ACPTargetFor(name AgentName) (string, bool) {
	if alias, ok := ACPAliasFor(name); ok {
		return alias.Target, true
	}
	value := string(name)
	if !strings.HasPrefix(value, "acp:") {
		return "", false
	}
	target := strings.TrimPrefix(value, "acp:")
	if target == "" || strings.ContainsAny(target, " \t\r\n") {
		return "", false
	}
	return target, true
}

func CanonicalAgentName(name AgentName) AgentName {
	if target, ok := ACPTargetFor(name); ok {
		return AgentName("acp:" + target)
	}
	return name
}

// ACPRawCommand resolves the raw command acpx runs for an ACP target: a
// registry override is trimmed and wins when non-blank, otherwise the alias
// default command is used.
// Empty means acpx dispatches the target through its own registry.
func ACPRawCommand(target string, overrides map[string]string) string {
	if override := strings.TrimSpace(overrides[target]); override != "" {
		return override
	}
	if alias, ok := ACPAliasForTarget(target); ok {
		return alias.DefaultCommand
	}
	return ""
}
