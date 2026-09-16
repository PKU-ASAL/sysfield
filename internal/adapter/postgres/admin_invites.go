package postgres

import (
	"context"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"time"
)

type AdminInvite struct {
	StudentID  string     `json:"student_id"`
	InvitedBy  string     `json:"invited_by"`
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"created_at"`
	AcceptedAt *time.Time `json:"accepted_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
}
type AdminStore struct{ pool *pgxpool.Pool }

func NewAdminStore(p *pgxpool.Pool) *AdminStore { return &AdminStore{pool: p} }
func (s *AdminStore) List(ctx context.Context) ([]AdminInvite, error) {
	rows, e := s.pool.Query(ctx, `SELECT student_id,invited_by,status,created_at,accepted_at,revoked_at FROM admin_invites ORDER BY created_at DESC`)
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
func (s *AdminStore) Invite(ctx context.Context, id, by string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO users(student_id,role) VALUES($1,'contestant') ON CONFLICT DO NOTHING`, id); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO admin_invites(student_id,invited_by,status) VALUES($1,$2,'pending') ON CONFLICT(student_id) DO UPDATE SET invited_by=$2,status='pending',created_at=now(),accepted_at=NULL,revoked_at=NULL`, id, by); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (s *AdminStore) Revoke(ctx context.Context, id string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var role string
	if err = tx.QueryRow(ctx, `SELECT role FROM users WHERE student_id=$1 FOR UPDATE`, id).Scan(&role); err != nil {
		return err
	}
	if role == "super_admin" {
		return fmt.Errorf("不能撤销超级管理员")
	}
	if _, err = tx.Exec(ctx, `UPDATE admin_invites SET status='revoked',revoked_at=now() WHERE student_id=$1`, id); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE users SET role='contestant' WHERE student_id=$1 AND role='admin'`, id); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM oauth_sessions WHERE student_id=$1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
