package postgres

import (
	"context"
	"errors"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/enrollment"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type TeamEnrollmentStore struct{ pool *pgxpool.Pool }

func NewTeamEnrollmentStore(pool *pgxpool.Pool) *TeamEnrollmentStore {
	return &TeamEnrollmentStore{pool: pool}
}

func (s *TeamEnrollmentStore) Session(ctx context.Context, hash string) (enrollment.Session, error) {
	var x enrollment.Session
	err := s.pool.QueryRow(ctx, `SELECT s.campaign_id,s.team_id,s.expires_at FROM team_sessions s JOIN campaigns c ON c.id=s.campaign_id JOIN campaign_teams t ON t.campaign_id=s.campaign_id AND t.team_id=s.team_id WHERE token_hash=$1 AND revoked_at IS NULL AND expires_at>now() AND c.window_close_at>now() AND c.state='open' AND t.member_user_id IS NULL`, hash).Scan(&x.CampaignID, &x.TeamID, &x.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return enrollment.Session{}, query.ErrNotFound
	}
	return x, err
}
func (s *TeamEnrollmentStore) RevokeSession(ctx context.Context, hash string) error {
	_, err := s.pool.Exec(ctx, `UPDATE team_sessions SET revoked_at=now() WHERE token_hash=$1`, hash)
	return err
}

func (s *TeamEnrollmentStore) RevokeTeamSessions(ctx context.Context, campaign, team string) error {
	_, err := s.pool.Exec(ctx, `UPDATE team_sessions SET revoked_at=COALESCE(revoked_at,now()) WHERE campaign_id=$1 AND team_id=$2`, campaign, team)
	return err
}

// IssueTeamToken creates a reusable team login credential and revokes prior
// active credentials for the same campaign/team. Existing sessions remain
// valid until their own expiry or explicit logout.
func (s *TeamEnrollmentStore) IssueTeamToken(ctx context.Context, campaign, team, hash string, expires time.Time) (enrollment.Enrollment, error) {
	x := enrollment.Enrollment{CampaignID: campaign, TeamID: team, TokenHash: hash, IssuedAt: time.Now().UTC(), ExpiresAt: expires}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return x, err
	}
	defer tx.Rollback(ctx)
	var closeAt time.Time
	if err = tx.QueryRow(ctx, `SELECT c.window_close_at FROM campaigns c JOIN campaign_teams t ON t.campaign_id=c.id WHERE c.id=$1 AND t.team_id=$2 AND t.member_user_id IS NULL AND c.state <> 'archived' AND c.window_close_at>now() FOR UPDATE OF t`, campaign, team).Scan(&closeAt); err != nil {
		return x, err
	}
	if x.ExpiresAt.After(closeAt) {
		x.ExpiresAt = closeAt
	}
	if !x.ExpiresAt.After(x.IssuedAt) {
		return x, query.ErrNotFound
	}
	if _, err = tx.Exec(ctx, `UPDATE team_tokens SET revoked_at=now() WHERE campaign_id=$1 AND team_id=$2 AND revoked_at IS NULL`, campaign, team); err != nil {
		return x, err
	}
	if err = tx.QueryRow(ctx, `INSERT INTO team_tokens(campaign_id,team_id,token_hash,issued_at,expires_at) VALUES($1,$2,$3,$4,$5) RETURNING issued_at`, campaign, team, hash, x.IssuedAt, x.ExpiresAt).Scan(&x.IssuedAt); err != nil {
		return x, err
	}
	return x, tx.Commit(ctx)
}

// IssueTeamTokenIfMissing repairs a roster row whose first token write failed.
// A live token is never rotated by an import retry.
func (s *TeamEnrollmentStore) IssueTeamTokenIfMissing(ctx context.Context, campaign, team, hash string, expires time.Time) (enrollment.Enrollment, bool, error) {
	x := enrollment.Enrollment{CampaignID: campaign, TeamID: team, TokenHash: hash, IssuedAt: time.Now().UTC(), ExpiresAt: expires}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return x, false, err
	}
	defer tx.Rollback(ctx)
	var closeAt time.Time
	if err := tx.QueryRow(ctx, `SELECT c.window_close_at FROM campaigns c JOIN campaign_teams t ON t.campaign_id=c.id WHERE c.id=$1 AND t.team_id=$2 AND t.member_user_id IS NULL AND c.state <> 'archived' AND c.window_close_at>now() FOR UPDATE OF t`, campaign, team).Scan(&closeAt); err != nil {
		return x, false, err
	}
	if x.ExpiresAt.After(closeAt) {
		x.ExpiresAt = closeAt
	}
	if !x.ExpiresAt.After(x.IssuedAt) {
		return x, false, query.ErrNotFound
	}
	var existing bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM team_tokens WHERE campaign_id=$1 AND team_id=$2 AND revoked_at IS NULL AND expires_at>now())`, campaign, team).Scan(&existing); err != nil {
		return x, false, err
	}
	if existing {
		return x, false, tx.Commit(ctx)
	}
	if err := tx.QueryRow(ctx, `INSERT INTO team_tokens(campaign_id,team_id,token_hash,issued_at,expires_at) VALUES($1,$2,$3,$4,$5) RETURNING issued_at`, campaign, team, hash, x.IssuedAt, x.ExpiresAt).Scan(&x.IssuedAt); err != nil {
		return x, false, err
	}
	return x, true, tx.Commit(ctx)
}

func (s *TeamEnrollmentStore) RedeemTeamToken(ctx context.Context, hash, sessionHash string) (enrollment.Enrollment, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return enrollment.Enrollment{}, err
	}
	defer tx.Rollback(ctx)
	var x enrollment.Enrollment
	var state string
	err = tx.QueryRow(ctx, `SELECT t.campaign_id,t.team_id,t.token_hash,t.issued_at,LEAST(t.expires_at,c.window_close_at),c.state FROM team_tokens t JOIN campaigns c ON c.id=t.campaign_id JOIN campaign_teams ct ON ct.campaign_id=t.campaign_id AND ct.team_id=t.team_id WHERE t.token_hash=$1 AND t.revoked_at IS NULL AND t.expires_at>now() AND c.window_close_at>now() AND c.state IN ('committed','open') AND ct.member_user_id IS NULL`, hash).Scan(&x.CampaignID, &x.TeamID, &x.TokenHash, &x.IssuedAt, &x.ExpiresAt, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return x, query.ErrNotFound
	}
	if err != nil {
		return x, err
	}
	if state != "open" {
		return x, enrollment.ErrCampaignNotOpen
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
