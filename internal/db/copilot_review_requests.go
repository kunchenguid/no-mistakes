package db

type CopilotRequestStatus string

const (
	CopilotRequestReserved CopilotRequestStatus = "reserved"
	CopilotRequestSent     CopilotRequestStatus = "sent"
	CopilotRequestFailed   CopilotRequestStatus = "failed"
)

// CopilotReviewRequests reads the spend for the PR and the status of the
// attempt for this head, if any. A reservation spends an attempt even if the
// process dies before learning whether GitHub accepted it.
func (d *DB) CopilotReviewRequests(prID, headSHA string) (spent int, status CopilotRequestStatus, detail string, err error) {
	err = d.sql.QueryRow(`
		SELECT count(*),
		       coalesce(max(CASE WHEN head_sha = ? THEN status END), ''),
		       coalesce(max(CASE WHEN head_sha = ? THEN detail END), '')
		FROM copilot_review_requests WHERE pr_id = ?
	`, headSHA, headSHA, prID).Scan(&spent, &status, &detail)
	return
}

// ReserveCopilotReviewRequest checks the cap and claims this head in one write
// so concurrent runs cannot both spend the last attempt or request one head.
func (d *DB) ReserveCopilotReviewRequest(prID, headSHA string, limit int, allowExtra bool) (bool, error) {
	result, err := d.sql.Exec(`
		INSERT INTO copilot_review_requests (pr_id, head_sha, status)
		SELECT ?, ?, ?
		WHERE ? OR (SELECT count(*) FROM copilot_review_requests WHERE pr_id = ?) < ?
		ON CONFLICT (pr_id, head_sha) DO NOTHING
	`, prID, headSHA, CopilotRequestReserved, allowExtra, prID, limit)
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	return rows == 1, err
}

func (d *DB) SetCopilotReviewRequestResult(prID, headSHA string, status CopilotRequestStatus, detail string) error {
	_, err := d.sql.Exec(`
		UPDATE copilot_review_requests SET status = ?, detail = ?
		WHERE pr_id = ? AND head_sha = ? AND status = ?
	`, status, detail, prID, headSHA, CopilotRequestReserved)
	return err
}
