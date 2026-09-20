package postgres

import (
	"context"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"time"
)

type AdminInvite struct {
	StudentID  string     `json:"student_id"`
	InvitedBy  string     `json:"invited_by_user_id"`
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"created_at"`
	AcceptedAt *time.Time `json:"accepted_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
}
type AdminStore struct {
	pool   *pgxpool.Pool
	issuer string
}

func NewAdminStore(p *pgxpool.Pool, issuer string) *AdminStore {
	return &AdminStore{pool: p, issuer: issuer}
}
func (s *AdminStore) List(ctx context.Context) ([]AdminInvite, error) {
	rows, e := s.pool.Query(ctx, `SELECT student_id,invited_by_user_id,status,created_at,accepted_at,revoked_at FROM admin_invites WHERE issuer=$1 ORDER BY created_at DESC`, s.issuer)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []AdminInvite{}
	for rows.Next() {
		var x AdminInvite
		if e := rows.Scan(&x.StudentID, &x.InvitedBy, &x.Status, &x.CreatedAt, &x.AcceptedAt, &x.RevokedAt); e != nil {
			return nil, e
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
func (s *AdminStore) Invite(ctx context.Context, studentID, inviterUserID string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO admin_invites(issuer,student_id,invited_by_user_id,status) VALUES($1,$2,$3,'pending') ON CONFLICT(issuer,student_id) DO UPDATE SET invited_by_user_id=$3,status='pending',created_at=now(),accepted_at=NULL,accepted_by_user_id=NULL,revoked_at=NULL`, s.issuer, studentID, inviterUserID)
	return err
}
func (s *AdminStore) Revoke(ctx context.Context, studentID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var acceptedUserID *string
	if err = tx.QueryRow(ctx, `SELECT accepted_by_user_id FROM admin_invites WHERE issuer=$1 AND student_id=$2 FOR UPDATE`, s.issuer, studentID).Scan(&acceptedUserID); err != nil {
		return authErr(err)
	}
	if acceptedUserID != nil {
		var role string
		if err = tx.QueryRow(ctx, `SELECT role FROM users WHERE id=$1 FOR UPDATE`, *acceptedUserID).Scan(&role); err != nil {
			return err
		}
		if role == "super_admin" {
			return fmt.Errorf("不能撤销超级管理员")
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE admin_invites SET status='revoked',revoked_at=now() WHERE issuer=$1 AND student_id=$2`, s.issuer, studentID); err != nil {
		return err
	}
	if acceptedUserID != nil {
		if _, err = tx.Exec(ctx, `UPDATE users SET role='contestant' WHERE id=$1 AND role='admin'`, *acceptedUserID); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM browser_sessions WHERE user_id=$1`, *acceptedUserID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
