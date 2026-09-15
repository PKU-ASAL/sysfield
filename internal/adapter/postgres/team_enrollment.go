package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"time"
)

type TeamEnrollment struct {
	CampaignID, TeamID, TokenHash string
	IssuedAt, ExpiresAt           time.Time
}
type TeamSession struct {
	CampaignID, TeamID string
	ExpiresAt          time.Time
}
type TeamEnrollmentStore struct{ pool *pgxpool.Pool }

func NewTeamEnrollmentStore(pool *pgxpool.Pool) *TeamEnrollmentStore {
	return &TeamEnrollmentStore{pool: pool}
}
func (s *TeamEnrollmentStore) Issue(ctx context.Context, campaign, team, hash string, expires time.Time) (TeamEnrollment, error) {
	var x TeamEnrollment
	x.CampaignID = campaign
	x.TeamID = team
	x.TokenHash = hash
	x.IssuedAt = time.Now().UTC()
	x.ExpiresAt = expires
	err := s.pool.QueryRow(ctx, `INSERT INTO team_join_credentials(campaign_id,team_id,token_hash,issued_at,expires_at) VALUES($1,$2,$3,$4,$5) RETURNING issued_at`, campaign, team, hash, x.IssuedAt, expires).Scan(&x.IssuedAt)
	return x, err
}
func (s *TeamEnrollmentStore) Consume(ctx context.Context, hash string) (TeamEnrollment, error) {
	var x TeamEnrollment
	err := s.pool.QueryRow(ctx, `UPDATE team_join_credentials SET consumed_at=now() WHERE token_hash=$1 AND consumed_at IS NULL AND revoked_at IS NULL AND expires_at>now() RETURNING campaign_id,team_id,token_hash,issued_at,expires_at`, hash).Scan(&x.CampaignID, &x.TeamID, &x.TokenHash, &x.IssuedAt, &x.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return TeamEnrollment{}, ErrNotFound
	}
	return x, err
}

func (s *TeamEnrollmentStore) Revoke(ctx context.Context, campaignID, teamID string) error {
	_, err := s.pool.Exec(ctx, `UPDATE team_join_credentials SET revoked_at=now() WHERE campaign_id=$1 AND team_id=$2 AND consumed_at IS NULL AND revoked_at IS NULL`, campaignID, teamID)
	return err
}
func (s *TeamEnrollmentStore) SaveSession(ctx context.Context, hash, campaign, team string, expires time.Time) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO team_sessions(token_hash,campaign_id,team_id,created_at,expires_at) VALUES($1,$2,$3,now(),$4)`, hash, campaign, team, expires)
	return err
}
func (s *TeamEnrollmentStore) Session(ctx context.Context, hash string) (TeamSession, error) {
	var x TeamSession
	err := s.pool.QueryRow(ctx, `SELECT campaign_id,team_id,expires_at FROM team_sessions WHERE token_hash=$1 AND revoked_at IS NULL AND expires_at>now()`, hash).Scan(&x.CampaignID, &x.TeamID, &x.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return TeamSession{}, ErrNotFound
	}
	return x, err
}
func (s *TeamEnrollmentStore) RevokeSession(ctx context.Context, hash string) error {
	_, err := s.pool.Exec(ctx, `UPDATE team_sessions SET revoked_at=now() WHERE token_hash=$1`, hash)
	return err
}
