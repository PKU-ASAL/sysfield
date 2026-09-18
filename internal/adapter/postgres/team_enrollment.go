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

// Issue rotates unused invitations in one transaction; existing sessions are independent.
func (s *TeamEnrollmentStore) Issue(ctx context.Context, campaign, team, hash string, expires time.Time) (TeamEnrollment, error) {
	x := TeamEnrollment{CampaignID: campaign, TeamID: team, TokenHash: hash, IssuedAt: time.Now().UTC(), ExpiresAt: expires}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return x, err
	}
	defer tx.Rollback(ctx)
	var closeAt time.Time
	err = tx.QueryRow(ctx, `SELECT c.window_close_at FROM campaigns c JOIN campaign_teams t ON t.campaign_id=c.id WHERE c.id=$1 AND t.team_id=$2 AND c.state!='archived' AND c.window_close_at>now() FOR UPDATE OF t`, campaign, team).Scan(&closeAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return x, ErrNotFound
	}
	if err != nil {
		return x, err
	}
	if x.ExpiresAt.After(closeAt) {
		x.ExpiresAt = closeAt
	}
	if !x.ExpiresAt.After(x.IssuedAt) {
		return x, ErrNotFound
	}
	_, err = tx.Exec(ctx, `UPDATE team_join_credentials SET revoked_at=now() WHERE campaign_id=$1 AND team_id=$2 AND consumed_at IS NULL AND revoked_at IS NULL`, campaign, team)
	if err != nil {
		return x, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO team_join_credentials(campaign_id,team_id,token_hash,issued_at,expires_at) VALUES($1,$2,$3,$4,$5) RETURNING issued_at`, campaign, team, hash, x.IssuedAt, x.ExpiresAt).Scan(&x.IssuedAt)
	if err != nil {
		return x, err
	}
	return x, tx.Commit(ctx)
}
func (s *TeamEnrollmentStore) Revoke(ctx context.Context, campaignID, teamID string) error {
	_, err := s.pool.Exec(ctx, `UPDATE team_join_credentials SET revoked_at=now() WHERE campaign_id=$1 AND team_id=$2 AND consumed_at IS NULL AND revoked_at IS NULL`, campaignID, teamID)
	return err
}
func (s *TeamEnrollmentStore) Session(ctx context.Context, hash string) (TeamSession, error) {
	var x TeamSession
	err := s.pool.QueryRow(ctx, `SELECT s.campaign_id,s.team_id,s.expires_at FROM team_sessions s JOIN campaigns c ON c.id=s.campaign_id WHERE token_hash=$1 AND revoked_at IS NULL AND expires_at>now() AND c.window_close_at>now() AND c.state='open'`, hash).Scan(&x.CampaignID, &x.TeamID, &x.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return TeamSession{}, ErrNotFound
	}
	return x, err
}
func (s *TeamEnrollmentStore) RevokeSession(ctx context.Context, hash string) error {
	_, err := s.pool.Exec(ctx, `UPDATE team_sessions SET revoked_at=now() WHERE token_hash=$1`, hash)
	return err
}

// Redeem atomically consumes the invitation and creates its browser session.
// A failed insert rolls back consumption, allowing a safe retry.
func (s *TeamEnrollmentStore) Redeem(ctx context.Context, hash, sessionHash string) (TeamEnrollment, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return TeamEnrollment{}, err
	}
	defer tx.Rollback(ctx)
	var x TeamEnrollment
	err = tx.QueryRow(ctx, `UPDATE team_join_credentials j SET consumed_at=now() FROM campaigns c WHERE j.campaign_id=c.id AND j.token_hash=$1 AND j.consumed_at IS NULL AND j.revoked_at IS NULL AND j.expires_at>now() AND c.window_close_at>now() AND c.state='open' RETURNING j.campaign_id,j.team_id,j.token_hash,j.issued_at,LEAST(j.expires_at,c.window_close_at)`, hash).Scan(&x.CampaignID, &x.TeamID, &x.TokenHash, &x.IssuedAt, &x.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return x, ErrNotFound
	}
	if err != nil {
		return x, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO team_sessions(token_hash,campaign_id,team_id,created_at,expires_at) VALUES($1,$2,$3,now(),$4)`, sessionHash, x.CampaignID, x.TeamID, x.ExpiresAt)
	if err != nil {
		return x, err
	}
	return x, tx.Commit(ctx)
}

// IssueTeamToken creates a reusable team login credential and revokes prior
// active credentials for the same campaign/team. Existing sessions remain
// valid until their own expiry or explicit logout.
func (s *TeamEnrollmentStore) IssueTeamToken(ctx context.Context, campaign, team, hash string, expires time.Time) (TeamEnrollment, error) {
	x := TeamEnrollment{CampaignID: campaign, TeamID: team, TokenHash: hash, IssuedAt: time.Now().UTC(), ExpiresAt: expires}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return x, err
	}
	defer tx.Rollback(ctx)
	var closeAt time.Time
	if err = tx.QueryRow(ctx, `SELECT c.window_close_at FROM campaigns c JOIN campaign_teams t ON t.campaign_id=c.id WHERE c.id=$1 AND t.team_id=$2 AND c.state <> 'archived' AND c.window_close_at>now() FOR UPDATE OF t`, campaign, team).Scan(&closeAt); err != nil {
		return x, err
	}
	if x.ExpiresAt.After(closeAt) {
		x.ExpiresAt = closeAt
	}
	if !x.ExpiresAt.After(x.IssuedAt) {
		return x, ErrNotFound
	}
	if _, err = tx.Exec(ctx, `UPDATE team_tokens SET revoked_at=now() WHERE campaign_id=$1 AND team_id=$2 AND revoked_at IS NULL`, campaign, team); err != nil {
		return x, err
	}
	if err = tx.QueryRow(ctx, `INSERT INTO team_tokens(campaign_id,team_id,token_hash,issued_at,expires_at) VALUES($1,$2,$3,$4,$5) RETURNING issued_at`, campaign, team, hash, x.IssuedAt, x.ExpiresAt).Scan(&x.IssuedAt); err != nil {
		return x, err
	}
	return x, tx.Commit(ctx)
}

func (s *TeamEnrollmentStore) RedeemTeamToken(ctx context.Context, hash, sessionHash string) (TeamEnrollment, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return TeamEnrollment{}, err
	}
	defer tx.Rollback(ctx)
	var x TeamEnrollment
	err = tx.QueryRow(ctx, `SELECT t.campaign_id,t.team_id,t.token_hash,t.issued_at,LEAST(t.expires_at,c.window_close_at) FROM team_tokens t JOIN campaigns c ON c.id=t.campaign_id WHERE t.token_hash=$1 AND t.revoked_at IS NULL AND t.expires_at>now() AND c.window_close_at>now() AND c.state='open'`, hash).Scan(&x.CampaignID, &x.TeamID, &x.TokenHash, &x.IssuedAt, &x.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return x, ErrNotFound
	}
	if err != nil {
		return x, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO team_sessions(token_hash,campaign_id,team_id,created_at,expires_at) VALUES($1,$2,$3,now(),$4)`, sessionHash, x.CampaignID, x.TeamID, x.ExpiresAt); err != nil {
		return x, err
	}
	return x, tx.Commit(ctx)
}

func (s *TeamEnrollmentStore) RevokeTeamToken(ctx context.Context, campaign, team string) error {
	_, err := s.pool.Exec(ctx, `UPDATE team_tokens SET revoked_at=now() WHERE campaign_id=$1 AND team_id=$2 AND revoked_at IS NULL`, campaign, team)
	return err
}
