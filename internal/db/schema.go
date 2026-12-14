package db

const schemaSQL = `
CREATE TABLE IF NOT EXISTS repos (
    id             TEXT PRIMARY KEY,
    working_path   TEXT NOT NULL UNIQUE,
    upstream_url   TEXT NOT NULL,
    fork_url       TEXT,
    default_branch TEXT NOT NULL DEFAULT 'main',
    created_at     INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS runs (
    id                   TEXT PRIMARY KEY,
    repo_id              TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    branch               TEXT NOT NULL,
    head_sha                TEXT NOT NULL,
    base_sha                TEXT NOT NULL,
    worktree_dir            TEXT,
    evidence_dir            TEXT,
	transcript_homes        TEXT,
    submitted_head_sha      TEXT,
    no_mistakes_version     TEXT,
    no_mistakes_build_sha   TEXT,
    review_approved_head_sha TEXT,
    status                  TEXT NOT NULL DEFAULT 'pending',
    pr_url                  TEXT,
    pr_state                TEXT,
    pr_state_observed_at    INTEGER,
    ci_ready_at             INTEGER,
    ci_ready_no_ci          INTEGER NOT NULL DEFAULT 0,
    ci_released_at          INTEGER,
    last_pushed_sha         TEXT,
    push_target_kind        TEXT,
    push_target_fingerprint TEXT,
    push_ref                TEXT,
    last_pushed_at          INTEGER,
    push_generation         INTEGER,
    push_active             INTEGER NOT NULL DEFAULT 0,
    terminal_head_verified_at INTEGER,
    gates_json              TEXT,
    error                   TEXT,
    awaiting_agent_since INTEGER,
    parked_ms            INTEGER,
    launch_nonce         TEXT,
    launch_validation_generation TEXT,
    launch_intent_digest TEXT,
    launch_receipt_claimed_at INTEGER,
    pr_base_branch       TEXT,
    observed_base_branch TEXT,
    omit_intent          INTEGER NOT NULL DEFAULT 0,
    pi_profile           TEXT,
	 reviewer_profile     TEXT,
    verification_plan    TEXT,
    caller_restrictions  TEXT,
    created_at           INTEGER NOT NULL,
    updated_at           INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS run_commit_identities (
    run_id TEXT PRIMARY KEY REFERENCES runs(id) ON DELETE CASCADE,
    identity_json TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS step_results (
    id               TEXT PRIMARY KEY,
    run_id           TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    step_name        TEXT NOT NULL,
    step_order       INTEGER NOT NULL,
    status           TEXT NOT NULL DEFAULT 'pending',
    exit_code        INTEGER,
    duration_ms      INTEGER,
    log_path         TEXT,
    findings_json    TEXT,
    error            TEXT,
    started_at       INTEGER,
    round_started_at INTEGER,
    completed_at     INTEGER,
    last_activity_at INTEGER,
    last_activity    TEXT,
    agent_pid        INTEGER,
    auto_fix_limit              INTEGER,
    review_max_fix_rounds        INTEGER,
    ci_fix_attempts             INTEGER NOT NULL DEFAULT 0,
    override_reason             TEXT,
    response_origin             TEXT NOT NULL DEFAULT 'unknown'
);

CREATE TABLE IF NOT EXISTS step_rounds (
    id                   TEXT PRIMARY KEY,
    step_result_id       TEXT NOT NULL REFERENCES step_results(id) ON DELETE CASCADE,
    round                INTEGER NOT NULL,
    trigger_type         TEXT NOT NULL,
    findings_json        TEXT,
    reviewed_head_sha    TEXT,
    starting_head_sha    TEXT,
    trusted_config_sha   TEXT,
    global_config_yaml   BLOB,
    repo_config_yaml     BLOB,
    user_findings_json   TEXT,
    selected_finding_ids TEXT,
    selection_source     TEXT,
    response_origin      TEXT NOT NULL DEFAULT 'unknown',
    fix_summary          TEXT,
    repair_published     INTEGER NOT NULL DEFAULT 0,
    duration_ms          INTEGER NOT NULL,
    created_at           INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS agent_invocations (
    id                    TEXT PRIMARY KEY,
    run_id                TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    step_name             TEXT NOT NULL,
    round                 INTEGER NOT NULL,
    purpose               TEXT NOT NULL,
    agent                 TEXT NOT NULL,
    model                 TEXT,
    model_provider        TEXT,
    configured_model      TEXT,
    session_mode          TEXT NOT NULL,
    session_key           TEXT,
    fallback_reason       TEXT,
    started_at            INTEGER NOT NULL,
    completed_at          INTEGER NOT NULL,
    duration_ms           INTEGER NOT NULL,
    subprocess_wait_ms    INTEGER,
    exit_status           TEXT NOT NULL,
    failure_category      TEXT,
    input_tokens          INTEGER,
    output_tokens         INTEGER,
    cache_read_tokens     INTEGER,
    cache_creation_tokens INTEGER,
    fresh_input_tokens    INTEGER,
    reasoning_tokens      INTEGER,
    delta_input_tokens    INTEGER,
    delta_output_tokens   INTEGER,
    delta_cache_read_tokens INTEGER,
    model_roundtrips      INTEGER,
    tool_calls            INTEGER,
    tool_wait_calls       INTEGER,
    tool_test_lint_calls  INTEGER,
    tool_edit_calls       INTEGER,
    tool_read_calls       INTEGER,
    tool_git_calls        INTEGER,
    tool_other_calls      INTEGER,
    workload_files        INTEGER,
    workload_lines        INTEGER,
    finding_count         INTEGER
);

CREATE INDEX IF NOT EXISTS idx_agent_invocations_run_started_id
    ON agent_invocations (run_id, started_at, id);

-- A recovery archive is an append-only provenance snapshot binding one exact
-- existing archive ref to the terminal run whose later head it preserves.
-- owner_run_id is the lookup association; run_id is deliberately repeated in
-- the immutable evidence so malformed or cross-bound records fail closed.
CREATE TABLE IF NOT EXISTS recovery_archives (
    id                 TEXT PRIMARY KEY,
    owner_run_id       TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    repo_id            TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    run_id             TEXT NOT NULL,
    branch             TEXT NOT NULL,
    required_head_sha  TEXT NOT NULL,
    preserved_head_sha TEXT NOT NULL,
    archive_ref        TEXT NOT NULL,
    created_at         INTEGER NOT NULL,
    UNIQUE (owner_run_id, archive_ref)
);

CREATE INDEX IF NOT EXISTS idx_recovery_archives_owner_created_id
    ON recovery_archives (owner_run_id, created_at, id);

CREATE TABLE IF NOT EXISTS run_agent_sessions (
    run_id     TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    role       TEXT NOT NULL,
    agent      TEXT NOT NULL,
    session_id TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (run_id, role)
);

-- User-attachment URLs are durable for the life of a run so restarting the
-- pipeline from Review can render the same evidence without uploading another
-- orphaned GitHub asset. The digest prevents reuse if a file is overwritten at
-- the same path during a repair.
CREATE TABLE IF NOT EXISTS run_media_attachments (
    run_id    TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    path      TEXT NOT NULL,
    digest    TEXT NOT NULL,
    url       TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (run_id, path)
);

-- GitLab project uploads already sent for an evidence file's contents.
-- Keyed by project and digest, not by run, so a later PR rewrite of the same
-- bytes reuses the markdown instead of posting another upload.
CREATE TABLE IF NOT EXISTS gitlab_evidence_uploads (
    project_path TEXT NOT NULL,
    digest       TEXT NOT NULL,
    markdown     TEXT NOT NULL,
    created_at   INTEGER NOT NULL,
    PRIMARY KEY (project_path, digest)
);

CREATE TABLE IF NOT EXISTS intent_cache (
    cache_key   TEXT PRIMARY KEY,
    summary     TEXT NOT NULL,
    agent_name  TEXT NOT NULL,
    session_id  TEXT NOT NULL,
    created_at  INTEGER NOT NULL
);

-- Answers a human gave to a review turn's questions, keyed by branch so the
-- next COLD reviewer - in this run or any later one - reads what is already
-- settled. A mid-turn answer is not a gate response, so it cannot ride the
-- step_rounds decision channel; nothing deletes these rows, for the same
-- reason nothing deletes a branch decision. PRIMARY KEY per
-- branch+question+run+ask: a correction to the SAME ask replaces its earlier
-- answer, two runs that both happen to use the question id "q1" - ids are
-- chosen by the agent and unique only by accident - keep their own rows
-- instead of one overwriting the other's settled decision, and a re-ask of an
-- id WITHIN one run (a cold rereview in a fix round is shown only the
-- still-open questions, so it starts numbering at q1 again) records its own
-- decision instead of overwriting the earlier ask's.
CREATE TABLE IF NOT EXISTS review_questions (
    repo_id      TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    branch       TEXT NOT NULL,
    question_id  TEXT NOT NULL,
    run_id       TEXT NOT NULL,
    ask_ordinal  INTEGER NOT NULL,
    question     TEXT NOT NULL,
    options_json TEXT,
    file         TEXT,
    line         INTEGER,
    answer       TEXT NOT NULL,
    answered_by  TEXT,
    answered_at  TEXT,
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL,
    PRIMARY KEY (repo_id, branch, question_id, run_id, ask_ordinal)
);

-- Per-branch range of pipeline-authored commits whose re-review did not
-- complete. The next run's initial review reads this so it is not cold on
-- uncertified fixer commits. PRIMARY KEY per branch: the latest uncertified
-- HEAD replaces an older range.
CREATE TABLE IF NOT EXISTS uncertified_pipeline_ranges (
    repo_id       TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    branch        TEXT NOT NULL,
    from_sha      TEXT NOT NULL,
    to_sha        TEXT NOT NULL,
    source_run_id TEXT NOT NULL,
    created_at    INTEGER NOT NULL,
    PRIMARY KEY (repo_id, branch)
);

-- One row per run that continues a failed run from its failed step (axi
-- retry): the audit trail from the original failure to the continuation,
-- whose own status is the outcome. source_run_id is UNIQUE because a failed
-- run is continued at most once; it is not a foreign key, so the trail
-- survives the source run's deletion.
CREATE TABLE IF NOT EXISTS run_retries (
    run_id              TEXT PRIMARY KEY REFERENCES runs(id) ON DELETE CASCADE,
    source_run_id       TEXT NOT NULL UNIQUE,
    step_name           TEXT NOT NULL,
    source_round        INTEGER NOT NULL,
    source_error        TEXT NOT NULL,
    checkpoint_head_sha TEXT NOT NULL,
    created_at          INTEGER NOT NULL
);

-- Push-bound heads a rewritten-remote recovery rebound into a run's binding
-- without any run having validated them. One row per repository ref: the
-- recovery's compare-and-swap is the only writer, and a later publication of
-- the exact head by any run clears it, so branch-sync reports can say that no
-- run validated the bound head until one does.
CREATE TABLE IF NOT EXISTS unvalidated_rebound_heads (
    repo_id    TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    ref        TEXT NOT NULL,
    head_sha   TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (repo_id, ref)
);
`

// migrationStatements hold additive schema changes applied to databases that
// were created before the referenced columns existed. Each statement must be
// idempotent via its error being tolerated when the column already exists.
var migrationStatements = []string{
	`ALTER TABLE runs ADD COLUMN caller_restrictions TEXT`,
	`CREATE TRIGGER IF NOT EXISTS runs_caller_restrictions_immutable BEFORE UPDATE OF caller_restrictions ON runs WHEN NEW.caller_restrictions IS NOT OLD.caller_restrictions BEGIN SELECT RAISE(ABORT, 'run caller restrictions are immutable'); END`,
	`ALTER TABLE runs ADD COLUMN verification_plan TEXT`,
	`CREATE TRIGGER IF NOT EXISTS runs_verification_plan_immutable BEFORE UPDATE OF verification_plan ON runs WHEN NEW.verification_plan IS NOT OLD.verification_plan BEGIN SELECT RAISE(ABORT, 'run verification plan is immutable'); END`,
	`ALTER TABLE runs ADD COLUMN pi_profile TEXT`,
	`ALTER TABLE runs ADD COLUMN reviewer_profile TEXT`,
	`CREATE TRIGGER IF NOT EXISTS runs_reviewer_profile_immutable BEFORE UPDATE OF reviewer_profile ON runs WHEN NEW.reviewer_profile IS NOT OLD.reviewer_profile BEGIN SELECT RAISE(ABORT, 'run reviewer profile is immutable'); END`,
	// quota_routing records one run's quota-aware agent ordering (the
	// quotarouting.Record JSON). Unlike pi_profile it is intentionally
	// mutable: a mid-run quota switch appends to the record's switch list.
	`ALTER TABLE runs ADD COLUMN quota_routing TEXT`,
	`CREATE TRIGGER IF NOT EXISTS runs_pi_profile_immutable BEFORE UPDATE OF pi_profile ON runs WHEN NEW.pi_profile IS NOT OLD.pi_profile BEGIN SELECT RAISE(ABORT, 'run Pi profile is immutable'); END`,
	`ALTER TABLE repos ADD COLUMN fork_url TEXT`,
	`ALTER TABLE step_rounds ADD COLUMN selected_finding_ids TEXT`,
	`ALTER TABLE step_rounds ADD COLUMN selection_source TEXT`,
	`ALTER TABLE step_rounds ADD COLUMN fix_summary TEXT`,
	`ALTER TABLE step_rounds ADD COLUMN repair_published INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE step_rounds ADD COLUMN user_findings_json TEXT`,
	// A parked round may retain the reviewed commit as a non-authoritative
	// candidate. Only atomic review completion promotes it onto the run.
	`ALTER TABLE step_rounds ADD COLUMN reviewed_head_sha TEXT`,
	`ALTER TABLE step_rounds ADD COLUMN starting_head_sha TEXT`,
	`ALTER TABLE step_rounds ADD COLUMN trusted_config_sha TEXT`,
	`ALTER TABLE step_rounds ADD COLUMN global_config_yaml BLOB`,
	`ALTER TABLE step_rounds ADD COLUMN repo_config_yaml BLOB`,
	`ALTER TABLE runs ADD COLUMN intent TEXT`,
	`ALTER TABLE runs ADD COLUMN intent_source TEXT`,
	`ALTER TABLE runs ADD COLUMN intent_session_id TEXT`,
	`ALTER TABLE runs ADD COLUMN intent_score REAL`,
	// Immutable admission policy snapshot: inferred intent may be extracted
	// after launch or after recovery, so it must use the policy admitted before
	// this run superseded any earlier one.
	`ALTER TABLE runs ADD COLUMN intent_check_json TEXT`,
	`CREATE TRIGGER IF NOT EXISTS runs_intent_check_immutable BEFORE UPDATE OF intent_check_json ON runs WHEN OLD.intent_check_json IS NOT NULL AND NEW.intent_check_json IS NOT OLD.intent_check_json BEGIN SELECT RAISE(ABORT, 'run intent check is immutable'); END`,
	`ALTER TABLE runs ADD COLUMN awaiting_agent_since INTEGER`,
	`ALTER TABLE runs ADD COLUMN parked_ms INTEGER`,
	// The CI step's per-check rerun budget. It is durable because a run
	// recovered after a daemon restart would otherwise get a fresh budget and
	// could issue reruns beyond the documented limit; the reservation is
	// written before the provider call, so a crash mid-request spends the
	// budget rather than silently granting a free retry.
	`ALTER TABLE runs ADD COLUMN ci_rerun_state TEXT`,
	// Branch synchronization provenance is intentionally nullable. Historical
	// rows stay unbound because mutable head_sha cannot prove a successful push.
	`ALTER TABLE runs ADD COLUMN submitted_head_sha TEXT`,
	// The directory this run's worktree was created in. It is durable because
	// placement comes from operator configuration (worktree_roots) that may be
	// edited while a run exists: recording it makes such an edit inert for
	// runs already in flight instead of retargeting their resume, diff, and
	// cleanup at a directory they were never created in. Nullable for rows
	// written before the column existed, which resolve to the default
	// <NM_HOME>/worktrees placement at read time - the only one they can have,
	// since this column shipped with the setting that moves it
	// (worktrees.RecordedDir).
	`ALTER TABLE runs ADD COLUMN worktree_dir TEXT`,
	`ALTER TABLE runs ADD COLUMN evidence_dir TEXT`,
	// Build identity is nullable for historical records. New runs record the
	// version and embedded build SHA used by the running binary.
	`ALTER TABLE runs ADD COLUMN no_mistakes_version TEXT`,
	`ALTER TABLE runs ADD COLUMN no_mistakes_build_sha TEXT`,
	// Review authority is nullable and never backfilled. A historical mutable
	// head_sha cannot prove which exact commit a completed review approved.
	`ALTER TABLE runs ADD COLUMN review_approved_head_sha TEXT`,
	`ALTER TABLE runs ADD COLUMN last_pushed_sha TEXT`,
	`ALTER TABLE runs ADD COLUMN push_target_kind TEXT`,
	`ALTER TABLE runs ADD COLUMN push_target_fingerprint TEXT`,
	`ALTER TABLE runs ADD COLUMN push_ref TEXT`,
	`ALTER TABLE runs ADD COLUMN last_pushed_at INTEGER`,
	`ALTER TABLE runs ADD COLUMN push_generation INTEGER`,
	`ALTER TABLE runs ADD COLUMN push_active INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE runs ADD COLUMN terminal_head_verified_at INTEGER`,
	`ALTER TABLE runs ADD COLUMN pr_state TEXT`,
	`ALTER TABLE runs ADD COLUMN pr_state_observed_at INTEGER`,
	`ALTER TABLE runs ADD COLUMN ci_ready_at INTEGER`,
	`ALTER TABLE runs ADD COLUMN ci_ready_no_ci INTEGER NOT NULL DEFAULT 0`,
	// The CI step's opt-in release verdict (ci.release_after_checks_pass). NULL
	// means the step never released the run there, so its terminal status can
	// never claim checks_passed for a run that merely monitored the PR.
	`ALTER TABLE runs ADD COLUMN ci_released_at INTEGER`,
	// Custody return is nullable: NULL means the pipeline still owns any
	// unpublished head this run produced; a timestamp means an explicit
	// guarded recovery ended that ownership (internal/branchsync).
	`ALTER TABLE runs ADD COLUMN custody_returned_at INTEGER`,
	// Proof bindings remain nullable for ordinary and historical rows. The
	// partial unique index is the cross-process duplicate defense.
	`ALTER TABLE runs ADD COLUMN launch_nonce TEXT`,
	`ALTER TABLE runs ADD COLUMN launch_validation_generation TEXT`,
	`ALTER TABLE runs ADD COLUMN launch_intent_digest TEXT`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_runs_repo_branch_launch_nonce ON runs (repo_id, branch, launch_nonce) WHERE launch_nonce IS NOT NULL`,
	// The first successful conditional update marks the sole `created`
	// observer; all later claims are durable replays.
	`ALTER TABLE runs ADD COLUMN launch_receipt_claimed_at INTEGER`,
	// Per-run PR target branch chosen by the operator (e.g. axi run
	// --base-branch). Nullable: absent means fall back to repo config and the
	// forge default branch.
	`ALTER TABLE runs ADD COLUMN pr_base_branch TEXT`,
	// The base branch the CI step OBSERVED on the pull request and aligned the
	// run to. It scopes a restart at Review; it is never target intent, so no
	// retarget is issued from it.
	`ALTER TABLE runs ADD COLUMN observed_base_branch TEXT`,
	// The caller-side, tighten-only decision to keep the generated Intent
	// section out of the PR body (axi run --no-publish-intent, or
	// intent.publish_intent: false in global config). Resolved once at run
	// start and stamped here so recovery and reruns inherit it instead of
	// re-reading a since-changed global config. It can only reduce
	// publication; the repository's trusted pr.publish_intent still wins
	// independently at render time.
	`ALTER TABLE runs ADD COLUMN omit_intent INTEGER NOT NULL DEFAULT 0`,
	// The start of the currently displayed execution/fix round is separate
	// from started_at, which remains the whole-step clock.
	`ALTER TABLE step_results ADD COLUMN round_started_at INTEGER`,
	`ALTER TABLE step_results ADD COLUMN last_activity_at INTEGER`,
	`ALTER TABLE step_results ADD COLUMN last_activity TEXT`,
	`ALTER TABLE step_results ADD COLUMN agent_pid INTEGER`,
	// The repository-declared extra gates this run resolved at creation. It is
	// durable for the same reason worktree_dir is: the gates come from the
	// trusted default branch, which may gain or lose one while a run is parked,
	// and recovery re-deriving them would rebuild a step sequence the run never
	// executed - failing an otherwise healthy parked run as a crash. NULL and
	// empty both mean the bare core pipeline, which is the only sequence a row
	// written before this column existed can have had.
	`ALTER TABLE runs ADD COLUMN gates_json TEXT`,
	`ALTER TABLE step_results ADD COLUMN auto_fix_limit INTEGER`,
	`ALTER TABLE step_results ADD COLUMN ci_fix_attempts INTEGER NOT NULL DEFAULT 0`,
	// Non-nil exactly when a human answered ActionApprove on a step whose gate
	// existed because of an unresolved external condition (currently: the CI
	// step's live checks were still failing) - see
	// pipeline.ApprovalOverrideVerifier. Durable so the distinction between a
	// verified-green completion and a deliberate override survives daemon
	// restart, resume, and axi status/logs on an already-terminal run.
	`ALTER TABLE step_results ADD COLUMN override_reason TEXT`,
	`ALTER TABLE step_results ADD COLUMN skip_reason TEXT`,
	// Session-fidelity telemetry columns (all nullable so pre-existing rows read
	// back as unknown, never a fabricated zero).
	`ALTER TABLE agent_invocations ADD COLUMN model_provider TEXT`,
	`ALTER TABLE agent_invocations ADD COLUMN configured_model TEXT`,
	`ALTER TABLE agent_invocations ADD COLUMN fallback_reason TEXT`,
	`ALTER TABLE agent_invocations ADD COLUMN subprocess_wait_ms INTEGER`,
	`ALTER TABLE agent_invocations ADD COLUMN fresh_input_tokens INTEGER`,
	`ALTER TABLE agent_invocations ADD COLUMN reasoning_tokens INTEGER`,
	`ALTER TABLE agent_invocations ADD COLUMN delta_input_tokens INTEGER`,
	`ALTER TABLE agent_invocations ADD COLUMN delta_output_tokens INTEGER`,
	`ALTER TABLE agent_invocations ADD COLUMN delta_cache_read_tokens INTEGER`,
	`ALTER TABLE agent_invocations ADD COLUMN model_roundtrips INTEGER`,
	`ALTER TABLE agent_invocations ADD COLUMN tool_calls INTEGER`,
	`ALTER TABLE agent_invocations ADD COLUMN tool_wait_calls INTEGER`,
	`ALTER TABLE agent_invocations ADD COLUMN tool_test_lint_calls INTEGER`,
	`ALTER TABLE agent_invocations ADD COLUMN tool_edit_calls INTEGER`,
	`ALTER TABLE agent_invocations ADD COLUMN tool_read_calls INTEGER`,
	`ALTER TABLE agent_invocations ADD COLUMN tool_git_calls INTEGER`,
	`ALTER TABLE agent_invocations ADD COLUMN tool_other_calls INTEGER`,
	`ALTER TABLE agent_invocations ADD COLUMN workload_files INTEGER`,
	`ALTER TABLE agent_invocations ADD COLUMN workload_lines INTEGER`,
	`ALTER TABLE agent_invocations ADD COLUMN finding_count INTEGER`,
	`ALTER TABLE step_results ADD COLUMN approval_reason TEXT`,
	// Explicit axi run --closes references for the PR body Issues section (nullable;
	// NULL means none).
	`ALTER TABLE runs ADD COLUMN closing_issue_refs TEXT`,
	// Set once, atomically with the read that resolves the closing issue references into
	// the PR body. NULL means no PR body has sampled the closing issue references yet, so
	// a late --closes can still reach the Issues section; non-NULL closes that window
	// (see UpdateRunClosingIssueRefs / ClaimClosingIssueRefsForPRBody).
	`ALTER TABLE runs ADD COLUMN closing_issue_refs_locked_at INTEGER`,
	// Set with a CI repair's carried review approval and cleared by the next
	// publication (UpdateRunHeadSHAWithCarriedReview / UpdateRunPublication).
	`ALTER TABLE runs ADD COLUMN ci_test_restart_pending INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE step_results ADD COLUMN response_origin TEXT NOT NULL DEFAULT 'unknown'`,
	`ALTER TABLE step_rounds ADD COLUMN response_origin TEXT NOT NULL DEFAULT 'unknown'`,
	// Why a failed step failed, when the executor could tell. NULL means no
	// recorded cause, which is every historical row and every failure that is
	// not an agent invocation's own error; only a recorded cause makes a
	// failed run eligible for axi retry.
	`ALTER TABLE step_results ADD COLUMN failure_cause TEXT`,
	// The source run's step row a retried run carried instead of executing.
	// The carried row has no rounds of its own; readers that render what the
	// step did follow this to the source row's rounds.
	`ALTER TABLE step_results ADD COLUMN carried_from TEXT`,
	// Pin the opt-in total Review fix budget across recovery and restarts.
	// NULL identifies a step started before this policy existed (unbounded).
	`ALTER TABLE step_results ADD COLUMN review_max_fix_rounds INTEGER`,
	// Caller-supplied PR title and description (axi run --pr-title /
	// --pr-body-file). Written once, with the row, and NULL when not
	// supplied; creation may use inherited values, while existing-PR updates
	// require the separately recorded fresh flags.
	`ALTER TABLE runs ADD COLUMN pr_title TEXT`,
	`ALTER TABLE runs ADD COLUMN pr_body TEXT`,
	// Run-history lookup indexes. Without them every run snapshot scans the
	// whole step_results and step_rounds history once per step, and the branch
	// joins (previous review, branch decisions) start from a full child-table
	// walk. On the daemon's single connection that cost grows with history and
	// queues every other request behind it. Column order follows the readers'
	// WHERE and ORDER BY (GetStepsByRun with its id tie-break, GetRoundsByStep,
	// and the repo/branch and status run lookups), so the step and round
	// lookups need no temporary sort. TestHistoryLookupsUseHistoryIndexes
	// plans the real queries against these. The four run in one transaction so
	// a fresh database pays one commit for them instead of four.
	`BEGIN;
CREATE INDEX IF NOT EXISTS idx_step_results_run_order_id ON step_results (run_id, step_order, id);
CREATE INDEX IF NOT EXISTS idx_step_rounds_step_round ON step_rounds (step_result_id, round);
CREATE INDEX IF NOT EXISTS idx_runs_repo_branch_created_id ON runs (repo_id, branch, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_runs_status_created_id ON runs (status, created_at DESC, id DESC);
COMMIT;`,
	// Caller transcript roots are immutable launch context. Historical runs
	// retain NULL and the pre-existing default discovery paths.
	`ALTER TABLE runs ADD COLUMN transcript_homes TEXT`,
	// Distinguish explicit flags on this run from text inherited by rerun/retry.
	// Old rows default false, preserving their existing-PR behavior.
	`ALTER TABLE runs ADD COLUMN pr_title_fresh BOOLEAN NOT NULL DEFAULT 0`,
	`ALTER TABLE runs ADD COLUMN pr_body_fresh BOOLEAN NOT NULL DEFAULT 0`,
	// Set once this run's fresh supplied PR text has been published, so a CI
	// repair restart or recovery re-running the PR step treats it as inherited
	// and never reverts later edits on the live PR.
	`ALTER TABLE runs ADD COLUMN pr_text_applied_at INTEGER`,
	`ALTER TABLE runs ADD COLUMN integration_destination TEXT`,
	`ALTER TABLE step_results ADD COLUMN validation_stamp TEXT`,
}
