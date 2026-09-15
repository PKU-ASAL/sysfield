package postgres

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"time"
)

type AdminInvite struct {
	StudentID, InvitedBy, Status string
	CreatedAt                    time.Time
	AcceptedAt, RevokedAt        *time.Time
}
type AdminStore struct{ pool *pgxpool.Pool }

func NewAdminStore(p *pgxpool.Pool) *AdminStore { return &AdminStore{pool: p} }
func (s *AdminStore) List(ctx context.Context) ([]AdminInvite, error) {
	rows, e := s.pool.Query(ctx, `SELECT student_id,invited_by,status,created_at,accepted_at,revoked_at FROM admin_invites ORDER BY created_at DESC`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []AdminInvite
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
	_, e := s.pool.Exec(ctx, `INSERT INTO users(student_id,role) VALUES($1,'contestant') ON CONFLICT DO NOTHING; INSERT INTO admin_invites(student_id,invited_by,status) VALUES($1,$2,'pending') ON CONFLICT(student_id) DO UPDATE SET invited_by=$2,status='pending',revoked_at=NULL`, id, by)
	return e
}
func (s *AdminStore) Revoke(ctx context.Context, id string) error {
	_, e := s.pool.Exec(ctx, `UPDATE admin_invites SET status='revoked',revoked_at=now() WHERE student_id=$1; UPDATE users SET role='contestant' WHERE student_id=$1 AND role='admin'`, id)
	return e
}
