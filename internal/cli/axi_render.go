package cli

import (
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"time"

	toon "github.com/toon-format/toon-go"

	"github.com/kunchenguid/no-mistakes/internal/agentcfg"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/pipeline/steps"
	"github.com/kunchenguid/no-mistakes/internal/quotarouting"
	"github.com/kunchenguid/no-mistakes/internal/types"
	"github.com/kunchenguid/no-mistakes/internal/verificationplan"
	"github.com/spf13/cobra"
)

// nowUnix returns the current time in unix seconds. It is a package var so tests
// can pin the clock when asserting how long a run has been parked.
var nowUnix = func() int64 { return time.Now().Unix() }

// maxGateSummary bounds a step summary in default views. A Test, Lint, or
// repository gate summary carries up to 64 KiB of command output whose complete
// copy lives in the step log, so `axi logs --full` is the full-read path.
// Finding descriptions are deliberately never bounded: they are the decision
// content a driver must relay verbatim for ask-user findings.
const maxGateSummary = 1200

// Row types carry `toon` tags so the encoder renders a []row slice as a
// tabular array (name[N]{cols}:) with one comma-delimited line per element.
type stepRow struct {
	Step       string `toon:"step"`
	Status     string `toon:"status"`
	Findings   int    `toon:"findings"`
	DurationMS int64  `toon:"duration_ms"`
}

type automaticSkipRow struct {
	Step   string `toon:"step"`
	Reason string `toon:"reason"`
}

type sharedWorkRow struct {
	AttributedTo string `toon:"attributed_to"`
	Scope        string `toon:"scope"`
	DurationMS   int64  `toon:"duration_ms"`
}

type activeStepRow struct {
	Step           string `toon:"step"`
	Status         string `toon:"status"`
	ActiveFor      string `toon:"active_for"`
	RoundActiveFor string `toon:"round_active_for"`
	LastActivity   string `toon:"last_activity"`
	AgentPID       string `toon:"agent_pid"`
	Round          string `toon:"round"`
}

type findingRow struct {
	ID          string `toon:"id"`
	Severity    string `toon:"severity"`
	File        string `toon:"file"`
	Action      string `toon:"action"`
	Description string `toon:"description"`
}

type runRow struct {
	ID     string `toon:"id"`
	Branch string `toon:"branch"`
	Status string `toon:"status"`
	Head   string `toon:"head"`
	PR     string `toon:"pr"`
}

// logRow is a single log line; a []logRow renders as a block array so multiline
// logs stay readable rather than collapsing onto one inline row.
type logRow struct {
	Line string `toon:"line"`
}

// fixRow is one fix the pipeline applied: the step it ran under and the
// agent's one-line summary of the change.
type fixRow struct {
	Step    string `toon:"step"`
	Summary string `toon:"summary"`
}

// stepView is a render-ready view of a single pipeline step, decoupled from
// whether it came from the daemon (ipc) or the local database.
type stepView struct {
	ID                string
	Name              string
	Status            string
	DurationMS        int64
	WorkScope         string
	FindingsJSON      string
	FixSummaries      []string
	StartedAt         *int64
	RoundStartedAt    *int64
	LastActivityAt    *int64
	LastActivity      string
	AgentPID          *int
	RoundCount        int
	FixRoundCount     int
	AutoFixRoundCount int
	AutoFixLimit      int
	PendingFixSource  string
	QuietWarning      time.Duration
	SkipReason        string
}

// runView is a render-ready view of a pipeline run.
type runView struct {
	PiProfile        *agentcfg.PiProfile
	ReviewerProfile  *agentcfg.ReviewerProfile
	VerificationPlan *verificationplan.Snapshot
	// QuotaRouting is the run's parsed quota-aware ordering record, nil when
	// the feature was off for this run.
	QuotaRouting *quotarouting.Record
	ID           string
	Branch       string
	Status       string
	HeadSHA      string
	PRURL        string
	CIReady      bool
	CIReadyNoCI  bool
	// AwaitingAgentSince is the unix-seconds time the run parked at a gate
	// awaiting the driving agent, or nil when the run is not parked. It powers
	// the top-level parked signal in the run object.
	AwaitingAgentSince *int64
	Steps              []stepView
	// CIOverrideReason is non-empty when a human approved past a still-failing
	// live check (see pipeline.ApprovalOverrideVerifier). outcomeForRun uses
	// it to keep a deliberate override from reading identically to a
	// genuinely green run in agent-facing output.
	CIOverrideReason   string
	TestOverrideReason string
	RetryOf            *ipc.RunRetryInfo
	RetriedBy          string
}

func runViewFromIPC(r *ipc.RunInfo) runView {
	rv := runView{
		ID:                 r.ID,
		Branch:             r.Branch,
		Status:             string(r.Status),
		HeadSHA:            r.HeadSHA,
		CIReady:            r.CIReady,
		CIReadyNoCI:        r.CIReadyNoCI,
		AwaitingAgentSince: r.AwaitingAgentSince,
		CIOverrideReason:   r.CIOverrideReason,
		TestOverrideReason: r.TestOverrideReason,
		PiProfile:          r.PiProfile,
		ReviewerProfile:    r.ReviewerProfile,
		VerificationPlan:   r.VerificationPlan,
		RetryOf:            r.RetryOf,
		RetriedBy:          r.RetriedBy,
	}
	if payload, err := quotarouting.ParseRecord(r.QuotaRouting); err != nil {
		slog.Warn("run carries an unreadable quota routing record", "run", r.ID, "error", err)
	} else if payload != nil {
		rv.QuotaRouting = payload
	}
	if r.PRURL != nil {
		rv.PRURL = *r.PRURL
	}
	for _, s := range r.Steps {
		sv := stepView{
			ID:                s.ID,
			Name:              string(s.StepName),
			Status:            string(s.Status),
			FixSummaries:      s.FixSummaries,
			StartedAt:         s.StartedAt,
			RoundStartedAt:    s.RoundStartedAt,
			LastActivityAt:    s.LastActivityAt,
			AgentPID:          s.AgentPID,
			RoundCount:        s.RoundCount,
			FixRoundCount:     s.FixRoundCount,
			AutoFixRoundCount: s.AutoFixRoundCount,
			AutoFixLimit:      s.AutoFixLimit,
			PendingFixSource:  s.PendingFixSource,
			WorkScope:         s.WorkScope,
			SkipReason:        s.SkipReason,
		}
		if s.LastActivity != nil {
			sv.LastActivity = *s.LastActivity
		}
		if s.DurationMS != nil {
			sv.DurationMS = *s.DurationMS
		}
		if s.FindingsJSON != nil {
			sv.FindingsJSON = *s.FindingsJSON
		}
		rv.Steps = append(rv.Steps, sv)
	}
	return rv
}

func runViewFromDB(r *db.Run, steps []*db.StepResult, database *db.DB) runView {
	rv := runView{
		PiProfile:          r.PiProfile,
		ReviewerProfile:    r.ReviewerProfile,
		VerificationPlan:   r.VerificationPlan,
		ID:                 r.ID,
		Branch:             r.Branch,
		Status:             string(r.Status),
		HeadSHA:            r.HeadSHA,
		AwaitingAgentSince: r.AwaitingAgentSince,
	}
	if payload, err := quotarouting.ParseRecord(r.QuotaRouting); err != nil {
		slog.Warn("run carries an unreadable quota routing record", "run", r.ID, "error", err)
	} else if payload != nil {
		rv.QuotaRouting = payload
	}
	if r.PRURL != nil {
		rv.PRURL = *r.PRURL
	}
	for _, s := range steps {
		sv := stepView{
			ID:             s.ID,
			Name:           string(s.StepName),
			Status:         string(s.Status),
			StartedAt:      s.StartedAt,
			RoundStartedAt: s.RoundStartedAt,
			LastActivityAt: s.LastActivityAt,
			AgentPID:       s.AgentPID,
		}
		if s.AutoFixLimit != nil {
			sv.AutoFixLimit = *s.AutoFixLimit
		}
		if s.SkipReason != nil {
			sv.SkipReason = *s.SkipReason
		}
		if s.LastActivity != nil {
			sv.LastActivity = *s.LastActivity
		}
		if s.DurationMS != nil {
			sv.DurationMS = *s.DurationMS
		}
		if database != nil && s.StepName == types.StepDocument {
			if combined, err := database.HasAgentInvocationPurpose(s.RunID, string(s.StepName), "housekeeping"); err == nil && combined {
				sv.WorkScope = ipc.WorkScopeDocumentLintHousekeeping
			}
		}
		if s.FindingsJSON != nil {
			sv.FindingsJSON = *s.FindingsJSON
		}
		if reason := s.TestOverrideReason(); reason != "" {
			rv.TestOverrideReason = reason
		}
		// Mirror executor.ciOverrideReason / RunInfo.CIOverrideReason. Without
		// this the DB-backed status path reads a CI passed-with-override run as a
		// plain pass, disagreeing with the live IPC path and outcomeForRun.
		if s.StepName == types.StepCI && rv.CIOverrideReason == "" && s.OverrideReason != nil && *s.OverrideReason != "" {
			rv.CIOverrideReason = *s.OverrideReason
		}
		rv.Steps = append(rv.Steps, sv)
	}
	return rv
}

// awaitingStep returns the step currently blocking on a human decision, if any.
// At most one step awaits at a time, so the first match is the active gate.
func (rv runView) awaitingStep() (stepView, bool) {
	for _, s := range rv.Steps {
		if s.Status == string(types.StepStatusAwaitingApproval) || s.Status == string(types.StepStatusFixReview) {
			return s, true
		}
	}
	return stepView{}, false
}

// formatParkedFor renders how long a run has been parked awaiting the agent,
// given the unix-seconds time it parked. The phrasing reports the elapsed
// duration so a supervisor can tell a fresh park ("parked 4s") from a stalled
// one ("parked 18m20s") in a single `axi status` read.
func formatParkedFor(sinceUnix int64) string {
	secs := nowUnix() - sinceUnix
	if secs < 0 {
		secs = 0
	}
	d := time.Duration(secs) * time.Second
	switch {
	case d < time.Minute:
		return fmt.Sprintf("parked %ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("parked %dm%ds", int(d.Minutes()), int(d.Seconds())%60)
	case d < 24*time.Hour:
		return fmt.Sprintf("parked %dh%dm", int(d.Hours()), int(d.Minutes())%60)
	default:
		return fmt.Sprintf("parked %dd%dh", int(d.Hours())/24, int(d.Hours())%24)
	}
}

// shortSHA trims a commit SHA for display.
func shortSHA(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

// findingCount returns the number of findings recorded for a step.
func (s stepView) findingCount() int {
	if s.FindingsJSON == "" {
		return 0
	}
	parsed, err := types.ParseFindingsJSON(s.FindingsJSON)
	if err != nil {
		return 0
	}
	return len(parsed.Items)
}

// findingsTally summarizes a run's findings across all steps by action, so an
// agent sees the shape of outstanding work without a follow-up call.
func (rv runView) findingsTally() string {
	var awaiting, autofix, info int
	for _, s := range rv.Steps {
		if s.FindingsJSON == "" {
			continue
		}
		parsed, err := types.ParseFindingsJSON(s.FindingsJSON)
		if err != nil {
			continue
		}
		for _, f := range parsed.Items {
			switch f.Action {
			case types.ActionAskUser:
				awaiting++
			case types.ActionAutoFix:
				autofix++
			default:
				info++
			}
		}
	}
	parts := make([]string, 0, 3)
	if awaiting > 0 {
		parts = append(parts, fmt.Sprintf("%d awaiting", awaiting))
	}
	if autofix > 0 {
		parts = append(parts, fmt.Sprintf("%d auto-fix", autofix))
	}
	if info > 0 {
		parts = append(parts, fmt.Sprintf("%d info", info))
	}
	if len(parts) == 0 {
		return "none"
	}
	return joinComma(parts)
}

// fixRows flattens fix-attempt summaries in step then round order. Dispatching
// a fix round does not prove a change was applied; legacy empty summaries
// must not manufacture that claim, and a round that changed nothing is not a
// fix at all.
func (rv runView) fixRows() []fixRow {
	var rows []fixRow
	for _, s := range rv.Steps {
		for _, summary := range s.FixSummaries {
			if summary == steps.NoChangesAppliedSummary {
				continue
			}
			if summary == "" {
				summary = "fix attempted (no result recorded)"
			}
			rows = append(rows, fixRow{Step: s.Name, Summary: summary})
		}
	}
	return rows
}

func (rv runView) activeRows() []activeStepRow {
	var rows []activeStepRow
	for _, s := range rv.Steps {
		if s.Status != string(types.StepStatusRunning) && s.Status != string(types.StepStatusFixing) {
			continue
		}
		rows = append(rows, activeStepRow{
			Step:           s.Name,
			Status:         s.Status,
			ActiveFor:      s.activeFor(),
			RoundActiveFor: s.roundActiveFor(),
			LastActivity:   s.lastActivitySummary(),
			AgentPID:       s.agentPIDString(),
			Round:          s.roundSummary(),
		})
	}
	return rows
}

func (s stepView) activeFor() string {
	if s.StartedAt == nil {
		return ""
	}
	return formatDurationSince(*s.StartedAt)
}

func (s stepView) roundActiveFor() string {
	if s.RoundStartedAt == nil {
		return ""
	}
	return formatDurationSince(*s.RoundStartedAt)
}

func (s stepView) lastActivitySummary() string {
	if s.LastActivityAt == nil {
		return "unknown"
	}
	prefix := formatDurationSince(*s.LastActivityAt) + " ago"
	secs := nowUnix() - *s.LastActivityAt
	if secs < 0 {
		secs = 0
	}
	if s.QuietWarning > 0 && time.Duration(secs)*time.Second >= s.QuietWarning {
		prefix = "quiet " + prefix
	}
	if s.LastActivity == "" {
		return prefix
	}
	return prefix + ": " + s.LastActivity
}

func (s stepView) agentPIDString() string {
	if s.AgentPID == nil || *s.AgentPID == 0 {
		return ""
	}
	return fmt.Sprintf("%d", *s.AgentPID)
}

func (s stepView) roundSummary() string {
	if s.Status == string(types.StepStatusFixing) {
		if s.PendingFixSource == db.RoundSelectionSourceAutoFix {
			// The executor's budget counts only auto-fix selections, the pending one
			// included: an operator-started fix also carries an auto_fix trigger.
			attempt := s.AutoFixRoundCount
			if s.AutoFixLimit > 0 {
				return fmt.Sprintf("auto-fix %d/%d", attempt, s.AutoFixLimit)
			}
			return fmt.Sprintf("auto-fix %d", attempt)
		}
		attempt := s.FixRoundCount
		if s.PendingFixSource != "" {
			attempt++
		}
		if attempt > 0 {
			return fmt.Sprintf("fix %d", attempt)
		}
		return "fixing"
	}
	if s.RoundCount > 0 {
		return fmt.Sprintf("round %d", s.RoundCount)
	}
	return "starting"
}

func formatDurationSince(sinceUnix int64) string {
	secs := nowUnix() - sinceUnix
	if secs < 0 {
		secs = 0
	}
	return formatCompactDuration(time.Duration(secs) * time.Second)
}

func formatCompactDuration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm%ds", int(d.Minutes()), int(d.Seconds())%60)
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh%dm", int(d.Hours()), int(d.Minutes())%60)
	default:
		return fmt.Sprintf("%dd%dh", int(d.Hours())/24, int(d.Hours())%24)
	}
}

func joinComma(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += ", "
		}
		out += p
	}
	return out
}

// runObjectField renders a run as a TOON "run:" object with a steps table.
func runObjectField(rv runView) toon.Field {
	return runObjectFieldWithKey("run", rv)
}

func runObjectFieldWithKey(key string, rv runView) toon.Field {
	fields := []toon.Field{
		{Key: "id", Value: rv.ID},
		{Key: "branch", Value: rv.Branch},
		{Key: "status", Value: rv.Status},
	}
	// Surface the parked-awaiting-agent signal right after status so one read
	// distinguishes a run waiting for the agent to drive a gate from one that
	// is actively running/fixing/ci. The value reports how long it has been
	// parked, which separates a fresh park from a stalled one. Present only
	// while genuinely parked (non-nil marker on a non-terminal run).
	if rv.AwaitingAgentSince != nil && !terminalStatus(rv.Status) {
		fields = append(fields, toon.Field{Key: "awaiting_agent", Value: formatParkedFor(*rv.AwaitingAgentSince)})
	}
	fields = append(fields, toon.Field{Key: "head", Value: shortSHA(rv.HeadSHA)})
	fields = append(fields, toon.Field{Key: "head_sha", Value: rv.HeadSHA})
	if rv.TestOverrideReason != "" {
		fields = append(fields, toon.Field{Key: "test_override_reason", Value: rv.TestOverrideReason})
	}
	if r := rv.RetryOf; r != nil {
		fields = append(fields, toon.Field{Key: "retry_of", Value: toon.NewObject(
			toon.Field{Key: "run", Value: r.RunID},
			toon.Field{Key: "step", Value: string(r.Step)},
			toon.Field{Key: "failed_round", Value: r.Round},
			toon.Field{Key: "checkpoint_head", Value: shortSHA(r.CheckpointHeadSHA)},
		)})
	}
	if rv.RetriedBy != "" {
		fields = append(fields, toon.Field{Key: "retried_by", Value: rv.RetriedBy})
	}
	if p := rv.VerificationPlan; p != nil {
		fields = append(fields, toon.Field{Key: "verification_plan", Value: toon.NewObject(
			toon.Field{Key: "path", Value: p.Path},
			toon.Field{Key: "sha256", Value: p.SHA256},
			toon.Field{Key: "source_path", Value: p.SourcePath},
			toon.Field{Key: "captured_at", Value: p.CapturedAt},
		)})
	} else {
		fields = append(fields, toon.Field{Key: "verification_plan", Value: "none"})
	}
	if rv.PiProfile != nil {
		fields = append(fields, toon.Field{Key: "pi_profile", Value: toon.NewObject(
			toon.Field{Key: "model", Value: rv.PiProfile.Model},
			toon.Field{Key: "effort", Value: string(rv.PiProfile.Effort)},
		)})
	}
	if rv.QuotaRouting != nil {
		// The primary's quota selection remains independent of the reviewer.
		fields = append(fields, quotaRoutingField(rv.QuotaRouting))
	}
	if rv.ReviewerProfile != nil {
		fields = append(fields, toon.Field{Key: "reviewer_profile", Value: toon.NewObject(
			toon.Field{Key: "agent", Value: string(rv.ReviewerProfile.Agent)},
			toon.Field{Key: "model", Value: rv.ReviewerProfile.Model},
			toon.Field{Key: "effort", Value: string(rv.ReviewerProfile.Effort)},
		)})
	}
	if rv.PRURL != "" {
		fields = append(fields, toon.Field{Key: "pr", Value: rv.PRURL})
	}
	fields = append(fields, toon.Field{Key: "findings", Value: rv.findingsTally()})

	rows := make([]stepRow, 0, len(rv.Steps))
	sharedRows := make([]sharedWorkRow, 0, 1)
	for _, s := range rv.Steps {
		rows = append(rows, stepRow{Step: s.Name, Status: s.Status, Findings: s.findingCount(), DurationMS: s.DurationMS})
		if s.WorkScope != "" {
			sharedRows = append(sharedRows, sharedWorkRow{AttributedTo: s.Name, Scope: s.WorkScope, DurationMS: s.DurationMS})
		}
	}
	fields = append(fields, toon.Field{Key: "steps", Value: rows})
	if validation, ok := validationField(rv.validationGaps()); ok {
		fields = append(fields, validation)
	}
	if skips := rv.automaticSkips(); len(skips) > 0 {
		fields = append(fields, toon.Field{Key: "automatic_skips", Value: skips})
	}
	if len(sharedRows) > 0 {
		fields = append(fields, toon.Field{Key: "shared_work", Value: sharedRows})
	}
	if activeRows := rv.activeRows(); len(activeRows) > 0 {
		fields = append(fields, toon.Field{Key: "active_steps", Value: activeRows})
	}
	return toon.Field{Key: key, Value: toon.NewObject(fields...)}
}

// quotaRoutingField renders the run's quota-aware ordering outcome: the
// choice, why the order is what it is, the per-candidate evidence table, and
// any mid-run switches. Everything here is local-only data the daemon already
// holds; nothing in the record names a prompt, output, or credential.
func quotaRoutingField(record *quotarouting.Record) toon.Field {
	fields := []toon.Field{
		{Key: "enabled", Value: record.Enabled},
		{Key: "choice", Value: record.Choice},
		{Key: "reason", Value: record.Reason},
	}
	if len(record.Order) > 0 {
		fields = append(fields, toon.Field{Key: "order", Value: strings.Join(record.Order, ", ")})
	}
	candidates := make([]quotaCandidateRow, 0, len(record.Candidates))
	for _, c := range record.Candidates {
		row := quotaCandidateRow{
			Agent:    string(c.Agent),
			Provider: c.Provider,
			Account:  c.Account,
			Scope:    c.Scope,
			Runway:   c.Runway,
			Status:   quotaCandidateStatus(c),
			Reason:   c.Reason,
		}
		if c.Remaining != nil {
			row.Remaining = fmt.Sprintf("%.0f%%", *c.Remaining)
		}
		if c.SpendPriority != nil {
			row.SpendPriority = fmt.Sprintf("%.2f", *c.SpendPriority)
		}
		candidates = append(candidates, row)
	}
	if len(candidates) > 0 {
		fields = append(fields, toon.Field{Key: "candidates", Value: candidates})
	}
	if len(record.Switches) > 0 {
		switches := make([]quotaSwitchRow, 0, len(record.Switches))
		for _, s := range record.Switches {
			switches = append(switches, quotaSwitchRow{From: s.From, To: s.To, Reason: s.Reason})
		}
		fields = append(fields, toon.Field{Key: "switches", Value: switches})
	}
	return toon.Field{Key: "quota_routing", Value: toon.NewObject(fields...)}
}

func quotaCandidateStatus(c quotarouting.Evidence) string {
	switch {
	case !c.Eligible:
		return "ineligible"
	case c.Rankable:
		return "ranked"
	default:
		return "unranked"
	}
}

type quotaCandidateRow struct {
	Agent         string `toon:"agent"`
	Provider      string `toon:"provider"`
	Account       string `toon:"account"`
	Scope         string `toon:"scope"`
	Remaining     string `toon:"remaining"`
	SpendPriority string `toon:"spend_priority"`
	Runway        string `toon:"runway"`
	Status        string `toon:"status"`
	Reason        string `toon:"reason"`
}

type quotaSwitchRow struct {
	From   string `toon:"from"`
	To     string `toon:"to"`
	Reason string `toon:"reason"`
}

func (rv runView) automaticSkips() []automaticSkipRow {
	var rows []automaticSkipRow
	for _, s := range rv.Steps {
		if s.Status == string(types.StepStatusSkipped) && pipeline.IsAutomaticSkip(s.Name, s.SkipReason) {
			rows = append(rows, automaticSkipRow{Step: s.Name, Reason: s.SkipReason})
		}
	}
	return rows
}

type untestedRow struct {
	Scenario string `toon:"scenario"`
	Reason   string `toon:"reason"`
}

type validationExceptionRow struct {
	Step   string `toon:"step"`
	Kind   string `toon:"kind"`
	Reason string `toon:"reason"`
}

// validationGaps reads the run's live validation and its gaps from the same
// rows the outcome is qualified from, so the block, the outcome word, and the
// PR callout never disagree.
func (rv runView) validationGaps() pipeline.ValidationGaps {
	in := pipeline.ValidationInput{TestException: rv.TestOverrideReason, CIOverride: rv.CIOverrideReason}
	for _, s := range rv.Steps {
		in.Steps = append(in.Steps, pipeline.ValidationStep{Name: s.Name, Status: s.Status, SkipReason: s.SkipReason})
		if s.Name != string(types.StepTest) || s.FindingsJSON == "" {
			continue
		}
		if parsed, err := types.ParseFindingsJSON(s.FindingsJSON); err == nil {
			in.Scenarios = parsed.Scenarios
			in.Verdict = parsed.Verdict
		}
	}
	return pipeline.CollectValidationGaps(in)
}

// validationField renders the run's validation block: the Test verdict, how
// many scenarios were driven live, every scenario that was not (with its
// reason), and every exception or skip that let the run continue without
// validation. It is omitted only when there is nothing at all to report.
func validationField(gaps pipeline.ValidationGaps) (toon.Field, bool) {
	if gaps.Empty() {
		return toon.Field{}, false
	}
	verdict := gaps.Verdict
	if verdict == "" {
		verdict = "none"
	}
	fields := []toon.Field{
		{Key: "verdict", Value: verdict},
		{Key: "live", Value: gaps.Live},
		{Key: "total", Value: gaps.Total},
	}
	if len(gaps.Untested) > 0 {
		rows := make([]untestedRow, 0, len(gaps.Untested))
		for _, u := range gaps.Untested {
			rows = append(rows, untestedRow{Scenario: u.Scenario, Reason: u.Reason})
		}
		fields = append(fields, toon.Field{Key: "untested", Value: rows})
	}
	if len(gaps.Exceptions) > 0 {
		rows := make([]validationExceptionRow, 0, len(gaps.Exceptions))
		for _, e := range gaps.Exceptions {
			rows = append(rows, validationExceptionRow{Step: e.Step, Kind: e.Kind, Reason: e.Reason})
		}
		fields = append(fields, toon.Field{Key: "exceptions", Value: rows})
	}
	return toon.Field{Key: "validation", Value: toon.NewObject(fields...)}, true
}

// validationReportHelp tells the driver how to report what the run did not
// validate live. It is empty for a fully live run with no exceptions.
func validationReportHelp(rv runView) []string {
	gaps := rv.validationGaps()
	var help []string
	if n := len(gaps.Untested); n > 0 {
		help = append(help, fmt.Sprintf("%d of %d scenarios were not validated live (see `run.validation.untested`); report each with its reason, and do not describe this run as fully validated.", n, gaps.Total))
	}
	for _, e := range gaps.Exceptions {
		if e.Kind == pipeline.ValidationKindOperatorSkip {
			help = append(help, fmt.Sprintf("The %s step was skipped by the operator (%s); report it as not validated.", e.Step, e.Reason))
		}
	}
	return help
}

// gateFields renders the active approval gate: the awaiting step, its findings
// table, and the next-step commands an agent can run to clear it.
func gateFields(gate stepView) []toon.Field {
	return gateFieldsForRun(gate, "")
}

// gateFieldsForRun renders the gate with every follow-up command that accepts
// --run carrying runID, so a caller that selected the run by id keeps naming it.
func gateFieldsForRun(gate stepView, runID string) []toon.Field {
	respond := "no-mistakes axi respond" + runFlag(runID)
	coverageHelp := "Run `" + respond + " --action complete-coverage` to review only the remaining paths using stored coverage for this source"
	help := []string{
		"Run `" + respond + " --action approve` to accept this step and continue",
		"Run `" + respond + " --action fix --findings <ids> [--ignore <ids>]` to have the pipeline fix the selected findings (do not edit files yourself); list every finding below in `--findings` or `--ignore`, unless an earlier round of this step already decided it, and a finding that round chose to fix cannot be declined by a later response",
	}
	if pipeline.HasReviewFixRoundLimit(gate.FindingsJSON) {
		help = []string{
			"The total Review fix-round budget is exhausted; further fix requests are refused and automatic resolvers leave this gate parked. Remaining findings are unchanged.",
			"Inspect the remaining findings, then explicitly run `" + respond + " --action approve` to accept them, or abort the run. A new run gets a new budget; changing config does not extend this run.",
		}
	}
	if pipeline.CanContinueReviewCoverage(types.StepName(gate.Name), gate.FindingsJSON) {
		help = append([]string{coverageHelp}, help...)
	}
	// A review parked in waiting-on-answers is not asking for a verdict: its
	// reviewer asked questions and cannot finish without them. Approving or
	// fixing would discard the pass it paused, so answering leads the help.
	// Keyed on the shared predicate, the same one the two auto-resolve paths
	// read, rather than on a second rendering of the questions: each open
	// question is already a finding in the rows below, carrying its id and the
	// options the reviewer stated.
	if pipeline.HasUnansweredReviewQuestion(gate.FindingsJSON) {
		answerScope := ""
		if runID != "" {
			answerScope = fmt.Sprintf(" (`axi answer` has no --run form: run it in the clone of run %s)", runID)
		}
		help = append([]string{
			"This review is waiting on answers to the question(s) its reviewer asked; each is a `question-<id>` finding below. Answer each with `no-mistakes axi answer --question <id> --answer \"<one of its options>\"`" + answerScope + " and the same reviewer resumes and finishes its pass; the answer that closes the last one blocks like `axi respond` and returns the next gate or outcome",
			"Do not approve or fix to get past a review question: that throws away the paused review pass instead of answering it",
		}, help...)
	}
	if pipeline.HasProtectedPathRefusal(gate.FindingsJSON) {
		next := "Have the operator inspect and resolve the reported protected-path edit through the repository's authorized workflow, then run `" + respond + " --action fix` to retry the refused step, including its commit and publication."
		if pipeline.HasReviewFixRoundLimit(gate.FindingsJSON) {
			next = "The total Review fix-round budget is exhausted, so a fix request is refused and cannot retry the refused step. Skip this step or run `no-mistakes axi abort" + runFlag(runID) + "` to stop the run. A new run gets a new budget; changing config does not extend this run."
		}
		help = []string{"Protected-path refusals require an explicit operator response; Approve is rejected.", next}
	}
	skip := "Run `" + respond + " --action skip` to skip this step"
	if pipeline.HasUnvalidatedWorkRefusal(gate.FindingsJSON) {
		help = []string{
			"Approve is rejected: the run worktree holds work a timed-out Test agent left that no Test turn validated, and approval would publish it. The findings name that work and how to inspect it.",
			"Run `" + respond + " --action fix --findings <ids>` to validate that work (do not edit files yourself), or `no-mistakes axi abort" + runFlag(runID) + "` to stop the run",
		}
		skip = "Do not skip this step: the steps after Test would commit and publish the unvalidated work, so skipping needs the operator's explicit decision"
	}
	return gateFieldsWithHelp(gate, append(help,
		skip,
		fmt.Sprintf("Run `%s` to read the complete step summary and log", axiLogsFullCommand(gate.Name, runID)),
		"A long-running call is working, not stalled - background it if your harness needs to, but the run never advances past a gate on its own. Read every return; on a `gate:`, respond; loop until an `outcome:`.",
		preserveGateFixCommitsGuidance,
	))
}

func inspectionOnlyGateFields(gate stepView, runID string) []toon.Field {
	return gateFieldsWithHelp(gate, []string{
		fmt.Sprintf("The explicitly selected gate for run %s is inspection-only here; respond with `no-mistakes axi respond --run %s --action approve|fix|skip`", runID, runID),
		fmt.Sprintf("Run `%s` to read the complete step summary and log", axiLogsFullCommand(gate.Name, runID)),
	})
}

func gateFieldsWithHelp(gate stepView, help []string) []toon.Field {
	parsed, _ := types.ParseFindingsJSON(gate.FindingsJSON)
	gfields := []toon.Field{
		{Key: "step", Value: gate.Name},
		{Key: "status", Value: gate.Status},
	}
	if parsed.Summary != "" {
		gfields = append(gfields, toon.Field{Key: "summary", Value: truncate(parsed.Summary, maxGateSummary)})
	}
	if parsed.RiskLevel != "" {
		gfields = append(gfields, toon.Field{Key: "risk", Value: parsed.RiskLevel})
	}
	// Point-of-use reminder at the review gate: review auto-fix defaults to
	// disabled, so agents should expect blocking and ask-user findings to park
	// unless config explicitly opts back in.
	if gate.Name == string(types.StepReview) {
		gfields = append(gfields, toon.Field{Key: "note", Value: "Review auto-fix is disabled by default (`auto_fix.review: 0`; a repo or global `auto_fix.review > 0` override re-enables it), so blocking and ask-user review findings park for your decision rather than being silently self-fixed."})
	}
	gfields = append(gfields, toon.Field{Key: "findings", Value: findingRows(parsed.Items)})

	return []toon.Field{
		{Key: "gate", Value: toon.NewObject(gfields...)},
		{Key: "help", Value: help},
	}
}

func findingRows(items []types.Finding) []findingRow {
	rows := make([]findingRow, 0, len(items))
	for _, f := range items {
		rows = append(rows, findingRow{
			ID:          f.ID,
			Severity:    f.Severity,
			File:        f.File,
			Action:      f.Action,
			Description: f.Description,
		})
	}
	return rows
}

// recordedFindingsFields renders a step's persisted summary and findings for
// `axi logs`, which keeps them readable after the gate resolves and for any
// explicitly selected run. It reports whether the summary was bounded.
// Unparseable findings surface as a findings_error field rather than vanishing,
// so a damaged record does not read as a step that recorded nothing.
func recordedFindingsFields(findingsJSON string, full bool) ([]toon.Field, bool) {
	if findingsJSON == "" {
		return nil, false
	}
	parsed, err := types.ParseFindingsJSON(findingsJSON)
	if err != nil {
		return []toon.Field{{Key: "findings_error", Value: fmt.Sprintf("recorded findings could not be parsed: %v", err)}}, false
	}
	var fields []toon.Field
	bounded := false
	if parsed.Summary != "" {
		summary := parsed.Summary
		if !full {
			summary = truncate(summary, maxGateSummary)
			bounded = summary != parsed.Summary
		}
		fields = append(fields, toon.Field{Key: "summary", Value: summary})
	}
	if len(parsed.Items) > 0 {
		fields = append(fields, toon.Field{Key: "findings", Value: findingRows(parsed.Items)})
	}
	return fields, bounded
}

func runFlag(runID string) string {
	if runID == "" {
		return ""
	}
	return " --run " + runID
}

func axiLogsFullCommand(step, runID string) string {
	if runID != "" {
		return fmt.Sprintf("no-mistakes axi logs --run %s --step %s --full", runID, step)
	}
	return fmt.Sprintf("no-mistakes axi logs --step %s --full", step)
}

// truncate shortens s to limit runes, appending a disclosure of the full size
// when it actually trims, per the AXI content-truncation convention.
func truncate(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return string(runes[:limit]) + fmt.Sprintf("… (truncated, %d chars total)", len(runes))
}

// --- output helpers ---

// axiDoc marshals an ordered set of TOON fields into a document with a trailing
// newline. AXI fields can include arbitrary subprocess output, findings, and
// provider data. TOON intentionally rejects most C0 controls, so make those
// bytes visible before encoding instead of dropping the entire document.
func axiDoc(fields ...toon.Field) string {
	value := sanitizeTOONValue(toon.NewObject(fields...))
	out, err := toon.MarshalString(value)
	if err != nil {
		return axiEncodingError(err)
	}
	return out + "\n"
}

// escapeUnsupportedTOONControls converts only C0 bytes the TOON encoder cannot
// represent. Byte-wise copying preserves all printable Unicode and arbitrary
// non-ASCII evidence exactly; tab, carriage return, and newline keep TOON's
// supported escaping semantics.
func escapeUnsupportedTOONControls(s string) string {
	first := -1
	for i := 0; i < len(s); i++ {
		if unsupportedTOONControl(s[i]) {
			first = i
			break
		}
	}
	if first < 0 {
		return s
	}

	var b strings.Builder
	b.Grow(len(s) + 3)
	b.WriteString(s[:first])
	for i := first; i < len(s); i++ {
		if unsupportedTOONControl(s[i]) {
			fmt.Fprintf(&b, `\x%02X`, s[i])
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func unsupportedTOONControl(b byte) bool {
	return b < 0x20 && b != '\t' && b != '\r' && b != '\n'
}

// sanitizeTOONValue recursively copies the render value while escaping strings.
// Keeping each concrete type intact preserves TOON's existing ordered objects,
// struct field names, and tabular-array rendering.
func sanitizeTOONValue(value any) any {
	return sanitizeTOONReflect(reflect.ValueOf(value)).Interface()
}

func sanitizeTOONReflect(value reflect.Value) reflect.Value {
	if !value.IsValid() {
		return value
	}

	switch value.Kind() {
	case reflect.String:
		out := reflect.New(value.Type()).Elem()
		out.SetString(escapeUnsupportedTOONControls(value.String()))
		return out
	case reflect.Interface:
		if value.IsNil() {
			return reflect.Zero(value.Type())
		}
		out := reflect.New(value.Type()).Elem()
		out.Set(sanitizeTOONReflect(value.Elem()))
		return out
	case reflect.Pointer:
		if value.IsNil() {
			return reflect.Zero(value.Type())
		}
		out := reflect.New(value.Type().Elem())
		out.Elem().Set(sanitizeTOONReflect(value.Elem()))
		return out
	case reflect.Struct:
		out := reflect.New(value.Type()).Elem()
		out.Set(value)
		for i := 0; i < value.NumField(); i++ {
			if value.Type().Field(i).PkgPath != "" {
				continue
			}
			out.Field(i).Set(sanitizeTOONReflect(value.Field(i)))
		}
		return out
	case reflect.Slice:
		if value.IsNil() {
			return reflect.Zero(value.Type())
		}
		out := reflect.MakeSlice(value.Type(), value.Len(), value.Len())
		for i := 0; i < value.Len(); i++ {
			out.Index(i).Set(sanitizeTOONReflect(value.Index(i)))
		}
		return out
	case reflect.Array:
		out := reflect.New(value.Type()).Elem()
		for i := 0; i < value.Len(); i++ {
			out.Index(i).Set(sanitizeTOONReflect(value.Index(i)))
		}
		return out
	case reflect.Map:
		if value.IsNil() {
			return reflect.Zero(value.Type())
		}
		out := reflect.MakeMapWithSize(value.Type(), value.Len())
		iter := value.MapRange()
		for iter.Next() {
			out.SetMapIndex(iter.Key(), sanitizeTOONReflect(iter.Value()))
		}
		return out
	default:
		return value
	}
}

func axiEncodingError(err error) string {
	message := "encode AXI output: " + escapeUnsupportedTOONControls(err.Error())
	out, fallbackErr := toon.MarshalString(toon.NewObject(toon.Field{Key: "error", Value: message}))
	if fallbackErr != nil {
		return "error: \"encode AXI output failed\"\n"
	}
	return out + "\n"
}

// emitDoc writes a finished TOON document to stdout.
func emitDoc(cmd *cobra.Command, fields ...toon.Field) {
	fmt.Fprint(cmd.OutOrStdout(), axiDoc(fields...))
}

// emitError renders a structured TOON error to stdout and returns an exitError
// so the process exits non-zero without cobra printing the Go error.
func emitError(cmd *cobra.Command, code int, msg string, help ...string) error {
	fields := []toon.Field{{Key: "error", Value: msg}}
	if len(help) > 0 {
		fields = append(fields, toon.Field{Key: "help", Value: help})
	}
	emitDoc(cmd, fields...)
	return &exitError{code: code}
}
