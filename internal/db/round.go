package db

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/kunchenguid/no-mistakes/internal/types"
)

const (
	RoundSelectionSourceUser    = "user"
	RoundSelectionSourceAutoFix = "auto_fix"
	// RoundSelectionSourceUserDeclined records that a caller resolved the
	// round's approval gate without selecting any finding to fix: approve,
	// skip, or abort, or a fix response that declined every finding the gate
	// showed (--ignore with no --findings). Before this existed, those three resolutions wrote no
	// finding-level state at all, so "the caller declined every finding" and
	// "there were no findings" were the same row and no later step or run
	// could tell them apart. The decline itself is still stored the way a
	// partial selection stores one, as the complement of
	// SelectedFindingIDs, so this source is written with an explicit empty
	// JSON array rather than a NULL.
	RoundSelectionSourceUserDeclined = "user_declined"
)

// DeclinedSelectionJSON is the SelectedFindingIDs value written alongside
// RoundSelectionSourceUserDeclined. It must be an empty JSON *array* and not
// an empty string: readers derive the declined set as
// findings_json minus selected_finding_ids, and a NULL column means "no
// decision was recorded" rather than "nothing was selected".
const DeclinedSelectionJSON = "[]"

// StepRound represents one execution round within a pipeline step.
type StepRound struct {
	ID           string
	StepResultID string
	Round        int
	// Trigger is "initial", "auto_fix", "coverage", or "answer" (a review turn resumed
	// once every question it left open was answered - not a fix round, since
	// no code changed). "coverage" starts another static review without a fix
	// or verdict; legacy "user_fix" is treated as "auto_fix".
	Trigger          string
	FindingsJSON     *string // nullable - findings produced by this round
	ReviewedHeadSHA  *string // non-authoritative commit candidate captured by a review round
	StartingHeadSHA  *string
	TrustedConfigSHA *string
	GlobalConfigYAML []byte
	RepoConfigYAML   []byte
	// UserFindingsJSON, when non-nil, is the merged finding list that was
	// dispatched to the fix agent after the user edited per-finding
	// instructions or added their own findings. It includes both the
	// selected agent-produced findings (with any attached user
	// instructions) and the user-authored findings.
	UserFindingsJSON *string
	// SelectedFindingIDs, when non-nil, is a JSON array of finding IDs that
	// were chosen (by the user or auto-fix filter) to be fixed AFTER this
	// round. It is populated on the round whose findings triggered the next
	// round, so that later rounds' prompts can tell which findings were
	// deliberately left unselected.
	SelectedFindingIDs *string
	// WithheldFindingIDs is the JSON array of selected findings the step did
	// not dispatch.
	WithheldFindingIDs *string
	ResponseOrigin     types.ResponseOrigin
	SelectionSource    *string
	// FixSummary, when non-nil, records a fix round's result.
	FixSummary      *string
	RepairPublished bool
	DurationMS      int64
	CreatedAt       int64
}

const roundReadColumns = "id, step_result_id, round, trigger_type, findings_json, reviewed_head_sha, starting_head_sha, trusted_config_sha, global_config_yaml, repo_config_yaml, user_findings_json, selected_finding_ids, selection_source, fix_summary, repair_published, duration_ms, created_at, response_origin, withheld_finding_ids"

func roundScanTargets(r *StepRound) []any {
	return []any{&r.ID, &r.StepResultID, &r.Round, &r.Trigger, &r.FindingsJSON, &r.ReviewedHeadSHA, &r.StartingHeadSHA, &r.TrustedConfigSHA, &r.GlobalConfigYAML, &r.RepoConfigYAML, &r.UserFindingsJSON, &r.SelectedFindingIDs, &r.SelectionSource, &r.FixSummary, &r.RepairPublished, &r.DurationMS, &r.CreatedAt, &r.ResponseOrigin, &r.WithheldFindingIDs}
}

// StepRoundStats summarizes execution rounds for a step. It lets status
// surfaces show whether a running/fixing step is in an initial pass or a fix
// pass without reloading every round in callers.
type StepRoundStats struct {
	TotalRounds        int
	FixRounds          int
	AutoFixRounds      int
	LatestRound        int
	LatestTrigger      string
	LatestSelection    string
	LatestRoundAt      int64
	LatestFixRound     int
	LatestFixRoundAt   int64
	SelectedForFix     bool
	AutoSelectedForFix bool
	PendingFixSource   string
}

// IsFixRound reports whether this round was a fix attempt. Legacy "user_fix"
// rounds count: they were fix rounds dispatched by an explicit user selection.
func (r *StepRound) IsFixRound() bool {
	return r.Trigger == "auto_fix" || r.Trigger == "user_fix"
}

// StepFixSummaries returns one result per fix round for a step, in round order.
func (d *DB) StepFixSummaries(stepResultID string) ([]string, error) {
	rounds, err := d.GetRoundsByStep(stepResultID)
	if err != nil {
		return nil, err
	}
	var summaries []string
	for _, r := range rounds {
		if !r.IsFixRound() {
			continue
		}
		summary := ""
		if r.FixSummary != nil {
			summary = *r.FixSummary
		}
		summaries = append(summaries, summary)
	}
	return summaries, nil
}

// StepRoundStats returns aggregate round information for a step result.
func (d *DB) StepRoundStats(stepResultID string) (StepRoundStats, error) {
	rounds, err := d.GetRoundsByStep(stepResultID)
	if err != nil {
		return StepRoundStats{}, err
	}
	var stats StepRoundStats
	latestSelectedRound := 0
	latestSelectedSource := ""
	for _, r := range rounds {
		stats.TotalRounds++
		stats.LatestRound = r.Round
		stats.LatestTrigger = r.Trigger
		stats.LatestRoundAt = r.CreatedAt
		if r.SelectionSource != nil {
			stats.LatestSelection = *r.SelectionSource
		}
		if r.SpentAutoFix() {
			stats.AutoFixRounds++
		}
		if hasSelectedFinding(r.SelectedFindingIDs) {
			stats.SelectedForFix = true
			stats.AutoSelectedForFix = r.SelectionSource != nil && *r.SelectionSource == RoundSelectionSourceAutoFix
			latestSelectedRound = r.Round
			latestSelectedSource = stats.LatestSelection
		}
		if r.IsFixRound() {
			stats.FixRounds++
			stats.LatestFixRound = stats.FixRounds
			stats.LatestFixRoundAt = r.CreatedAt
		}
	}
	if latestSelectedRound == stats.LatestRound {
		stats.PendingFixSource = latestSelectedSource
	}
	return stats, nil
}

func hasSelectedFinding(raw *string) bool {
	if raw == nil {
		return false
	}
	var ids []string
	if json.Unmarshal([]byte(*raw), &ids) != nil {
		return false
	}
	for _, id := range ids {
		if id != "" {
			return true
		}
	}
	return false
}

// InsertStepRound creates a new round record for a step result. fixSummary may
// be nil for non-fix rounds or when the agent produced no summary.
func (d *DB) InsertStepRound(stepResultID string, round int, trigger string, findingsJSON *string, fixSummary *string, durationMS int64) (*StepRound, error) {
	return d.InsertStepRoundWithRepair(stepResultID, round, trigger, findingsJSON, fixSummary, false, durationMS)
}

func (d *DB) InsertStepRoundWithRepair(stepResultID string, round int, trigger string, findingsJSON *string, fixSummary *string, repairPublished bool, durationMS int64) (*StepRound, error) {
	return d.insertStepRound(stepResultID, round, trigger, findingsJSON, fixSummary, nil, nil, nil, nil, nil, repairPublished, durationMS)
}

// InsertReviewStepRound persists a review round's examined commit as a
// non-authoritative candidate. A recovered parked gate can promote this exact
// candidate only after approval; merely storing it grants no push authority.
func (d *DB) InsertReviewStepRound(stepResultID string, round int, trigger string, findingsJSON *string, fixSummary *string, reviewedHeadSHA string, durationMS int64) (*StepRound, error) {
	return d.InsertReviewStepRoundWithProvenance(stepResultID, round, trigger, findingsJSON, fixSummary, reviewedHeadSHA, "", "", nil, nil, durationMS)
}

func (d *DB) InsertReviewStepRoundWithProvenance(stepResultID string, round int, trigger string, findingsJSON *string, fixSummary *string, reviewedHeadSHA, startingHeadSHA, trustedConfigSHA string, globalConfigYAML, repoConfigYAML []byte, durationMS int64) (*StepRound, error) {
	var reviewed, starting, trusted *string
	if reviewedHeadSHA != "" {
		reviewed = &reviewedHeadSHA
	}
	if startingHeadSHA != "" {
		starting = &startingHeadSHA
	}
	if trustedConfigSHA != "" {
		trusted = &trustedConfigSHA
	}
	return d.insertStepRound(stepResultID, round, trigger, findingsJSON, fixSummary, reviewed, starting, trusted, globalConfigYAML, repoConfigYAML, false, durationMS)
}

func (d *DB) insertStepRound(stepResultID string, round int, trigger string, findingsJSON *string, fixSummary, reviewedHeadSHA, startingHeadSHA, trustedConfigSHA *string, globalConfigYAML, repoConfigYAML []byte, repairPublished bool, durationMS int64) (*StepRound, error) {
	r := &StepRound{
		ID:               newID(),
		StepResultID:     stepResultID,
		Round:            round,
		Trigger:          trigger,
		FindingsJSON:     findingsJSON,
		ReviewedHeadSHA:  reviewedHeadSHA,
		StartingHeadSHA:  startingHeadSHA,
		TrustedConfigSHA: trustedConfigSHA,
		GlobalConfigYAML: append([]byte(nil), globalConfigYAML...),
		RepoConfigYAML:   append([]byte(nil), repoConfigYAML...),
		FixSummary:       fixSummary,
		RepairPublished:  repairPublished,
		DurationMS:       durationMS,
		CreatedAt:        now(),
		ResponseOrigin:   types.ResponseOriginUnknown,
	}
	_, err := d.sql.Exec(
		`INSERT INTO step_rounds (id, step_result_id, round, trigger_type, findings_json, reviewed_head_sha, starting_head_sha, trusted_config_sha, global_config_yaml, repo_config_yaml, user_findings_json, selected_finding_ids, selection_source, fix_summary, repair_published, duration_ms, created_at, response_origin, withheld_finding_ids) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.StepResultID, r.Round, r.Trigger, r.FindingsJSON, r.ReviewedHeadSHA, r.StartingHeadSHA, r.TrustedConfigSHA, r.GlobalConfigYAML, r.RepoConfigYAML, r.UserFindingsJSON, r.SelectedFindingIDs, r.SelectionSource, r.FixSummary, r.RepairPublished, r.DurationMS, r.CreatedAt, r.ResponseOrigin, r.WithheldFindingIDs,
	)
	if err != nil {
		return nil, fmt.Errorf("insert step round: %w", err)
	}
	return r, nil
}

// SetStepRoundSelection records which findings were selected for fix AFTER the
// given round produced its findings, along with whether that selection came
// from the user or auto-fix filtering.
//
// Passing nil or an empty *string* clears both columns, which means "no
// decision was recorded". Passing DeclinedSelectionJSON ("[]") with a source
// is different and deliberate: it records a real decision that selected
// nothing, so readers can distinguish a decline from an unresolved round.
func (d *DB) SetStepRoundSelection(id string, selectedFindingIDs *string, source string) error {
	var selectionSource *string
	if selectedFindingIDs != nil && *selectedFindingIDs != "" && source != "" {
		selectionSource = &source
	}
	if _, err := d.sql.Exec(
		`UPDATE step_rounds SET selected_finding_ids = ?, selection_source = ? WHERE id = ?`,
		selectedFindingIDs, selectionSource, id,
	); err != nil {
		return fmt.Errorf("set step round selection: %w", err)
	}
	return nil
}

// SetStepRoundUserDecision records the caller's resolution of a round: which
// findings were selected for fix, how the selection was made, and the merged
// finding list dispatched to the fix agent. The same empty-string versus
// DeclinedSelectionJSON distinction described on SetStepRoundSelection
// applies here. The decline set is derived on read as the complement of the
// selection (minus any finding an earlier user round of the same step chose to
// fix), never stored, so there is no decline column to keep in step with it.
func (d *DB) SetStepRoundUserDecision(id string, selectedFindingIDs *string, source string, userFindingsJSON *string, origins ...types.ResponseOrigin) error {
	origin := types.ResponseOriginUnknown
	if len(origins) > 0 {
		origin = origins[0].OrUnknown()
	}
	var selectionSource *string
	if selectedFindingIDs != nil && *selectedFindingIDs != "" && source != "" {
		selectionSource = &source
	}
	if _, err := d.sql.Exec(
		`UPDATE step_rounds SET selected_finding_ids = ?, selection_source = ?, user_findings_json = ?, response_origin = ? WHERE id = ?`,
		selectedFindingIDs, selectionSource, userFindingsJSON, origin, id,
	); err != nil {
		return fmt.Errorf("set step round user decision: %w", err)
	}
	return nil
}

// DispatchedFindingIDs is the selection minus the findings the step withheld:
// what a repair was actually asked to do. SelectedFindingIDs stays the choice
// recorded at the gate.
func (r *StepRound) DispatchedFindingIDs() *string {
	if r.SelectedFindingIDs == nil || r.WithheldFindingIDs == nil {
		return r.SelectedFindingIDs
	}
	var selected, withheld []string
	if json.Unmarshal([]byte(*r.SelectedFindingIDs), &selected) != nil || json.Unmarshal([]byte(*r.WithheldFindingIDs), &withheld) != nil {
		return r.SelectedFindingIDs
	}
	dispatched := slices.DeleteFunc(selected, func(id string) bool { return slices.Contains(withheld, id) })
	encoded, err := json.Marshal(dispatched)
	if err != nil {
		return r.SelectedFindingIDs
	}
	out := string(encoded)
	return &out
}

// SpentAutoFix reports whether the round's automatic selection used an
// auto-fix attempt. A selection the step withheld whole reached no fixer.
func (r *StepRound) SpentAutoFix() bool {
	if r.SelectionSource == nil || *r.SelectionSource != RoundSelectionSourceAutoFix {
		return false
	}
	return r.WithheldFindingIDs == nil || hasSelectedFinding(r.DispatchedFindingIDs())
}

// SetStepRoundWithheldFindings records selected findings the step did not send
// to the fixer.
func (d *DB) SetStepRoundWithheldFindings(id string, findingIDs []string) error {
	encoded, err := json.Marshal(findingIDs)
	if err != nil {
		return fmt.Errorf("encode withheld findings: %w", err)
	}
	if _, err := d.sql.Exec(`UPDATE step_rounds SET withheld_finding_ids = ? WHERE id = ?`, string(encoded), id); err != nil {
		return fmt.Errorf("set step round withheld findings: %w", err)
	}
	return nil
}

// SetStepRoundSelectedFindingIDs preserves the old API for callers that do not
// need to distinguish how the selection was made.
func (d *DB) SetStepRoundSelectedFindingIDs(id string, selectedFindingIDs *string) error {
	return d.SetStepRoundSelection(id, selectedFindingIDs, RoundSelectionSourceUser)
}

// SetStepRoundUserFindings records the merged finding list (with user
// instructions attached and user-added findings appended) that was
// dispatched to the fix agent for the round. Passing nil clears the column.
func (d *DB) SetStepRoundUserFindings(id string, userFindingsJSON *string) error {
	if _, err := d.sql.Exec(
		`UPDATE step_rounds SET user_findings_json = ? WHERE id = ?`,
		userFindingsJSON, id,
	); err != nil {
		return fmt.Errorf("set step round user findings: %w", err)
	}
	return nil
}

// GetStepRoundSelection reads only what a round's attempt accounting needs.
func (d *DB) GetStepRoundSelection(id string) (*StepRound, error) {
	r := &StepRound{ID: id}
	if err := d.sql.QueryRow(
		`SELECT selection_source, selected_finding_ids, withheld_finding_ids FROM step_rounds WHERE id = ?`, id,
	).Scan(&r.SelectionSource, &r.SelectedFindingIDs, &r.WithheldFindingIDs); err != nil {
		return nil, fmt.Errorf("get step round selection: %w", err)
	}
	return r, nil
}

// GetRoundsByStep returns all rounds for a step result, ordered by round number.
func (d *DB) GetRoundsByStep(stepResultID string) ([]*StepRound, error) {
	columns, err := d.readProjection("step_rounds", roundReadColumns, roundScanTargets(&StepRound{})...)
	if err != nil {
		return nil, err
	}
	rows, err := d.sql.Query(
		`SELECT `+columns+` FROM step_rounds WHERE step_result_id = ? ORDER BY round`,
		stepResultID,
	)
	if err != nil {
		return nil, fmt.Errorf("get rounds by step: %w", err)
	}
	defer rows.Close()
	var rounds []*StepRound
	for rows.Next() {
		r := &StepRound{}
		if err := rows.Scan(roundScanTargets(r)...); err != nil {
			return nil, fmt.Errorf("scan step round: %w", err)
		}
		r.ResponseOrigin = r.ResponseOrigin.OrUnknown()
		rounds = append(rounds, r)
	}
	return rounds, rows.Err()
}
