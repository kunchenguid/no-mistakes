package db

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/agentcfg"
	"github.com/kunchenguid/no-mistakes/internal/buildinfo"
	"github.com/kunchenguid/no-mistakes/internal/callerrestrictions"
	"github.com/kunchenguid/no-mistakes/internal/closingissues"
	"github.com/kunchenguid/no-mistakes/internal/integration"
	"github.com/kunchenguid/no-mistakes/internal/runenv"
	"github.com/kunchenguid/no-mistakes/internal/types"
	"github.com/kunchenguid/no-mistakes/internal/verificationplan"
)

// Run represents a pipeline run.
type Run struct {
	ID      string
	RepoID  string
	Branch  string
	HeadSHA string
	BaseSHA string
	// WorktreeDir is the directory this run's worktree was created in, resolved
	// once at run creation from the operator's configured placement (see
	// internal/worktrees). Every consumer of an existing run's worktree reads
	// it instead of re-deriving placement, so editing that configuration while
	// a run exists cannot retarget the run. It is nil only for runs recorded
	// before the column existed, which worktrees.RecordedDir resolves to the
	// default placement.
	WorktreeDir *string
	// EvidenceDir is the absolute directory this run writes evidence into,
	// resolved once at creation from evidence_dir (or the local_root default).
	// Nil only for runs recorded before the column existed. Those keep
	// resolving through test.evidence.local_root and ignore a later
	// evidence_dir, so a settings change cannot retarget them and nothing
	// moves an existing directory.
	EvidenceDir      *string
	SubmittedHeadSHA *string
	// NoMistakesVersion and NoMistakesBuildSHA identify the binary that created
	// this run. They remain nil only for runs recorded before these fields.
	NoMistakesVersion  *string
	NoMistakesBuildSHA *string
	// ReviewApprovedHeadSHA is the exact commit approved by the last
	// successfully completed full review. It is nil for legacy runs and until
	// review completes; mutable run/worktree heads never infer this authority.
	ReviewApprovedHeadSHA *string
	Status                types.RunStatus
	PRURL                 *string
	PRState               *string
	PRStateObservedAt     *int64
	CIReadyAt             *int64
	CIReadyNoCI           bool
	// CIReleasedAt is non-nil once the CI step finished at its checks-passed
	// verdict under ci.release_after_checks_pass, releasing the run there. It
	// is the durable record of that opt-in path, so the run's terminal status
	// never reads as checks_passed for a run that only monitored the PR.
	CIReleasedAt           *int64
	LastPushedSHA          *string
	PushTargetKind         *string
	PushTargetFingerprint  *string
	PushRef                *string
	LastPushedAt           *int64
	PushGeneration         *int64
	PushActive             bool
	TerminalHeadVerifiedAt *int64
	// CustodyReturnedAt is non-nil once a guarded branch-sync recovery
	// explicitly ended this run's ownership of an unpublished pipeline head
	// (terminal run whose head was never successfully pushed, or moved after
	// the last push). It never changes push provenance; it only records that
	// the operator worktree took the branch back.
	CustodyReturnedAt *int64
	Error             *string
	// AwaitingAgentSince is the unix-seconds timestamp at which the run parked
	// at a gate awaiting the driving agent's response (an awaiting_approval or
	// fix_review step). It is nil whenever the run is not parked: the executor
	// sets it on gate entry and clears it the moment the agent responds (or the
	// wait is cancelled). It is observability only and does not affect gate
	// resolution.
	AwaitingAgentSince *int64
	// ParkedMS accumulates the run's total parked-at-gate wall time in
	// milliseconds across every gate wait (local performance telemetry;
	// step duration_ms values exclude this time).
	ParkedMS        int64
	Intent          *string
	IntentSource    *string
	IntentCheckJSON *string `json:"-"`
	IntentSessionID *string
	IntentScore     *float64
	// LaunchNonce, LaunchValidationGeneration, and LaunchIntentDigest are
	// nullable for ordinary and historical rows. Together they bind one opaque
	// proof request to this run; only receipt-specific IPC exposes them.
	LaunchNonce                *string
	LaunchValidationGeneration *string
	LaunchIntentDigest         *string
	LaunchReceiptClaimedAt     *int64
	// PRBaseBranch is a per-run override for the integration/PR target branch.
	// It is set by the operator (axi run --base-branch) and takes precedence
	// over pr.base_branch in repo config for this run only.
	PRBaseBranch *string
	// Integration pins an explicitly selected remote, URL and default branch.
	Integration *integration.Destination
	// OmitIntent records the caller-side, tighten-only decision to keep the
	// generated Intent section out of the PR body for this run. It is the
	// OR of the per-run flag and the operator's global intent.publish_intent
	// default, resolved once at run start. It can only reduce publication:
	// the repository's trusted pr.publish_intent is enforced independently
	// by the PR step.
	OmitIntent bool
	// PiProfile is immutable launch selection; nil retains legacy live config.
	PiProfile       *agentcfg.PiProfile
	ReviewerProfile *agentcfg.ReviewerProfile
	// TranscriptHomes is immutable caller context, local to discovery.
	TranscriptHomes *runenv.TranscriptHomes `json:"-"`
	// QuotaRouting is the run's quota-aware agent ordering record (the
	// quotarouting.Record JSON), written at run setup when the feature is on
	// and appended to when a mid-run quota switch moves the run. Empty for
	// runs from before the feature and whenever it is off. It is local-only.
	QuotaRouting       string
	VerificationPlan   *verificationplan.Snapshot
	CallerRestrictions *callerrestrictions.Record
	// ClosingIssueRefs are the explicit issues (axi run --closes) the generated
	// PR should close, canonicalized by internal/closingissues.
	ClosingIssueRefs []string
	// ClosingIssueRefsLockedAt is non-nil once a PR body composition has sampled
	// ClosingIssueRefs, after which a reattach can no longer add to them.
	ClosingIssueRefsLockedAt *int64
	// PRTitle and PRBody are the caller-supplied PR title and description
	// (axi run --pr-title / --pr-body-file), already validated. They are
	// written only when the run is inserted, so a launch receipt can compare
	// them without a race. Nil means none was supplied. Freshness is persisted
	// separately so inherited rerun/retry values cannot update an existing PR.
	PRTitle      *string
	PRBody       *string
	PRTitleFresh bool
	PRBodyFresh  bool
	// PRTextAppliedAt is non-nil once the PR step has published this run's
	// fresh supplied text; later PR-step passes in the run treat it as inherited.
	PRTextAppliedAt *int64
	CreatedAt       int64
	UpdatedAt       int64
}

const runColumns = `id, repo_id, branch, head_sha, base_sha, worktree_dir, submitted_head_sha, no_mistakes_version, no_mistakes_build_sha, review_approved_head_sha, status, pr_url, pr_state, pr_state_observed_at, ci_ready_at, ci_ready_no_ci, ci_released_at, last_pushed_sha, push_target_kind, push_target_fingerprint, push_ref, last_pushed_at, push_generation, push_active, terminal_head_verified_at, custody_returned_at, error, awaiting_agent_since, parked_ms, intent, intent_source, intent_session_id, intent_score, intent_check_json, launch_nonce, launch_validation_generation, launch_intent_digest, launch_receipt_claimed_at, pr_base_branch, omit_intent, pi_profile, quota_routing, verification_plan, closing_issue_refs, closing_issue_refs_locked_at, pr_title, pr_body, pr_title_fresh, pr_body_fresh, pr_text_applied_at, evidence_dir, transcript_homes, created_at, updated_at, reviewer_profile, integration_destination`

func (d *DB) runColumns() (string, error) {
	return d.readProjection("runs", runColumns+", caller_restrictions", runScanTargets(&Run{}, &sql.NullString{})...)
}

func runScanTargets(r *Run, storedClosingIssues *sql.NullString) []any {
	return []any{
		&r.ID, &r.RepoID, &r.Branch, &r.HeadSHA, &r.BaseSHA, &r.WorktreeDir, &r.SubmittedHeadSHA, &r.NoMistakesVersion, &r.NoMistakesBuildSHA, &r.ReviewApprovedHeadSHA, &r.Status,
		&r.PRURL, &r.PRState, &r.PRStateObservedAt, &r.CIReadyAt, &r.CIReadyNoCI, &r.CIReleasedAt,
		&r.LastPushedSHA, &r.PushTargetKind, &r.PushTargetFingerprint, &r.PushRef,
		&r.LastPushedAt, &r.PushGeneration, &r.PushActive, &r.TerminalHeadVerifiedAt,
		&r.CustodyReturnedAt, &r.Error, &r.AwaitingAgentSince, &r.ParkedMS,
		&r.Intent, &r.IntentSource, &r.IntentSessionID, &r.IntentScore, &r.IntentCheckJSON,
		&r.LaunchNonce, &r.LaunchValidationGeneration, &r.LaunchIntentDigest, &r.LaunchReceiptClaimedAt,
		&r.PRBaseBranch, &r.OmitIntent, &r.PiProfile, &r.QuotaRouting, &r.VerificationPlan,
		storedClosingIssues, &r.ClosingIssueRefsLockedAt,
		&r.PRTitle, &r.PRBody, &r.PRTitleFresh, &r.PRBodyFresh, &r.PRTextAppliedAt, &r.EvidenceDir, &r.TranscriptHomes,
		&r.CreatedAt, &r.UpdatedAt,
		&r.ReviewerProfile,
		&r.Integration,
		&r.CallerRestrictions,
	}
}

func scanRun(row interface {
	Scan(...any) error
}, r *Run) error {
	var storedClosingIssues sql.NullString
	err := row.Scan(runScanTargets(r, &storedClosingIssues)...)
	if err != nil {
		return err
	}
	r.ClosingIssueRefs, err = closingissues.Decode(storedClosingIssues.String)
	if err != nil {
		return fmt.Errorf("decode run closing issue references: %w", err)
	}
	return nil
}

// PushedToPR reports whether this run published to the PR it holds. Only such a
// run is cancelled when its PR ends at a parked gate, so only its recovery ref
// can come from an interrupted cancellation.
func (r *Run) PushedToPR() bool {
	return r.PRURL != nil && strings.TrimSpace(*r.PRURL) != "" &&
		r.LastPushedSHA != nil && strings.TrimSpace(*r.LastPushedSHA) != ""
}

// WorktreePath returns the recorded worktree directory of this run, or "" for
// a run recorded before placement was durable. Callers resolve the empty case
// through worktrees.RecordedDir rather than treating it as a path.
func (r *Run) WorktreePath() string {
	if r == nil || r.WorktreeDir == nil {
		return ""
	}
	return *r.WorktreeDir
}

// EvidencePath returns the evidence directory pinned at run creation, or ""
// when this run predates that pin.
func (r *Run) EvidencePath() string {
	if r == nil || r.EvidenceDir == nil {
		return ""
	}
	return *r.EvidenceDir
}

// InsertRun creates a new run record.
func (d *DB) InsertRun(repoID, branch, headSHA, baseSHA string) (*Run, error) {
	return d.InsertRunWithIntent(repoID, branch, headSHA, baseSHA, nil, "")
}

func (d *DB) InsertRunWithIntent(repoID, branch, headSHA, baseSHA string, intent *RunIntent, prBaseBranch string) (*Run, error) {
	return d.InsertRunWithIntentAndLaunchNonce(repoID, branch, headSHA, baseSHA, intent, "", "", "", prBaseBranch, false, nil)
}

// InsertRunWithIntentAndLaunchNonce persists an optional proof binding and the
// caller-side omit-intent decision. The partial unique index remains the
// duplicate defense across daemon processes; callers additionally serialize
// selection under their branch lock.
func (d *DB) InsertRunWithIntentAndLaunchNonce(repoID, branch, headSHA, baseSHA string, intent *RunIntent, launchNonce, validationGeneration, intentDigest, prBaseBranch string, omitIntent bool, plan *verificationplan.Snapshot, profiles ...agentcfg.RunSelection) (*Run, error) {
	return d.InsertRunWithPRText(repoID, branch, headSHA, baseSHA, intent, launchNonce, validationGeneration, intentDigest, prBaseBranch, omitIntent, plan, RunPRText{}, profiles...)
}

// RunPRText is a caller-supplied PR title and description. An empty field
// means that part was not supplied.
type RunPRText struct {
	Title string
	Body  string
	// Inherited fields remain available for PR creation, but cannot opt an
	// existing PR into a metadata rewrite on a plain rerun or retry.
	InheritedTitle bool
	InheritedBody  bool
}

// PRTextDigest binds a caller-supplied PR title and description for strict
// launch receipts and reattach checks. It is "" when neither was supplied, and
// each value is length-prefixed so no title/body split shares a digest.
func PRTextDigest(title, body string) string {
	if title == "" && body == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%s\n%d:%s", len(title), title, len(body), body)))
	return fmt.Sprintf("%x", sum)
}

// PRTextDigest is PRTextDigest of the run's stored PR text.
func (r *Run) PRTextDigest() string {
	if r == nil {
		return ""
	}
	var title, body string
	if r.PRTitle != nil {
		title = *r.PRTitle
	}
	if r.PRBody != nil {
		body = *r.PRBody
	}
	return PRTextDigest(title, body)
}

// InsertRunWithPRText is InsertRunWithIntentAndLaunchNonce that also stores
// the caller-supplied PR text in the same row write.
func (d *DB) InsertRunWithPRText(repoID, branch, headSHA, baseSHA string, intent *RunIntent, launchNonce, validationGeneration, intentDigest, prBaseBranch string, omitIntent bool, plan *verificationplan.Snapshot, prText RunPRText, profiles ...agentcfg.RunSelection) (*Run, error) {
	return d.InsertRunWithTranscriptHomes(repoID, branch, headSHA, baseSHA, intent, launchNonce, validationGeneration, intentDigest, prBaseBranch, omitIntent, plan, prText, nil, profiles...)
}

// InsertRunWithTranscriptHomes records discovery roots in the creation write,
// before a run can be observed or resumed by the daemon.
func (d *DB) InsertRunWithTranscriptHomes(repoID, branch, headSHA, baseSHA string, intent *RunIntent, launchNonce, validationGeneration, intentDigest, prBaseBranch string, omitIntent bool, plan *verificationplan.Snapshot, prText RunPRText, homes *runenv.TranscriptHomes, profiles ...agentcfg.RunSelection) (*Run, error) {
	return d.InsertRunWithDestination(repoID, branch, headSHA, baseSHA, intent, launchNonce, validationGeneration, intentDigest, prBaseBranch, omitIntent, plan, prText, homes, nil, profiles...)
}

// InsertRunWithCallerRestrictions binds caller instructions in the creation
// write, before any agent may start. The database rejects all later replacements.
func (d *DB) InsertRunWithCallerRestrictions(repoID, branch, headSHA, baseSHA string, intent *RunIntent, launchNonce, validationGeneration, intentDigest, prBaseBranch string, omitIntent bool, plan *verificationplan.Snapshot, prText RunPRText, homes *runenv.TranscriptHomes, restrictions *callerrestrictions.Record, profiles ...agentcfg.RunSelection) (*Run, error) {
	return d.InsertRunWithDestinationAndCallerRestrictions(repoID, branch, headSHA, baseSHA, intent, launchNonce, validationGeneration, intentDigest, prBaseBranch, omitIntent, plan, prText, homes, nil, restrictions, profiles...)
}

// InsertRunWithDestination persists routing in the creation write, before the
// run is visible to recovery or receipt observers.
func (d *DB) InsertRunWithDestination(repoID, branch, headSHA, baseSHA string, intent *RunIntent, launchNonce, validationGeneration, intentDigest, prBaseBranch string, omitIntent bool, plan *verificationplan.Snapshot, prText RunPRText, homes *runenv.TranscriptHomes, destination *integration.Destination, profiles ...agentcfg.RunSelection) (*Run, error) {
	return d.InsertRunWithDestinationAndCallerRestrictions(repoID, branch, headSHA, baseSHA, intent, launchNonce, validationGeneration, intentDigest, prBaseBranch, omitIntent, plan, prText, homes, destination, nil, profiles...)
}

// InsertRunWithDestinationAndCallerRestrictions captures both immutable inputs
// in the creation write, before any agent or recovery observer sees the run.
func (d *DB) InsertRunWithDestinationAndCallerRestrictions(repoID, branch, headSHA, baseSHA string, intent *RunIntent, launchNonce, validationGeneration, intentDigest, prBaseBranch string, omitIntent bool, plan *verificationplan.Snapshot, prText RunPRText, homes *runenv.TranscriptHomes, destination *integration.Destination, restrictions *callerrestrictions.Record, profiles ...agentcfg.RunSelection) (*Run, error) {
	if err := restrictions.Validate(); err != nil {
		return nil, err
	}
	pin := agentcfg.OptionalPiProfile(profiles)
	if err := pin.Validate(); err != nil {
		return nil, err
	}
	reviewer := agentcfg.OptionalReviewerProfile(profiles)
	if err := reviewer.Validate(); err != nil {
		return nil, err
	}
	ts := now()
	version := buildinfo.CurrentVersion()
	buildSHA := buildinfo.Commit
	r := &Run{
		ID:                 newID(),
		RepoID:             repoID,
		Branch:             branch,
		HeadSHA:            headSHA,
		BaseSHA:            baseSHA,
		SubmittedHeadSHA:   &headSHA,
		NoMistakesVersion:  &version,
		NoMistakesBuildSHA: &buildSHA,
		PiProfile:          pin,
		ReviewerProfile:    reviewer,
		TranscriptHomes:    homes,
		CallerRestrictions: restrictions,
		Integration:        destination,
		Status:             types.RunPending,
		CreatedAt:          ts,
		UpdatedAt:          ts,
	}
	if plan != nil {
		r.ID = plan.ID
		r.VerificationPlan = plan
	}
	if launchNonce != "" {
		r.LaunchNonce = &launchNonce
		r.LaunchValidationGeneration = &validationGeneration
		r.LaunchIntentDigest = &intentDigest
	}
	if intent != nil {
		r.Intent = &intent.Summary
		r.IntentSource = &intent.Source
		r.IntentSessionID = &intent.SessionID
		r.IntentScore = &intent.Score
	}
	prBaseBranch = strings.TrimSpace(prBaseBranch)
	if prBaseBranch != "" {
		r.PRBaseBranch = &prBaseBranch
	}
	r.OmitIntent = omitIntent
	if prText.Title != "" {
		r.PRTitle = &prText.Title
		r.PRTitleFresh = !prText.InheritedTitle
	}
	if prText.Body != "" {
		r.PRBody = &prText.Body
		r.PRBodyFresh = !prText.InheritedBody
	}
	_, err := d.sql.Exec(
		`INSERT INTO runs (id, repo_id, branch, head_sha, base_sha, submitted_head_sha, no_mistakes_version, no_mistakes_build_sha, status, pr_state, intent, intent_source, intent_session_id, intent_score, launch_nonce, launch_validation_generation, launch_intent_digest, pr_base_branch, omit_intent, pi_profile, verification_plan, pr_title, pr_body, pr_title_fresh, pr_body_fresh, transcript_homes, created_at, updated_at, reviewer_profile, integration_destination, caller_restrictions) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'none', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.RepoID, r.Branch, r.HeadSHA, r.BaseSHA, headSHA, r.NoMistakesVersion, r.NoMistakesBuildSHA, r.Status, r.Intent, r.IntentSource, r.IntentSessionID, r.IntentScore, r.LaunchNonce, r.LaunchValidationGeneration, r.LaunchIntentDigest, r.PRBaseBranch, r.OmitIntent, r.PiProfile, r.VerificationPlan, r.PRTitle, r.PRBody, r.PRTitleFresh, r.PRBodyFresh, r.TranscriptHomes, r.CreatedAt, r.UpdatedAt, r.ReviewerProfile, r.Integration, r.CallerRestrictions,
	)
	if err != nil {
		return nil, fmt.Errorf("insert run: %w", err)
	}
	return r, nil
}

// RunWorktree is one run's recorded worktree placement, identified by the run
// and repository that own it.
type RunWorktree struct {
	RunID  string
	RepoID string
	Dir    string
}

// ActiveRunWorktrees returns the identity and recorded placement of every
// pending or running run, including before this binary has migrated the database.
//
// The gate-execution-context preflight runs before any command opens the database
// read-write, so on the first invocation after an upgrade it reads through
// OpenReadOnly, which deliberately does not migrate. A query naming a column the
// schema does not have yet fails there, and because that preflight guards every
// pipeline-control command - including the ones that would perform the migration -
// the whole CLI would be unusable until the file was repaired by hand. So the
// placement column is selected only when the schema has it; a database without it
// predates worktree_roots entirely, and the empty value resolves to the default
// placement (see worktrees.RecordedDir), which is the only one such a run can
// have.
func (d *DB) ActiveRunWorktrees() ([]RunWorktree, error) {
	placement := "''"
	if d.hasColumn("runs", "worktree_dir") {
		placement = "COALESCE(worktree_dir, '')"
	}
	rows, err := d.sql.Query(
		`SELECT id, repo_id, `+placement+` FROM runs WHERE status IN (?, ?) ORDER BY created_at DESC, id DESC`,
		types.RunPending, types.RunRunning,
	)
	if err != nil {
		return nil, fmt.Errorf("get active run worktrees: %w", err)
	}
	defer rows.Close()
	var out []RunWorktree
	for rows.Next() {
		var wt RunWorktree
		if err := rows.Scan(&wt.RunID, &wt.RepoID, &wt.Dir); err != nil {
			return nil, fmt.Errorf("scan active run worktree: %w", err)
		}
		out = append(out, wt)
	}
	return out, rows.Err()
}

// hasColumn reports whether a table currently has a column. It reads the live
// schema rather than assuming this binary's migrations have been applied, which
// is what lets a read-only caller work against an older database.
func (d *DB) hasColumn(table, column string) bool {
	rows, err := d.sql.Query(`SELECT 1 FROM pragma_table_info(?) WHERE name = ?`, table, column)
	if err != nil {
		return false
	}
	defer rows.Close()
	return rows.Next()
}

// RunWorktreesOutside returns every run whose recorded worktree directory is
// not under prefix, newest first. It exists so startup recovery can find the
// run worktrees this machine placed outside <NM_HOME>/worktrees without asking
// the configuration where they might be: an edited or deleted worktree_roots
// entry must not hide a directory a run recorded, and the run rows are the only
// record of it.
//
// The prefix test is a cheap pre-filter, not the authority - a caller compares
// canonical paths itself, since two spellings of one directory (/var and
// /private/var) are equal to the filesystem but not to SQLite. It errs toward
// returning too much for that reason.
//
// Rows with no recorded placement are deliberately excluded. A run predating
// the column also predates worktree_roots, so its worktree can only be in the
// default tree, which is walked directly.
//
// Run rows are never pruned, so this grows with the history of a repository
// that uses worktree_roots. Callers therefore bound what they do with it -
// see ActiveRunWorktreesOutside for the bounded set, and the daemon's startup
// recovery for how the two are used.
func (d *DB) RunWorktreesOutside(prefix string) ([]RunWorktree, error) {
	return d.runWorktreesOutside(prefix, "")
}

// ActiveRunWorktreesOutside is RunWorktreesOutside restricted to runs that are
// still pending or running.
//
// It is the bounded set: it holds a handful of rows at any time, where the full
// set grows with a repository's whole history. That matters where the cost is
// per row rather than per directory on disk - the startup process sweep turns
// every entry into a path matcher tested against every candidate process - and
// it is the right restriction there, because a worktree that is gone while
// something is still standing in it belongs to a run that was executing when
// this daemon started. Read it BEFORE crash recovery settles run statuses,
// which turns exactly those runs terminal.
func (d *DB) ActiveRunWorktreesOutside(prefix string) ([]RunWorktree, error) {
	return d.runWorktreesOutside(prefix, ` AND status IN ('pending', 'running')`)
}

func (d *DB) runWorktreesOutside(prefix, statusClause string) ([]RunWorktree, error) {
	bounded := strings.TrimSuffix(filepath.Clean(prefix), string(filepath.Separator)) + string(filepath.Separator)
	rows, err := d.sql.Query(
		`SELECT id, repo_id, worktree_dir FROM runs
		 WHERE worktree_dir IS NOT NULL AND worktree_dir <> '' AND substr(worktree_dir, 1, ?) <> ?`+
			statusClause+
			` ORDER BY created_at DESC, id DESC`,
		len(bounded), bounded,
	)
	if err != nil {
		return nil, fmt.Errorf("get run worktrees outside %s: %w", prefix, err)
	}
	defer rows.Close()
	var out []RunWorktree
	for rows.Next() {
		var wt RunWorktree
		if err := rows.Scan(&wt.RunID, &wt.RepoID, &wt.Dir); err != nil {
			return nil, fmt.Errorf("scan run worktree: %w", err)
		}
		out = append(out, wt)
	}
	return out, rows.Err()
}

// GetRun returns a run by ID.
func (d *DB) GetRun(id string) (*Run, error) {
	columns, err := d.runColumns()
	if err != nil {
		return nil, err
	}
	r := &Run{}
	err = scanRun(d.sql.QueryRow(`SELECT `+columns+` FROM runs WHERE id = ?`, id), r)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get run: %w", err)
	}
	return r, nil
}

// GetRunByLaunchNonce returns the one durable proof binding for a repository
// branch, or nil when this nonce has not created a run.
func (d *DB) GetRunByLaunchNonce(repoID, branch, launchNonce string) (*Run, error) {
	columns, err := d.runColumns()
	if err != nil {
		return nil, err
	}
	r := &Run{}
	err = scanRun(d.sql.QueryRow(
		`SELECT `+columns+` FROM runs WHERE repo_id = ? AND branch = ? AND launch_nonce = ?`,
		repoID, branch, launchNonce,
	), r)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get run by launch nonce: %w", err)
	}
	return r, nil
}

// ClaimLaunchReceipt atomically returns the exact nonce-bound row and whether
// this caller is its first observer. The expected immutable receipt binding,
// including an explicit PR base branch, is part of the UPDATE predicate, so a
// conflicting observer cannot consume `created`.
func (d *DB) ClaimLaunchReceipt(repoID, branch, launchNonce, submittedHeadSHA, validationGeneration, intentDigest, prBaseBranch string, omitIntent bool, profiles ...agentcfg.RunSelection) (*Run, bool, error) {
	return d.ClaimLaunchReceiptWithPRText(repoID, branch, launchNonce, submittedHeadSHA, validationGeneration, intentDigest, prBaseBranch, omitIntent, "", profiles...)
}

// ClaimLaunchReceiptWithPRText is ClaimLaunchReceipt that also requires the
// run's supplied PR text to match prTextDigest ("" for none). The digest is
// checked on the row already read, and the UPDATE is pinned to that row's ID;
// its PR text is written with the row and never changes, so a conflicting
// observer cannot consume `created`, even when the row is inserted while this
// call runs. With no row yet it returns nil, like any unclaimable receipt.
func (d *DB) ClaimLaunchReceiptWithPRText(repoID, branch, launchNonce, submittedHeadSHA, validationGeneration, intentDigest, prBaseBranch string, omitIntent bool, prTextDigest string, profiles ...agentcfg.RunSelection) (*Run, bool, error) {
	return d.ClaimLaunchReceiptWithCallerRestrictions(repoID, branch, launchNonce, submittedHeadSHA, validationGeneration, intentDigest, prBaseBranch, omitIntent, prTextDigest, "", profiles...)
}

// ClaimLaunchReceiptWithCallerRestrictions checks a requested captured-record
// identity before consuming the first-observer receipt. The record is immutable
// and the UPDATE is pinned to the row ID, just as for the supplied PR text.
// An empty digest preserves the behavior of callers without restrictions.
func (d *DB) ClaimLaunchReceiptWithCallerRestrictions(repoID, branch, launchNonce, submittedHeadSHA, validationGeneration, intentDigest, prBaseBranch string, omitIntent bool, prTextDigest, restrictionsDigest string, profiles ...agentcfg.RunSelection) (*Run, bool, error) {
	return d.ClaimLaunchReceiptWithDestinationAndCallerRestrictions(repoID, branch, launchNonce, submittedHeadSHA, validationGeneration, intentDigest, prBaseBranch, omitIntent, prTextDigest, "", restrictionsDigest, profiles...)
}

// ClaimLaunchReceiptWithDestination compares the immutable routing pin on the
// same row whose ID is used in the claim, before consuming created disposition.
func (d *DB) ClaimLaunchReceiptWithDestination(repoID, branch, launchNonce, submittedHeadSHA, validationGeneration, intentDigest, prBaseBranch string, omitIntent bool, prTextDigest, baseRemote string, profiles ...agentcfg.RunSelection) (*Run, bool, error) {
	return d.ClaimLaunchReceiptWithDestinationAndCallerRestrictions(repoID, branch, launchNonce, submittedHeadSHA, validationGeneration, intentDigest, prBaseBranch, omitIntent, prTextDigest, baseRemote, "", profiles...)
}

// ClaimLaunchReceiptWithDestinationAndCallerRestrictions verifies both immutable
// request bindings before consuming the receipt for the exact stored row.
func (d *DB) ClaimLaunchReceiptWithDestinationAndCallerRestrictions(repoID, branch, launchNonce, submittedHeadSHA, validationGeneration, intentDigest, prBaseBranch string, omitIntent bool, prTextDigest, baseRemote, restrictionsDigest string, profiles ...agentcfg.RunSelection) (*Run, bool, error) {
	request := agentcfg.OptionalPiProfile(profiles)
	if err := request.ValidateRequest(); err != nil {
		return nil, false, err
	}
	model, effort := "", ""
	if request != nil {
		model, effort = request.Model, string(request.Effort)
	}
	reviewer := agentcfg.OptionalReviewerProfile(profiles)
	if err := reviewer.ValidateRequest(); err != nil {
		return nil, false, err
	}
	rAgent, rModel, rEffort := "", "", ""
	if reviewer != nil {
		rAgent, rModel, rEffort = string(reviewer.Agent), reviewer.Model, string(reviewer.Effort)
	}
	prBaseBranch = strings.TrimSpace(prBaseBranch)
	existing, err := d.GetRunByLaunchNonce(repoID, branch, launchNonce)
	if err != nil || existing == nil {
		return nil, false, err
	}
	if restrictionsDigest != "" && existing.CallerRestrictions.Digest() != restrictionsDigest {
		return nil, false, fmt.Errorf("conflicting launch_nonce: caller restrictions differ from run record")
	}
	if existing.PRTextDigest() != prTextDigest {
		return existing, false, nil
	}
	if !integration.MatchesRemote(integration.RemoteName(existing.Integration), baseRemote) {
		return existing, false, nil
	}
	columns, err := d.runColumns()
	if err != nil {
		return nil, false, err
	}
	r := &Run{}
	err = scanRun(d.sql.QueryRow(
		`UPDATE runs SET launch_receipt_claimed_at = ?
		 WHERE id = ? AND repo_id = ? AND branch = ? AND launch_nonce = ?
		   AND submitted_head_sha = ? AND launch_validation_generation = ? AND launch_intent_digest = ?
		   AND (? = '' OR pr_base_branch = ?)
		   AND (? = 0 OR omit_intent = ?)
		   AND (? = '' OR json_extract(pi_profile, '$.model') = ?)
		   AND (? = '' OR json_extract(pi_profile, '$.effort') = ?)
		   AND (? = '' OR json_extract(reviewer_profile, '$.agent') = ?)
		   AND (? = '' OR json_extract(reviewer_profile, '$.model') = ?)
		   AND (? = '' OR json_extract(reviewer_profile, '$.effort') = ?)
		   AND launch_receipt_claimed_at IS NULL
		 RETURNING `+columns,
		now(), existing.ID, repoID, branch, launchNonce, submittedHeadSHA, validationGeneration, intentDigest, prBaseBranch, prBaseBranch, omitIntent, omitIntent, model, model, effort, effort, rAgent, rAgent, rModel, rModel, rEffort, rEffort,
	), r)
	if err == nil {
		return r, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, false, fmt.Errorf("claim launch receipt: %w", err)
	}
	r, err = d.GetRunByLaunchNonce(repoID, branch, launchNonce)
	if err != nil {
		return nil, false, err
	}
	return r, false, nil
}

// GetRunsByRepo returns all runs for a repo, newest first.
func (d *DB) GetRunsByRepo(repoID string) ([]*Run, error) {
	columns, err := d.runColumns()
	if err != nil {
		return nil, err
	}
	rows, err := d.sql.Query(`SELECT `+columns+` FROM runs WHERE repo_id = ? ORDER BY created_at DESC, id DESC`, repoID)
	if err != nil {
		return nil, fmt.Errorf("get runs by repo: %w", err)
	}
	defer rows.Close()
	var runs []*Run
	for rows.Next() {
		r := &Run{}
		if err := scanRun(rows, r); err != nil {
			return nil, fmt.Errorf("scan run: %w", err)
		}
		runs = append(runs, r)
	}
	return runs, rows.Err()
}

// GetRunsByRepoHead returns the runs for a repo matching an exact branch and
// head SHA, newest first. It lets a caller detect the run created by a specific
// push without scanning (and rebuilding step data for) the repo's entire run
// history, so the cost stays bounded to the handful of runs for one head.
func (d *DB) GetRunsByRepoHead(repoID, branch, headSHA string) ([]*Run, error) {
	columns, err := d.runColumns()
	if err != nil {
		return nil, err
	}
	rows, err := d.sql.Query(
		`SELECT `+columns+` FROM runs WHERE repo_id = ? AND branch = ? AND head_sha = ? ORDER BY created_at DESC, id DESC`,
		repoID, branch, headSHA,
	)
	if err != nil {
		return nil, fmt.Errorf("get runs by repo head: %w", err)
	}
	defer rows.Close()
	var runs []*Run
	for rows.Next() {
		r := &Run{}
		if err := scanRun(rows, r); err != nil {
			return nil, fmt.Errorf("scan run: %w", err)
		}
		runs = append(runs, r)
	}
	return runs, rows.Err()
}

// GetActiveRun returns the currently active run (pending or running) for a repo,
// if any. When branch is non-empty, only a run on that exact branch is returned
// - the setup wizard relies on this to decide whether a new run is needed for
// the current branch. When branch is empty, returns the most recently created
// active run across any branch.
func (d *DB) GetActiveRun(repoID, branch string) (*Run, error) {
	columns, err := d.runColumns()
	if err != nil {
		return nil, err
	}
	r := &Run{}
	if branch == "" {
		err = scanRun(d.sql.QueryRow(
			`SELECT `+columns+` FROM runs WHERE repo_id = ? AND status IN ('pending', 'running') ORDER BY created_at DESC, id DESC LIMIT 1`, repoID,
		), r)
	} else {
		err = scanRun(d.sql.QueryRow(
			`SELECT `+columns+` FROM runs WHERE repo_id = ? AND branch = ? AND status IN ('pending', 'running') ORDER BY created_at DESC, id DESC LIMIT 1`, repoID, branch,
		), r)
	}
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get active run: %w", err)
	}
	return r, nil
}

// GetIntegrationRuns reads only pinned runs for private-ref cleanup, without
// materializing unrelated legacy runs and their intent text.
func (d *DB) GetIntegrationRuns() ([]*Run, error) {
	columns, err := d.runColumns()
	if err != nil {
		return nil, err
	}
	rows, err := d.sql.Query(`SELECT ` + columns + ` FROM runs WHERE integration_destination IS NOT NULL`)
	if err != nil {
		return nil, fmt.Errorf("get integration runs: %w", err)
	}
	defer rows.Close()
	var runs []*Run
	for rows.Next() {
		r := &Run{}
		if err := scanRun(rows, r); err != nil {
			return nil, fmt.Errorf("scan integration run: %w", err)
		}
		runs = append(runs, r)
	}
	return runs, rows.Err()
}

// GetActiveRuns returns all pending or running runs across all repos, newest first.
func (d *DB) GetActiveRuns() ([]*Run, error) {
	columns, err := d.runColumns()
	if err != nil {
		return nil, err
	}
	rows, err := d.sql.Query(
		`SELECT `+columns+` FROM runs WHERE status IN (?, ?) ORDER BY created_at DESC, id DESC`,
		types.RunPending, types.RunRunning,
	)
	if err != nil {
		return nil, fmt.Errorf("get active runs: %w", err)
	}
	defer rows.Close()

	var runs []*Run
	for rows.Next() {
		r := &Run{}
		if err := scanRun(rows, r); err != nil {
			return nil, fmt.Errorf("scan run: %w", err)
		}
		runs = append(runs, r)
	}
	return runs, rows.Err()
}

// UpdateRunStatus updates a run's status and updated_at timestamp.
func (d *DB) UpdateRunStatus(id string, status types.RunStatus) error {
	// push_active is cleared for a terminal status: a run that can no longer
	// push (or repair and re-push) must not keep the marker that makes
	// concurrent sync refuse.
	_, err := d.sql.Exec(`UPDATE runs SET status = ?, push_active = CASE WHEN ? THEN 0 ELSE push_active END, terminal_head_verified_at = NULL, updated_at = ? WHERE id = ?`, status, status.Terminal(), now(), id)
	if err != nil {
		return fmt.Errorf("update run status: %w", err)
	}
	return nil
}

// UpdateRunPRURL sets the PR URL on a run. A delayed PR-step write must not
// regress terminal lifecycle truth already observed by the CI monitor.
func (d *DB) UpdateRunPRURL(id, prURL string) error {
	ts := now()
	_, err := d.sql.Exec(`UPDATE runs SET pr_url = ?, pr_state = CASE WHEN pr_state IN ('merged', 'closed') THEN pr_state ELSE 'open' END, pr_state_observed_at = ?, updated_at = ? WHERE id = ?`, prURL, ts, ts, id)
	if err != nil {
		return fmt.Errorf("update run pr url: %w", err)
	}
	return nil
}

// MarkRunPRTextApplied records that the run's fresh supplied PR text has been
// published. The first timestamp wins.
func (d *DB) MarkRunPRTextApplied(id string) (int64, error) {
	ts := now()
	if _, err := d.sql.Exec(`UPDATE runs SET pr_text_applied_at = COALESCE(pr_text_applied_at, ?), updated_at = ? WHERE id = ?`, ts, ts, id); err != nil {
		return 0, fmt.Errorf("mark run pr text applied: %w", err)
	}
	return ts, nil
}

// PushBinding records the exact target and commit proven by a successful
// pipeline-owned push. TargetFingerprint is a one-way digest and must never be
// a raw URL.
type PushBinding struct {
	HeadSHA           string
	TargetKind        string
	TargetFingerprint string
	Ref               string
}

// UpdateRunPushBinding advances a run's successful-push provenance and
// increments its generation. It is called for both a completed push and a
// freshly verified already-up-to-date push.
func (d *DB) UpdateRunPushBinding(id string, binding PushBinding) error {
	ts := now()
	_, err := d.sql.Exec(
		`UPDATE runs SET last_pushed_sha = ?, push_target_kind = ?, push_target_fingerprint = ?, push_ref = ?, last_pushed_at = ?, push_generation = COALESCE(push_generation, 0) + 1, updated_at = ? WHERE id = ?`,
		binding.HeadSHA, binding.TargetKind, binding.TargetFingerprint, binding.Ref, ts, ts, id,
	)
	if err != nil {
		return fmt.Errorf("update run push binding: %w", err)
	}
	return nil
}

// UpdateRunPublication atomically records the exact published head and its
// successful-push provenance. A publication also settles a pending Test
// restart (see UpdateRunHeadSHAWithCarriedReview): while one is pending the CI
// step refuses to publish, so only the Push step - after Test onward ran - can
// reach this write.
func (d *DB) UpdateRunPublication(id string, binding PushBinding) error {
	ts := now()
	_, err := d.sql.Exec(
		`UPDATE runs SET head_sha = ?, last_pushed_sha = ?, push_target_kind = ?, push_target_fingerprint = ?, push_ref = ?, last_pushed_at = ?, push_generation = COALESCE(push_generation, 0) + 1, ci_test_restart_pending = 0, updated_at = ? WHERE id = ?`,
		binding.HeadSHA, binding.HeadSHA, binding.TargetKind, binding.TargetFingerprint, binding.Ref, ts, ts, id,
	)
	if err != nil {
		return fmt.Errorf("update run publication: %w", err)
	}
	return nil
}

// PushRebind is the exact verified state a rewritten-remote recovery may
// rebind from and the live head it rebinds to. UpstreamURL and ForkURL are the
// repo target the live head was verified against.
type PushRebind struct {
	Status             types.RunStatus
	ExpectedPushed     string
	ExpectedGeneration int64
	ExpectedHead       string
	PRState            *string
	CustodyReturned    bool
	UpstreamURL        string
	ForkURL            string
	TargetKind         string
	TargetFingerprint  string
	Ref                string
	Head               string
}

// RebindRunPushedHead moves a terminal run's push binding to a head the
// configured target was verified to hold after a rewrite outside the pipeline.
// It is a single compare-and-swap over the exact binding and repo target the
// caller verified (run status, pushed head, generation, recorded run head and
// custody state, target kind,
// fingerprint, ref, no active push, no retired PR, no other non-terminal run
// on the same repo branch, and the repo's current upstream and fork URLs) and
// reports whether it applied. head_sha follows only
// when it equalled the old binding, so a custody-returned run keeps its own
// recorded head.
func (d *DB) RebindRunPushedHead(id string, rebind PushRebind) (bool, error) {
	result, err := d.sql.Exec(
		`UPDATE runs SET head_sha = CASE WHEN head_sha = last_pushed_sha THEN ? ELSE head_sha END, last_pushed_sha = ?, push_generation = COALESCE(push_generation, 0) + 1, updated_at = ?
		WHERE id = ? AND status = ? AND last_pushed_sha = ? AND COALESCE(push_generation, 0) = ?
			AND head_sha = ? AND (custody_returned_at IS NOT NULL) = ?
			AND push_target_kind = ? AND push_target_fingerprint = ? AND push_ref = ? AND COALESCE(push_active, 0) = 0
			AND pr_state IS ? AND COALESCE(pr_state, '') NOT IN ('merged', 'closed')
			AND NOT EXISTS (SELECT 1 FROM runs other WHERE other.repo_id = runs.repo_id AND other.branch = runs.branch AND other.id <> runs.id
				AND other.status NOT IN (?, ?, ?, ?, ?, ?))
			AND EXISTS (SELECT 1 FROM repos WHERE repos.id = runs.repo_id AND repos.upstream_url = ? AND COALESCE(repos.fork_url, '') = ?)`,
		rebind.Head, rebind.Head, now(), id, string(rebind.Status), rebind.ExpectedPushed, rebind.ExpectedGeneration,
		rebind.ExpectedHead, rebind.CustodyReturned,
		rebind.TargetKind, rebind.TargetFingerprint, rebind.Ref, rebind.PRState,
		string(types.RunCompleted), string(types.RunFailed), string(types.RunCancelled), string(types.RunChecksPassed), string(types.RunCIMonitorInterrupted), string(types.RunHandedOff),
		rebind.UpstreamURL, rebind.ForkURL,
	)
	if err != nil {
		return false, fmt.Errorf("rebind run pushed head: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("rebind run pushed head: %w", err)
	}
	return affected == 1, nil
}

// SetRunCustodyReturned stamps the moment a guarded recovery explicitly
// returned custody of this run's branch to the operator worktree. Stamping is
// idempotent: the first timestamp wins so the record keeps the original
// recovery moment.
func (d *DB) SetRunCustodyReturned(id string) error {
	return d.SetRunsCustodyReturned([]string{id})
}

func (d *DB) SetRunsCustodyReturned(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return fmt.Errorf("set runs custody returned: begin: %w", err)
	}
	defer tx.Rollback()
	ts := now()
	for _, id := range ids {
		if _, err := tx.Exec(`UPDATE runs SET custody_returned_at = COALESCE(custody_returned_at, ?), updated_at = ? WHERE id = ?`, ts, ts, id); err != nil {
			return fmt.Errorf("set runs custody returned: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("set runs custody returned: commit: %w", err)
	}
	return nil
}

// SetRunPushActive marks whether a pipeline phase currently owns a possible
// branch-head update. Sync refuses while this marker is set.
func (d *DB) SetRunPushActive(id string, active bool) error {
	_, err := d.sql.Exec(`UPDATE runs SET push_active = ?, updated_at = ? WHERE id = ?`, active, now(), id)
	if err != nil {
		return fmt.Errorf("set run push active: %w", err)
	}
	return nil
}

// UpdateRunPRState persists normalized lifecycle truth independently of logs.
// A merged or closed PR is also the terminal outcome of the final CI monitor
// step, so the PR observation and active-run finalization are committed in one
// transaction. This makes the database authoritative even if execution stops
// before the executor's ordinary follow-up completion write.
func (d *DB) UpdateRunPRState(id, state string) error {
	state = strings.ToLower(strings.TrimSpace(state))
	ts := now()
	tx, err := d.sql.Begin()
	if err != nil {
		return fmt.Errorf("update run PR state: begin transaction: %w", err)
	}
	defer tx.Rollback()

	var current sql.NullString
	if err := tx.QueryRow(`SELECT pr_state FROM runs WHERE id = ?`, id).Scan(&current); err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return fmt.Errorf("update run PR state: read current state: %w", err)
	}
	state = monotonicPRState(current.String, state)
	if _, err := tx.Exec(`UPDATE runs SET pr_state = ?, pr_state_observed_at = ?, updated_at = ? WHERE id = ?`, state, ts, ts, id); err != nil {
		return fmt.Errorf("update run PR state: %w", err)
	}
	if terminalPRState(state) {
		if err := finalizeTerminalPRRun(tx, id, ts); err != nil {
			return fmt.Errorf("update run PR state: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("update run PR state: commit: %w", err)
	}
	return nil
}

// CancelParkedRunOnTerminalPR ends an active run whose PR merged or closed
// outside it while a gate of a step other than CI was parked (issue #1914).
// One transaction records the PR state, fails the parked step with reason,
// closes the parked interval, and cancels the run with reason, so no restart
// can observe the terminal PR state without the outcome. verifiedHead, when
// set, is the custody-verified worktree head, as UpdateRunErrorStatusWithVerifiedHead
// records it.
func (d *DB) CancelParkedRunOnTerminalPR(runID, stepResultID, prState, reason string, durationMS, parkedMS int64, verifiedHead string) error {
	prState = strings.ToLower(strings.TrimSpace(prState))
	if !terminalPRState(prState) {
		return fmt.Errorf("cancel parked run: %q is not a terminal PR state", prState)
	}
	if parkedMS < 0 {
		parkedMS = 0
	}
	ts := now()
	tx, err := d.sql.Begin()
	if err != nil {
		return fmt.Errorf("cancel parked run: begin transaction: %w", err)
	}
	defer tx.Rollback()

	var current sql.NullString
	if err := tx.QueryRow(`SELECT pr_state FROM runs WHERE id = ?`, runID).Scan(&current); err != nil {
		return fmt.Errorf("cancel parked run: read PR state: %w", err)
	}
	prState = monotonicPRState(current.String, prState)
	if _, err := tx.Exec(
		`UPDATE step_results SET status = ?, error = ?, duration_ms = ?, completed_at = ?, last_activity_at = ?, last_activity = ?, agent_pid = NULL
		 WHERE id = ? AND run_id = ? AND status IN (?, ?)`,
		types.StepStatusFailed, reason, durationMS, ts, ts, "step failed: "+reason,
		stepResultID, runID, types.StepStatusAwaitingApproval, types.StepStatusFixReview,
	); err != nil {
		return fmt.Errorf("cancel parked run: fail parked step: %w", err)
	}
	result, err := tx.Exec(
		`UPDATE runs SET status = ?, error = ?, pr_state = ?, pr_state_observed_at = ?,
			head_sha = CASE WHEN ? != '' THEN ? ELSE head_sha END,
			terminal_head_verified_at = CASE WHEN ? != '' THEN ? ELSE NULL END,
			push_active = 0,
			parked_ms = COALESCE(parked_ms, 0) + CASE WHEN awaiting_agent_since IS NOT NULL THEN ? ELSE 0 END,
			awaiting_agent_since = NULL, updated_at = ?
		 WHERE id = ? AND status IN (?, ?)`,
		types.RunCancelled, reason, prState, ts, verifiedHead, verifiedHead, verifiedHead, ts, parkedMS, ts,
		runID, types.RunPending, types.RunRunning,
	)
	if err != nil {
		return fmt.Errorf("cancel parked run: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("cancel parked run: %w", err)
	} else if n == 0 {
		return fmt.Errorf("cancel parked run: run %s is no longer active", runID)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("cancel parked run: commit: %w", err)
	}
	return nil
}

// ReconcileTerminalPRRuns repairs active rows written by an older or
// interrupted daemon after terminal PR truth became durable but before the
// separate run completion write. It is called during exclusive daemon startup
// before parked-run planning and generic crash recovery.
func (d *DB) ReconcileTerminalPRRuns() (int, error) {
	ts := now()
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, fmt.Errorf("reconcile terminal PR runs: begin transaction: %w", err)
	}
	defer tx.Rollback()

	rows, err := tx.Query(`SELECT id FROM runs WHERE status IN (?, ?) AND pr_state IN ('merged', 'closed')`, types.RunPending, types.RunRunning)
	if err != nil {
		return 0, fmt.Errorf("reconcile terminal PR runs: list runs: %w", err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("reconcile terminal PR runs: scan run: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return 0, fmt.Errorf("reconcile terminal PR runs: close rows: %w", err)
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("reconcile terminal PR runs: list runs: %w", err)
	}

	for _, id := range ids {
		if err := finalizeTerminalPRRun(tx, id, ts); err != nil {
			return 0, fmt.Errorf("reconcile terminal PR runs: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("reconcile terminal PR runs: commit: %w", err)
	}
	return len(ids), nil
}

func monotonicPRState(current, observed string) string {
	current = strings.ToLower(strings.TrimSpace(current))
	observed = strings.ToLower(strings.TrimSpace(observed))
	switch {
	case current == "merged":
		return current
	case observed == "merged":
		return observed
	case current == "closed":
		return current
	default:
		return observed
	}
}

func terminalPRState(state string) bool {
	return state == "merged" || state == "closed"
}

func finalizeTerminalPRRun(tx *sql.Tx, id string, ts int64) error {
	if _, err := tx.Exec(
		`UPDATE step_results SET status = ?, exit_code = COALESCE(exit_code, 0), completed_at = COALESCE(completed_at, ?),
			last_activity_at = ?, last_activity = ?, agent_pid = NULL
		 WHERE run_id = ? AND step_name = ? AND status IN (?, ?, ?, ?)
		   AND EXISTS (SELECT 1 FROM runs WHERE id = ? AND status IN (?, ?))`,
		types.StepStatusCompleted, ts, ts, "status: completed", id, types.StepCI,
		types.StepStatusRunning, types.StepStatusAwaitingApproval, types.StepStatusFixing, types.StepStatusFixReview,
		id, types.RunPending, types.RunRunning,
	); err != nil {
		return fmt.Errorf("complete terminal CI step: %w", err)
	}
	if _, err := tx.Exec(
		`UPDATE runs SET
			status = CASE WHEN status IN (?, ?) THEN ? ELSE status END,
			push_active = 0,
			parked_ms = COALESCE(parked_ms, 0) + CASE
				WHEN awaiting_agent_since IS NOT NULL AND ? > awaiting_agent_since
				THEN (? - awaiting_agent_since) * 1000 ELSE 0 END,
			awaiting_agent_since = NULL, updated_at = ?
		 WHERE id = ?`,
		types.RunPending, types.RunRunning, types.RunCompleted, ts, ts, ts, id,
	); err != nil {
		return fmt.Errorf("finalize terminal PR run: %w", err)
	}
	return nil
}

// SetRunCIReady persists checks-passed readiness so fresh TUI and AXI attaches
// do not depend on receiving a historical log line.
func (d *DB) SetRunCIReady(id string, ready bool) error {
	return d.SetRunCIReadyWithReason(id, ready, false)
}

func (d *DB) SetRunCIReadyWithReason(id string, ready, declaredNoCI bool) error {
	readyValue := 0
	declaredValue := 0
	var readyAt any
	if ready {
		readyValue = 1
		readyAt = now()
		if declaredNoCI {
			declaredValue = 1
		}
	}
	_, err := d.sql.Exec(`UPDATE runs SET ci_ready_at = ?, ci_ready_no_ci = ?, updated_at = ? WHERE id = ? AND ((ci_ready_at IS NULL AND ? = 1) OR (ci_ready_at IS NOT NULL AND ? = 0) OR (COALESCE(ci_ready_no_ci, 0) != ?))`, readyAt, declaredValue, now(), id, readyValue, readyValue, declaredValue)
	if err != nil {
		return fmt.Errorf("set run CI ready: %w", err)
	}
	return nil
}

// UpdateRunReviewApprovedHeadSHA replaces the run's review authority with the
// exact commit approved by the latest successfully completed full review.
func (d *DB) UpdateRunReviewApprovedHeadSHA(id, headSHA string) error {
	_, err := d.sql.Exec(`UPDATE runs SET review_approved_head_sha = ?, updated_at = ? WHERE id = ?`, headSHA, now(), id)
	if err != nil {
		return fmt.Errorf("update run review-approved head sha: %w", err)
	}
	return nil
}

// SetRunWorktreeDir records the directory this run's worktree is created in.
// The caller writes it before the directory exists, so the run's placement is
// durable from the moment anything can observe the run, and never changes
// afterwards even if the operator edits worktree_roots.
func (d *DB) SetRunWorktreeDir(id, dir string) error {
	_, err := d.sql.Exec(`UPDATE runs SET worktree_dir = ?, updated_at = ? WHERE id = ?`, dir, now(), id)
	if err != nil {
		return fmt.Errorf("set run worktree dir: %w", err)
	}
	return nil
}

// SetRunEvidenceDir records the evidence directory resolved for this run.
// A second call does not move it: existing runs stay where they were pinned,
// including when evidence_dir later points somewhere else.
func (d *DB) SetRunEvidenceDir(id, dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return fmt.Errorf("set run evidence dir: empty path")
	}
	_, err := d.sql.Exec(`UPDATE runs SET evidence_dir = ?, updated_at = ? WHERE id = ? AND evidence_dir IS NULL`, dir, now(), id)
	if err != nil {
		return fmt.Errorf("set run evidence dir: %w", err)
	}
	return nil
}

// UpdateRunHeadSHA updates the run head SHA and timestamp.
func (d *DB) UpdateRunHeadSHA(id, headSHA string) error {
	_, err := d.sql.Exec(`UPDATE runs SET head_sha = ?, updated_at = ? WHERE id = ?`, headSHA, now(), id)
	if err != nil {
		return fmt.Errorf("update run head sha: %w", err)
	}
	return nil
}

// UpdateRunHeadSHAForRevalidation records a late repair while revoking the
// previous review binding so the repaired head must pass review before push.
func (d *DB) UpdateRunHeadSHAForRevalidation(id, headSHA string) error {
	_, err := d.sql.Exec(`UPDATE runs SET head_sha = ?, review_approved_head_sha = NULL, updated_at = ? WHERE id = ?`, headSHA, now(), id)
	if err != nil {
		return fmt.Errorf("update run head sha for revalidation: %w", err)
	}
	return nil
}

// UpdateRunHeadSHAWithCarriedReview records a late repair that was proven to
// be a pure replay of the approved commits and moves the review approval to
// it in the same write. The update applies only while the run still holds
// approvedHeadSHA as its approval, so an approval revoked or replaced in the
// meantime is never resurrected onto the new head; it reports whether the
// carry was recorded.
//
// The same write marks a Test restart pending. The carried head has not been
// through Test onward yet, and the outcome that asks for that restart does not
// survive a later fix response or a daemon restart while the CI step is
// parked; the durable flag does, until UpdateRunPublication settles it.
func (d *DB) UpdateRunHeadSHAWithCarriedReview(id, approvedHeadSHA, headSHA string) (bool, error) {
	result, err := d.sql.Exec(`UPDATE runs SET head_sha = ?, review_approved_head_sha = ?, ci_test_restart_pending = 1, updated_at = ? WHERE id = ? AND review_approved_head_sha = ?`, headSHA, headSHA, now(), id, approvedHeadSHA)
	if err != nil {
		return false, fmt.Errorf("update run head sha with carried review: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("update run head sha with carried review: %w", err)
	}
	return rows == 1, nil
}

// RunTestRestartPending reports whether a carried review approval still
// awaits its restart at Test (see UpdateRunHeadSHAWithCarriedReview).
func (d *DB) RunTestRestartPending(id string) (bool, error) {
	var pending bool
	if err := d.sql.QueryRow(`SELECT ci_test_restart_pending FROM runs WHERE id = ?`, id).Scan(&pending); err != nil {
		return false, fmt.Errorf("read run test restart pending: %w", err)
	}
	return pending, nil
}

// UpdateRunError sets the error message on a run.
func (d *DB) UpdateRunError(id, errMsg string) error {
	return d.UpdateRunErrorStatus(id, errMsg, types.RunFailed)
}

// UpdateRunErrorStatus sets the error message and terminal status on a run.
func (d *DB) UpdateRunErrorStatus(id, errMsg string, status types.RunStatus) error {
	_, err := d.sql.Exec(`UPDATE runs SET error = ?, status = ?, push_active = 0, terminal_head_verified_at = NULL, updated_at = ? WHERE id = ?`, errMsg, status, now(), id)
	if err != nil {
		return fmt.Errorf("update run error: %w", err)
	}
	return nil
}

func (d *DB) UpdateRunErrorStatusWithVerifiedHead(id, errMsg string, status types.RunStatus, headSHA string) error {
	ts := now()
	_, err := d.sql.Exec(`UPDATE runs SET error = ?, status = ?, head_sha = ?, push_active = 0, terminal_head_verified_at = ?, updated_at = ? WHERE id = ?`, errMsg, status, headSHA, ts, ts, id)
	if err != nil {
		return fmt.Errorf("update run error with verified head: %w", err)
	}
	return nil
}

func (d *DB) UpdateRunStatusWithVerifiedHead(id string, status types.RunStatus, headSHA string) error {
	ts := now()
	_, err := d.sql.Exec(`UPDATE runs SET status = ?, head_sha = ?, push_active = 0, terminal_head_verified_at = ?, updated_at = ? WHERE id = ?`, status, headSHA, ts, ts, id)
	if err != nil {
		return fmt.Errorf("update run status with verified head: %w", err)
	}
	return nil
}

func (d *DB) VerifyTerminalRunHeadRewrite(id string, status types.RunStatus, recordedHead, liveHead string) (bool, error) {
	ts := now()
	result, err := d.sql.Exec(`UPDATE runs SET head_sha = ?, push_active = 0, terminal_head_verified_at = ?, updated_at = ? WHERE id = ? AND status = ? AND head_sha = ? AND review_approved_head_sha = ? AND terminal_head_verified_at IS NULL AND custody_returned_at IS NULL`, liveHead, ts, ts, id, status, recordedHead, recordedHead)
	if err != nil {
		return false, fmt.Errorf("verify terminal run head rewrite: %w", err)
	}
	updated, err := result.RowsAffected()
	return updated == 1, err
}

// VerifyTerminalRunRecordedHead stamps a terminal run's recorded head as its
// verified head without moving it. It is a compare-and-swap on everything the
// caller's proof read - status, recorded head, review authority, no earlier
// stamp, custody not yet returned - so a run that changed while the proof was
// being built is left alone and the caller refuses.
func (d *DB) VerifyTerminalRunRecordedHead(id string, status types.RunStatus, recordedHead, reviewedHead string) (bool, error) {
	ts := now()
	result, err := d.sql.Exec(`UPDATE runs SET push_active = 0, terminal_head_verified_at = ?, updated_at = ? WHERE id = ? AND status = ? AND head_sha = ? AND review_approved_head_sha = ? AND terminal_head_verified_at IS NULL AND custody_returned_at IS NULL`, ts, ts, id, status, recordedHead, reviewedHead)
	if err != nil {
		return false, fmt.Errorf("verify terminal run recorded head: %w", err)
	}
	updated, err := result.RowsAffected()
	return updated == 1, err
}

// VerifyTerminalRunUnmovedSubmittedHead stamps a terminal run's recorded head
// as its verified head when the run never moved off the submitted head and never
// recorded review authority, so it holds no pipeline commit. It is a
// compare-and-swap on everything the caller's proof read.
func (d *DB) VerifyTerminalRunUnmovedSubmittedHead(id string, status types.RunStatus, recordedHead string) (bool, error) {
	ts := now()
	result, err := d.sql.Exec(`UPDATE runs SET push_active = 0, terminal_head_verified_at = ?, updated_at = ? WHERE id = ? AND status = ? AND head_sha = ? AND submitted_head_sha = ? AND review_approved_head_sha IS NULL AND terminal_head_verified_at IS NULL AND custody_returned_at IS NULL`, ts, ts, id, status, recordedHead, recordedHead)
	if err != nil {
		return false, fmt.Errorf("verify terminal run unmoved submitted head: %w", err)
	}
	updated, err := result.RowsAffected()
	return updated == 1, err
}

// RecordRunTerminalHeadEvidence records a managed worktree head that was
// verified immediately before crash recovery makes the run terminal. The
// subsequent stale-run status transition deliberately preserves this stamp.
func (d *DB) RecordRunTerminalHeadEvidence(id, headSHA string) error {
	ts := now()
	_, err := d.sql.Exec(`UPDATE runs SET head_sha = ?, terminal_head_verified_at = ?, updated_at = ? WHERE id = ? AND status IN (?, ?)`,
		headSHA, ts, ts, id, types.RunPending, types.RunRunning)
	return err
}

// RunIntentSourceAgent is the intent_source value stamped when the driving
// agent supplied the intent explicitly via `axi run --intent`. It marks an
// authoritative, author-stated goal (score 1) as opposed to a transcript
// inference (whose source is the matched agent name: "claude", "codex", ...).
// Prompt-construction code branches on this to frame an explicit intent as
// authoritative acceptance criteria rather than a low-confidence hint.
const RunIntentSourceAgent = "agent"

// RunIntentSourceRerun marks an authoritative intent inherited from the run
// selected for a rerun. It remains authoritative, but the distinct value keeps
// inherited intent inspectable instead of confusing it with a new override.
const RunIntentSourceRerun = "rerun"

// IsAuthoritativeRunIntentSource reports whether a run's intent came from an
// explicit operator/agent contract, either directly or through rerun
// inheritance.
func IsAuthoritativeRunIntentSource(source string) bool {
	return source == RunIntentSourceAgent || source == RunIntentSourceRerun
}

// RunIntent carries the four intent-related columns persisted on a run.
type RunIntent struct {
	Summary   string
	Source    string
	SessionID string
	Score     float64
}

// SetRunIntentCheck pins the merged admission policy for the run. It may be
// written once after insertion and cannot be changed afterward.
func (d *DB) SetRunIntentCheck(id, policyJSON string) error {
	result, err := d.sql.Exec(`UPDATE runs SET intent_check_json = ? WHERE id = ? AND intent_check_json IS NULL`, policyJSON, id)
	if err != nil {
		return fmt.Errorf("pin run intent check: %w", err)
	}
	if changed, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("pin run intent check: %w", err)
	} else if changed != 1 {
		return fmt.Errorf("pin run intent check: run is missing or policy is already pinned")
	}
	return nil
}

// UpdateRunIntent persists the inferred user intent for a run.
func (d *DB) UpdateRunIntent(id string, intent RunIntent) error {
	_, err := d.sql.Exec(
		`UPDATE runs SET intent = ?, intent_source = ?, intent_session_id = ?, intent_score = ?, updated_at = ? WHERE id = ?`,
		intent.Summary, intent.Source, intent.SessionID, intent.Score, now(), id,
	)
	if err != nil {
		return fmt.Errorf("update run intent: %w", err)
	}
	return nil
}

// ErrClosingIssueRefsLocked reports that a PR body composition already sampled
// a run's closing issue references, so a later update cannot reach the Issues section. It is
// the fail-closed half of the claim protocol described on
// ClaimClosingIssueRefsForPRBody: callers must surface it rather than treat the
// write as applied.
var ErrClosingIssueRefsLocked = errors.New("closing issue references already consumed by PR body composition")

// UpdateRunClosingIssueRefs sets the canonical closing issue references on a
// run record. The PR step renders them in its stable Issues section.
//
// The write is refused with ErrClosingIssueRefsLocked once the PR step has claimed
// the value (closing_issue_refs_locked_at is non-NULL). Reporting success for a write
// that can no longer change the PR body is the race this guard closes: the
// reattach path in `axi run --closes` would otherwise tell the caller the link
// was applied while the already-composed body shipped without it.
func (d *DB) UpdateRunClosingIssueRefs(id string, refs []string) error {
	encoded, err := closingissues.Encode(refs)
	if err != nil {
		return fmt.Errorf("update run closing issue references: %w", err)
	}
	var value any
	if encoded != "" {
		value = encoded
	}
	res, err := d.sql.Exec(
		`UPDATE runs SET closing_issue_refs = ?, updated_at = ? WHERE id = ? AND closing_issue_refs_locked_at IS NULL`,
		value, now(), id,
	)
	if err != nil {
		return fmt.Errorf("update run closing issue references: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("update run closing issue references: %w", err)
	}
	if affected > 0 {
		return nil
	}
	// No row changed: either the run is gone or its closing issue references are locked.
	// Distinguish the two so a missing run does not masquerade as a race.
	var locked sql.NullInt64
	switch err := d.sql.QueryRow(`SELECT closing_issue_refs_locked_at FROM runs WHERE id = ?`, id).Scan(&locked); {
	case err == sql.ErrNoRows:
		return fmt.Errorf("update run closing issue references: run not found: %s", id)
	case err != nil:
		return fmt.Errorf("update run closing issue references: %w", err)
	case locked.Valid:
		return ErrClosingIssueRefsLocked
	default:
		// The lock was released between the update and this read, which the
		// claim protocol never does. Treat an unexplained no-op as a failure
		// rather than reporting a write that did not happen.
		return fmt.Errorf("update run closing issue references: no row updated for run %s", id)
	}
}

// MergeRunClosingIssueRefs adds refs to an unclaimed run without dropping
// values supplied when the run started or by an earlier reattachment.
func (d *DB) MergeRunClosingIssueRefs(id string, refs []string) error {
	incoming, err := closingissues.Normalize(refs)
	if err != nil {
		return fmt.Errorf("merge run closing issue references: %w", err)
	}
	if len(incoming) == 0 {
		return nil
	}

	tx, err := d.sql.Begin()
	if err != nil {
		return fmt.Errorf("merge run closing issue references: %w", err)
	}
	defer tx.Rollback()

	var storedRefs sql.NullString
	var lockedAt sql.NullInt64
	if err := tx.QueryRow(
		`SELECT closing_issue_refs, closing_issue_refs_locked_at FROM runs WHERE id = ?`, id,
	).Scan(&storedRefs, &lockedAt); err != nil {
		if err == sql.ErrNoRows {
			return fmt.Errorf("merge run closing issue references: run not found: %s", id)
		}
		return fmt.Errorf("merge run closing issue references: %w", err)
	}
	existing, err := closingissues.Decode(storedRefs.String)
	if err != nil {
		return fmt.Errorf("merge run closing issue references: %w", err)
	}
	if closingissues.Covers(existing, incoming) {
		// Already recorded (for example at run creation from the same
		// --closes values), so nothing can be missed even after the claim.
		return nil
	}
	if lockedAt.Valid {
		return ErrClosingIssueRefsLocked
	}
	encoded, err := closingissues.Encode(append(existing, incoming...))
	if err != nil {
		return fmt.Errorf("merge run closing issue references: %w", err)
	}
	res, err := tx.Exec(
		`UPDATE runs SET closing_issue_refs = ?, updated_at = ? WHERE id = ? AND closing_issue_refs_locked_at IS NULL`,
		encoded, now(), id,
	)
	if err != nil {
		return fmt.Errorf("merge run closing issue references: %w", err)
	}
	if affected, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("merge run closing issue references: %w", err)
	} else if affected == 0 {
		return ErrClosingIssueRefsLocked
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("merge run closing issue references: %w", err)
	}
	return nil
}

// ClaimClosingIssueRefsForPRBody returns the run's closing issue references and
// marks them as consumed by PR body composition in one transaction. After the claim, a
// concurrent UpdateRunClosingIssueRefs fails with ErrClosingIssueRefsLocked instead of
// silently landing too late to appear in the composed body.
//
// The claim is deliberately never released. A PR step that runs again (a
// resume, or a later update of an existing PR) recomposes from the value it
// already claimed, so refusing the late write stays correct; the caller is told
// to edit the PR or start a fresh run rather than being told a link was added
// that never appears.
func (d *DB) ClaimClosingIssueRefsForPRBody(id string) ([]string, error) {
	tx, err := d.sql.Begin()
	if err != nil {
		return nil, fmt.Errorf("claim closing issue references: %w", err)
	}
	defer tx.Rollback()

	var storedRefs sql.NullString
	var lockedAt sql.NullInt64
	err = tx.QueryRow(
		`SELECT closing_issue_refs, closing_issue_refs_locked_at FROM runs WHERE id = ?`, id,
	).Scan(&storedRefs, &lockedAt)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("claim closing issue references: run not found: %s", id)
	}
	if err != nil {
		return nil, fmt.Errorf("claim closing issue references: %w", err)
	}

	if !lockedAt.Valid {
		if _, err := tx.Exec(
			`UPDATE runs SET closing_issue_refs_locked_at = ? WHERE id = ? AND closing_issue_refs_locked_at IS NULL`,
			now(), id,
		); err != nil {
			return nil, fmt.Errorf("claim closing issue references: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("claim closing issue references: %w", err)
	}
	refs, err := closingissues.Decode(storedRefs.String)
	if err != nil {
		return nil, fmt.Errorf("claim closing issue references: %w", err)
	}
	return refs, nil
}

// SetRunAwaitingAgent marks a run as parked awaiting the driving agent,
// stamping awaiting_agent_since with the current time. Called by the executor
// when a step enters a gate (awaiting_approval / fix_review). This is a pollable
// observability signal only; it does not change gate resolution.
func (d *DB) SetRunAwaitingAgent(id string) error {
	ts := now()
	_, err := d.sql.Exec(`UPDATE runs SET awaiting_agent_since = ?, updated_at = ? WHERE id = ?`, ts, ts, id)
	if err != nil {
		return fmt.Errorf("set run awaiting agent: %w", err)
	}
	return nil
}

// ClearRunAwaitingAgent clears the awaiting-agent marker on a run. Called by the
// executor the moment the agent responds (or the approval wait is cancelled) and
// the run resumes, so awaiting_agent_since is non-nil exactly while a gate is
// actually parked.
func (d *DB) ClearRunAwaitingAgent(id string) error {
	_, err := d.sql.Exec(`UPDATE runs SET awaiting_agent_since = NULL, updated_at = ? WHERE id = ?`, now(), id)
	if err != nil {
		return fmt.Errorf("clear run awaiting agent: %w", err)
	}
	return nil
}

// AddRunParkedDuration accumulates parked-at-gate wall time onto a run's
// total. Called by the executor when a gate wait ends.
func (d *DB) AddRunParkedDuration(id string, ms int64) error {
	if ms <= 0 {
		return nil
	}
	_, err := d.sql.Exec(`UPDATE runs SET parked_ms = COALESCE(parked_ms, 0) + ?, updated_at = ? WHERE id = ?`, ms, now(), id)
	if err != nil {
		return fmt.Errorf("add run parked duration: %w", err)
	}
	return nil
}

func (d *DB) CompleteRunAwaitingAgent(id string, ms int64) error {
	if ms < 0 {
		ms = 0
	}
	_, err := d.sql.Exec(
		`UPDATE runs SET awaiting_agent_since = NULL,
			parked_ms = COALESCE(parked_ms, 0) + CASE WHEN awaiting_agent_since IS NOT NULL THEN ? ELSE 0 END,
			updated_at = ? WHERE id = ?`,
		ms, now(), id,
	)
	if err != nil {
		return fmt.Errorf("complete run awaiting agent: %w", err)
	}
	return nil
}

// RecoverStaleRuns recovers any runs stuck in pending/running status after a
// previous daemon crash. Runs interrupted while monitoring CI for an already
// created PR are preserved as a non-failure outcome; all other stale runs are
// failed. Returns the number of recovered runs.
func (d *DB) RecoverStaleRuns(errMsg string) (int, error) {
	return d.RecoverStaleRunsExcept(errMsg, nil)
}

// RecoverStaleRunsExcept marks active runs as failed unless their IDs appear
// in preserved. Callers use preserved only after independently proving a run
// can be reconstructed safely.
func (d *DB) RecoverStaleRunsExcept(errMsg string, preserved map[string]struct{}) (int, error) {
	ts := now()

	tx, err := d.sql.Begin()
	if err != nil {
		return 0, fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback()

	placeholders, args := recoveryExclusionClause(preserved)

	// Older recovery paths left push ownership on terminal CI monitors.
	// Repair those rows without changing publication or custody evidence.
	_, err = tx.Exec(
		`UPDATE runs SET push_active = 0 WHERE push_active = 1 AND status IN (?, ?, ?, ?, ?)`,
		types.RunCompleted, types.RunFailed, types.RunCancelled, types.RunChecksPassed, types.RunCIMonitorInterrupted,
	)
	if err != nil {
		return 0, fmt.Errorf("release terminal push ownership: %w", err)
	}

	readyArgs := []any{types.RunChecksPassed, ts, types.RunPending, types.RunRunning, types.StepCI, types.StepStatusCompleted}
	readyArgs = append(readyArgs, args...)
	readyResult, err := tx.Exec(
		`UPDATE runs SET status = ?, error = NULL, push_active = 0,
		 awaiting_agent_since = NULL, updated_at = ?
		 WHERE status IN (?, ?) AND ci_ready_at IS NOT NULL AND ci_released_at IS NOT NULL
		   AND lower(trim(pr_state)) = 'open'
		   AND EXISTS (
		       SELECT 1 FROM step_results ci
		       WHERE ci.run_id = runs.id AND ci.step_name = ? AND ci.status = ?
		   )`+placeholders,
		readyArgs...,
	)
	if err != nil {
		return 0, fmt.Errorf("recover completed CI runs: %w", err)
	}
	readyCount, err := readyResult.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("completed CI rows affected: %w", err)
	}

	// A daemon restart during the long-lived CI monitor should not turn an
	// already-pushed PR into a failed run. Recover those runs before the broad
	// failure update below so the hard-fail path keeps handling mid-pipeline
	// crashes unchanged. Preserved runs are excluded: those are parked CI runs
	// the caller resumes and reconciles against live PR state, so that
	// more-specific recovery path owns them instead of this coarse marking.
	ciArgs := []any{
		types.RunCIMonitorInterrupted, types.RunCIMonitorInterruptedReason, ts,
		types.RunPending, types.RunRunning,
		types.StepCI,
		types.StepStatusRunning, types.StepStatusAwaitingApproval, types.StepStatusFixing, types.StepStatusFixReview,
		types.StepCI,
		types.StepStatusRunning, types.StepStatusAwaitingApproval, types.StepStatusFixing, types.StepStatusFixReview,
	}
	ciArgs = append(ciArgs, args...)
	ciResult, err := tx.Exec(
		`UPDATE runs
		 SET status = ?, error = ?, push_active = 0, awaiting_agent_since = NULL, updated_at = ?
		 WHERE status IN (?, ?)
		   AND pr_url IS NOT NULL
		   AND pr_url <> ''
		   AND EXISTS (
		       SELECT 1 FROM step_results ci
		       WHERE ci.run_id = runs.id
		         AND ci.step_name = ?
		         AND ci.status IN (?, ?, ?, ?)
		   )
		   AND NOT EXISTS (
		       SELECT 1 FROM step_results active
		       WHERE active.run_id = runs.id
		         AND active.step_name <> ?
		         AND active.status IN (?, ?, ?, ?)
		   )`+placeholders,
		ciArgs...,
	)
	if err != nil {
		return 0, fmt.Errorf("recover interrupted ci monitor runs: %w", err)
	}
	ciCount, err := ciResult.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("ci rows affected: %w", err)
	}

	// Mark the CI monitor step for each run just recovered above as skipped so
	// the broad step-failure update below leaves it alone.
	_, err = tx.Exec(
		`UPDATE step_results
		 SET status = ?, error = ?, completed_at = ?
		 WHERE step_name = ?
		   AND status IN (?, ?, ?, ?)
		   AND run_id IN (
		       SELECT id FROM runs
		       WHERE status = ?
		         AND error = ?
		         AND updated_at = ?
		   )`,
		types.StepStatusSkipped, types.RunCIMonitorInterruptedReason, ts,
		types.StepCI,
		types.StepStatusRunning, types.StepStatusAwaitingApproval, types.StepStatusFixing, types.StepStatusFixReview,
		types.RunCIMonitorInterrupted, types.RunCIMonitorInterruptedReason, ts,
	)
	if err != nil {
		return 0, fmt.Errorf("recover interrupted ci monitor steps: %w", err)
	}

	// Fail stale steps (running, awaiting_approval, fixing, fix_review) for
	// pending/running runs, excluding preserved runs. The CI monitor runs
	// recovered above are no longer pending/running, so they are left alone.
	stepArgs := []any{
		types.StepStatusFailed, errMsg, ts,
		types.StepStatusRunning, types.StepStatusAwaitingApproval, types.StepStatusFixing, types.StepStatusFixReview,
		types.RunPending, types.RunRunning,
	}
	stepArgs = append(stepArgs, args...)
	_, err = tx.Exec(
		`UPDATE step_results SET status = ?, error = ?, completed_at = ?
		 WHERE status IN (?, ?, ?, ?) AND run_id IN (
			SELECT id FROM runs WHERE status IN (?, ?)`+placeholders+`
		 )`,
		stepArgs...,
	)
	if err != nil {
		return 0, fmt.Errorf("recover stale steps: %w", err)
	}

	// Fail stale runs. Clear any awaiting-agent marker so a recovered (now
	// failed) run is never reported as still parked awaiting the agent,
	// accumulating the marker's elapsed time into the run's parked total so
	// the parked evidence survives the crash.
	runArgs := []any{types.RunFailed, errMsg, ts, ts, ts, types.RunPending, types.RunRunning}
	runArgs = append(runArgs, args...)
	result, err := tx.Exec(
		`UPDATE runs SET status = ?, error = ?, push_active = 0,
			parked_ms = COALESCE(parked_ms, 0) + CASE
				WHEN awaiting_agent_since IS NOT NULL AND ? > awaiting_agent_since
				THEN (? - awaiting_agent_since) * 1000 ELSE 0 END,
			awaiting_agent_since = NULL, updated_at = ? WHERE status IN (?, ?)`+placeholders,
		runArgs...,
	)
	if err != nil {
		return 0, fmt.Errorf("recover stale runs: %w", err)
	}

	count, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("rows affected: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit transaction: %w", err)
	}
	return int(readyCount + ciCount + count), nil
}

func recoveryExclusionClause(preserved map[string]struct{}) (string, []any) {
	if len(preserved) == 0 {
		return "", nil
	}
	args := make([]any, 0, len(preserved))
	placeholders := make([]string, 0, len(preserved))
	for id := range preserved {
		placeholders = append(placeholders, "?")
		args = append(args, id)
	}
	return " AND id NOT IN (" + strings.Join(placeholders, ", ") + ")", args
}

// GetRunGates returns the gate list pinned to a run at creation, or the empty
// string for a run that pinned none. The payload is opaque here: config owns
// its shape (config.MarshalGates/ParseGates), and the database only guarantees
// that what was written survives a restart.
func (d *DB) GetRunGates(id string) (string, error) {
	var gates sql.NullString
	err := d.sql.QueryRow(`SELECT gates_json FROM runs WHERE id = ?`, id).Scan(&gates)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("get run gates: %w", err)
	}
	return gates.String, nil
}

// SetRunGates records the repository-declared gates this run executes. The
// caller writes it once, at run creation, before the executor can record a
// single step, so the run's step sequence is fixed from the moment anything can
// observe it and stays fixed even if the trusted default branch's gates change
// while the run is in flight.
func (d *DB) SetRunGates(id, gates string) error {
	_, err := d.sql.Exec(`UPDATE runs SET gates_json = ?, updated_at = ? WHERE id = ?`, gates, now(), id)
	if err != nil {
		return fmt.Errorf("set run gates: %w", err)
	}
	return nil
}

// SetRunQuotaRouting records (or amends) one run's quota-aware agent
// ordering payload. The daemon owns the read-modify-write: it reads the run's
// record, appends a mid-run switch, and writes the whole record back, so the
// database stores an opaque JSON blob exactly as it does for the CI rerun
// state.
func (d *DB) SetRunQuotaRouting(id, payload string) error {
	_, err := d.sql.Exec(`UPDATE runs SET quota_routing = ?, updated_at = ? WHERE id = ?`, payload, now(), id)
	if err != nil {
		return fmt.Errorf("set run quota routing: %w", err)
	}
	return nil
}

// GetRunQuotaRouting returns the run's stored quota-routing payload, or the
// empty string when the run has none (feature off, or a pre-feature run).
func (d *DB) GetRunQuotaRouting(id string) (string, error) {
	var payload sql.NullString
	err := d.sql.QueryRow(`SELECT quota_routing FROM runs WHERE id = ?`, id).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("get run quota routing: %w", err)
	}
	return payload.String, nil
}

// GetRunCIRerunState returns the CI step's persisted rerun budget for a run, or
// the empty string when the run has never spent one. The payload is opaque
// here: the CI step owns its shape, and the database only guarantees that what
// was written survives a restart.
func (d *DB) GetRunCIRerunState(id string) (string, error) {
	var state sql.NullString
	err := d.sql.QueryRow(`SELECT ci_rerun_state FROM runs WHERE id = ?`, id).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("get run ci rerun state: %w", err)
	}
	return state.String, nil
}

// SetRunCIRerunState persists the CI step's rerun budget. The CI step calls
// this before asking the provider to re-run a check, so a crash between the
// reservation and the request costs the budget instead of handing the recovered
// run a rerun the limit already accounted for.
func (d *DB) SetRunCIRerunState(id, state string) error {
	_, err := d.sql.Exec(`UPDATE runs SET ci_rerun_state = ?, updated_at = ? WHERE id = ?`, state, now(), id)
	if err != nil {
		return fmt.Errorf("set run ci rerun state: %w", err)
	}
	return nil
}

func (d *DB) GetRunEvidenceDirs() ([]string, error) {
	rows, err := d.sql.Query(`SELECT DISTINCT evidence_dir FROM runs WHERE evidence_dir IS NOT NULL AND evidence_dir != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var dirs []string
	for rows.Next() {
		var dir string
		if err := rows.Scan(&dir); err != nil {
			return nil, err
		}
		dirs = append(dirs, dir)
	}
	return dirs, rows.Err()
}

func (d *DB) GetRunWorktreeDirs() ([]string, error) {
	rows, err := d.sql.Query(`SELECT DISTINCT worktree_dir FROM runs WHERE worktree_dir IS NOT NULL AND worktree_dir != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var dirs []string
	for rows.Next() {
		var dir string
		if err := rows.Scan(&dir); err != nil {
			return nil, err
		}
		dirs = append(dirs, dir)
	}
	return dirs, rows.Err()
}
