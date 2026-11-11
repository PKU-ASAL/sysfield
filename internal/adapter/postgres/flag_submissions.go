package postgres

import (
	"context"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/app/scoring"
	"github.com/pku-asal/cyberfield/internal/core/identity"
)

func recordSubmission(ctx context.Context, tx pgx.Tx, assignment string, generation int, checkpoint *int, result scoring.Result) error {
	_, err := tx.Exec(ctx, `INSERT INTO flag_submissions(assignment_id,generation,checkpoint,status,score_delta) VALUES($1,$2,$3,$4,$5)`, assignment, generation, checkpoint, result.Status, result.ScoreDelta)
	return err
}

func (s *ScoringStore) Submissions(ctx context.Context, p identity.Principal, id string, cursor *scoring.SubmissionCursor) (scoring.Submissions, error) {
	out := scoring.Submissions{Items: []scoring.Submission{}}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	if _, err = authorizeFlagStatus(ctx, tx, p, id); err != nil {
		return out, err
	}
	if err = tx.QueryRow(ctx, `SELECT complete_since FROM flag_submission_history_metadata WHERE singleton`).Scan(&out.CompleteSince); err != nil {
		return out, err
	}
	var beforeTime any
	var beforeID int64
	if cursor != nil {
		if cursor.AssignmentID != id {
			return out, scoring.ErrInvalidCursor
		}
		beforeTime, beforeID = cursor.SubmittedAt, cursor.ID
	}
	rows, err := tx.Query(ctx, `SELECT s.id::text,s.submitted_at,s.generation,s.checkpoint,s.status,s.score_delta
 FROM flag_submissions s JOIN assignments a ON a.id=s.assignment_id
 WHERE a.progress_root=(SELECT progress_root FROM assignments WHERE id=$1) AND a.history_visible
 AND ($2::timestamptz IS NULL OR (s.submitted_at,s.id)<($2::timestamptz,$3::bigint))
 ORDER BY s.submitted_at DESC,s.id DESC LIMIT $4`, id, beforeTime, beforeID, scoring.SubmissionPageSize+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item scoring.Submission
		if err = rows.Scan(&item.ID, &item.SubmittedAt, &item.Generation, &item.Checkpoint, &item.Status, &item.ScoreDelta); err != nil {
			return out, err
		}
		out.Items = append(out.Items, item)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	if len(out.Items) > scoring.SubmissionPageSize {
		out.Items = out.Items[:scoring.SubmissionPageSize]
		last := out.Items[len(out.Items)-1]
		lastID, err := strconv.ParseInt(last.ID, 10, 64)
		if err != nil {
			return out, err
		}
		out.NextCursor = scoring.EncodeSubmissionCursor(scoring.SubmissionCursor{AssignmentID: id, SubmittedAt: last.SubmittedAt, ID: lastID})
	}
	return out, tx.Commit(ctx)
}

func (s *ScoringStore) AdminSubmissions(ctx context.Context, p identity.Principal, campaignID string, cursor *scoring.AdminSubmissionCursor) (scoring.AdminSubmissions, error) {
	out := scoring.AdminSubmissions{Items: []scoring.AdminSubmission{}}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	if !p.IsAdmin() {
		return out, identity.ErrForbidden
	}
	if err = tx.QueryRow(ctx, `SELECT complete_since FROM flag_submission_history_metadata WHERE singleton`).Scan(&out.CompleteSince); err != nil {
		return out, err
	}
	var beforeTime any
	var beforeID int64
	if cursor != nil {
		if cursor.CampaignID != campaignID {
			return out, scoring.ErrInvalidCursor
		}
		beforeTime, beforeID = cursor.SubmittedAt, cursor.ID
	}
	rows, err := tx.Query(ctx, `SELECT s.id::text,s.submitted_at,a.team_id,COALESCE(t.name,a.team_id),a.id,
 COALESCE(cs.display_name,a.revision_id),a.revision_id,s.generation,s.checkpoint,s.status,s.score_delta
 FROM flag_submissions s
 JOIN assignments a ON a.id=s.assignment_id AND a.campaign_id=$1 AND a.history_visible
 LEFT JOIN campaign_teams t ON t.campaign_id=a.campaign_id AND t.team_id=a.team_id
 LEFT JOIN campaign_scenarios cs ON cs.campaign_id=a.campaign_id AND cs.revision_id=a.revision_id
 WHERE ($2::timestamptz IS NULL OR (s.submitted_at,s.id)<($2::timestamptz,$3::bigint))
 ORDER BY s.submitted_at DESC,s.id DESC LIMIT $4`, campaignID, beforeTime, beforeID, scoring.SubmissionPageSize+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item scoring.AdminSubmission
		if err = rows.Scan(&item.ID, &item.SubmittedAt, &item.TeamID, &item.TeamName, &item.AssignmentID, &item.ScenarioName, &item.ScenarioRevision, &item.Generation, &item.Checkpoint, &item.Status, &item.ScoreDelta); err != nil {
			return out, err
		}
		out.Items = append(out.Items, item)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	if len(out.Items) > scoring.SubmissionPageSize {
		out.Items = out.Items[:scoring.SubmissionPageSize]
		last := out.Items[len(out.Items)-1]
		lastID, err := strconv.ParseInt(last.ID, 10, 64)
		if err != nil {
			return out, err
		}
		out.NextCursor = scoring.EncodeAdminSubmissionCursor(scoring.AdminSubmissionCursor{CampaignID: campaignID, SubmittedAt: last.SubmittedAt, ID: lastID})
	}
	return out, tx.Commit(ctx)
}
