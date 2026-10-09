package postgres

import (
	"context"
	"fmt"
	"github.com/pku-asal/cyberfield/internal/app/reset"
	"github.com/pku-asal/cyberfield/internal/core/identity"
	"time"
)

func (s *AssignmentRepository) Begin(ctx context.Context, assignment, key string, p identity.Principal, old int) (reset.Request, bool, error) {
	id := "reset-" + assignment + "-" + key
	var r reset.Request
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return r, false, err
	}
	defer tx.Rollback(ctx)
	var max, cool int
	var last *time.Time
	var count int
	if err = tx.QueryRow(ctx, `SELECT c.mode,c.reset_max,c.reset_cooldown_seconds,(SELECT count(*) FROM reset_requests rr WHERE rr.assignment_id=a.id AND rr.status='succeeded'),(SELECT max(created_at) FROM reset_requests rr WHERE rr.assignment_id=a.id AND rr.status='succeeded') FROM assignments a JOIN campaigns c ON c.id=a.campaign_id WHERE a.id=$1 FOR UPDATE OF a,c`, assignment).Scan(&max, &cool, &count, &last); err != nil {
		return r, false, err
	}
	if max > 0 && count >= max {
		return r, false, fmt.Errorf("reset limit reached")
	}
	if last != nil && cool > 0 && time.Since(*last) < time.Duration(cool)*time.Second {
		return r, false, fmt.Errorf("reset cooldown active")
	}
	err = tx.QueryRow(ctx, `INSERT INTO reset_requests(id,assignment_id,idempotency_key,requester_kind,requester_subject,status,old_generation) VALUES($1,$2,$3,$4,$5,'pending',$6) ON CONFLICT(assignment_id,idempotency_key) DO UPDATE SET updated_at=reset_requests.updated_at RETURNING id,assignment_id,idempotency_key,status,old_generation,new_generation,COALESCE(failure,''),created_at,updated_at`, id, assignment, key, string(p.Kind), p.SubjectID, old).Scan(&r.ID, &r.AssignmentID, &r.IdempotencyKey, &r.Status, &r.OldGeneration, &r.NewGeneration, &r.Failure, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return r, false, fmt.Errorf("begin reset request: %w", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return r, false, err
	}
	return r, r.ID != id, nil
}

func (s *AssignmentRepository) Complete(ctx context.Context, id string, generation int, runErr error) error {
	status := "succeeded"
	if runErr != nil {
		status = "failed"
	}
	_, err := s.pool.Exec(ctx, `UPDATE reset_requests SET status=$2,new_generation=CASE WHEN $2='succeeded' THEN $3 ELSE new_generation END,failure=CASE WHEN $2='failed' THEN $4 ELSE failure END,updated_at=now() WHERE id=$1`, id, status, generation, fmt.Sprint(runErr))
	return err
}

var _ reset.RequestStore = (*AssignmentRepository)(nil)
