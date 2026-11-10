package postgres

import (
	"context"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/scoring"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/jackc/pgx/v5"
)

func (s *ScoringStore) Submissions(ctx context.Context, p identity.Principal, id string, cursor *scoring.SubmissionCursor) (scoring.Submissions, error) {
	out := scoring.Submissions{Items: []scoring.Submission{}}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	raw, err := authorizeFlagStatus(ctx, tx, p, id)
	if err != nil {
		return out, err
	}
	var campaignID string
	if err = tx.QueryRow(ctx, `SELECT campaign_id FROM assignments WHERE id=$1`, id).Scan(&campaignID); err != nil {
		return out, err
	}
	if err = tx.QueryRow(ctx, `SELECT occurred_at FROM flag_submissions WHERE campaign_id=$1 ORDER BY occurred_at,id LIMIT 1`, campaignID).Scan(&out.CompleteSince); err != nil && err != pgx.ErrNoRows {
		return out, err
	}
	if out.CompleteSince.IsZero() {
		out.CompleteSince = time.Now().UTC()
	}
	var beforeTime any
	var beforeID string
	if cursor != nil {
		if cursor.AssignmentID != id {
			return out, scoring.ErrInvalidCursor
		}
		beforeTime, beforeID = cursor.SubmittedAt, cursor.ID
	}
	rows, err := tx.Query(ctx, `SELECT id::text,occurred_at,generation,result,score_delta
        FROM flag_submissions
        WHERE assignment_id=$1 AND result IN ('correct','incorrect','already_solved')
          AND ($2::timestamptz IS NULL OR (occurred_at,id)<($2::timestamptz,$3::uuid))
        ORDER BY occurred_at DESC,id DESC LIMIT $4`, id, beforeTime, beforeID, scoring.SubmissionPageSize+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item scoring.Submission
		if err = rows.Scan(&item.ID, &item.SubmittedAt, &item.Generation, &item.Status, &item.ScoreDelta); err != nil {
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
		out.NextCursor = scoring.EncodeSubmissionCursor(scoring.SubmissionCursor{AssignmentID: id, SubmittedAt: last.SubmittedAt, ID: last.ID})
	}
	_ = raw
	return out, tx.Commit(ctx)
}
