package postgres

import (
	"context"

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
	_, err = authorizeFlagStatus(ctx, tx, p, id)
	if err != nil {
		return out, err
	}
	if err = tx.QueryRow(ctx, `SELECT applied_at FROM public.schema_migrations WHERE name='030_submission_audit.sql'`).Scan(&out.CompleteSince); err != nil {
		return out, err
	}
	var beforeTime any
	var beforeID any
	if cursor != nil {
		if cursor.AssignmentID != id {
			return out, scoring.ErrInvalidCursor
		}
		beforeTime, beforeID = cursor.SubmittedAt, cursor.ID
	}
	rows, err := tx.Query(ctx, `WITH visible AS (
          SELECT a.id,a.canary_variable FROM assignments a
          WHERE a.progress_root=(SELECT progress_root FROM assignments WHERE id=$1)
            AND a.campaign_id=(SELECT campaign_id FROM assignments WHERE id=$1) AND a.history_visible
        ), attempts AS (
          SELECT s.id,s.occurred_at,s.generation,s.result,s.score_delta,
            (SELECT f.ordinality::int FROM jsonb_array_elements(COALESCE(NULLIF(a.canary_variable,''),'[]')::jsonb)
              WITH ORDINALITY f(item,ordinality) WHERE f.item->>'name'=s.objective_key LIMIT 1) AS checkpoint
          FROM flag_submissions s JOIN visible a ON a.id=s.assignment_id
          WHERE s.result IN ('correct','incorrect','already_solved')
          UNION ALL
          SELECT md5('legacy-submission:'||e.id::text)::uuid,e.occurred_at,
            NULLIF(e.metadata->>'generation','')::int,
            CASE WHEN aw.event_id IS NULL THEN 'already_solved' ELSE 'correct' END,
            COALESCE(aw.awarded_score,0),
            (SELECT f.ordinality::int FROM jsonb_array_elements(COALESCE(NULLIF(a.canary_variable,''),'[]')::jsonb)
              WITH ORDINALITY f(item,ordinality) WHERE e.scoring_key=a.id||':'||(f.item->>'name') LIMIT 1)
          FROM scoring_events e JOIN visible a ON a.id=e.assignment_id
          LEFT JOIN score_awards aw ON aw.event_id=e.id
          WHERE e.kind='flag' AND e.occurred_at<$5
        ) SELECT id::text,occurred_at,generation,result,score_delta,checkpoint FROM attempts
        WHERE ($2::timestamptz IS NULL OR (occurred_at,id)<($2::timestamptz,$3::uuid))
        ORDER BY occurred_at DESC,id DESC LIMIT $4`, id, beforeTime, beforeID, scoring.SubmissionPageSize+1, out.CompleteSince)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item scoring.Submission
		if err = rows.Scan(&item.ID, &item.SubmittedAt, &item.Generation, &item.Status, &item.ScoreDelta, &item.Checkpoint); err != nil {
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
	return out, tx.Commit(ctx)
}
