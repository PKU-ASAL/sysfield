package postgres

import (
	"context"
	"errors"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/enrollment"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/configenv"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type TeamEnrollmentStore struct {
	pool *pgxpool.Pool
	// invitationTTL bounds a new activation invitation; zero keeps configenv.DefaultInvitationTTL.
	invitationTTL time.Duration
}

func NewTeamEnrollmentStore(pool *pgxpool.Pool) *TeamEnrollmentStore {
	return &TeamEnrollmentStore{pool: pool}
}

// WithInvitationTTL sets how long a new activation invitation stays valid; the campaign close still caps it.
func (s *TeamEnrollmentStore) WithInvitationTTL(ttl time.Duration) *TeamEnrollmentStore {
	s.invitationTTL = ttl
	return s
}

func (s *TeamEnrollmentStore) invitationSeconds() int64 {
	ttl := s.invitationTTL
	if ttl <= 0 {
		ttl = configenv.DefaultInvitationTTL
	}
	return int64(ttl / time.Second)
}

func (s *TeamEnrollmentStore) RedeemTeamToken(ctx context.Context, hash, sessionHash string) (enrollment.Enrollment, error) {
	var x enrollment.Enrollment
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return x, err
	}
	defer tx.Rollback(ctx)
	var uid, status string
	var campaignID, teamID string
	if err = tx.QueryRow(ctx, `SELECT campaign_id,team_id FROM team_tokens WHERE token_hash=$1`, hash).Scan(&campaignID, &teamID); err != nil {
		return x, query.ErrNotFound
	}
	if _, err = tx.Exec(ctx, `SELECT id FROM campaigns WHERE id=$1 FOR SHARE`, campaignID); err != nil {
		return x, err
	}
	if err = tx.QueryRow(ctx, `SELECT member_user_id FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2`, campaignID, teamID).Scan(&uid); err != nil {
		return x, err
	}
	if _, err = tx.Exec(ctx, `SELECT team_id FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2 FOR SHARE`, campaignID, teamID); err != nil {
		return x, err
	}
	if _, err = tx.Exec(ctx, `SELECT id FROM users WHERE id=$1 FOR SHARE`, uid); err != nil {
		return x, err
	}
	err = tx.QueryRow(ctx, `SELECT t.campaign_id,t.team_id,t.token_hash,t.issued_at,LEAST(t.expires_at,c.window_close_at,now()+interval '8 hours'),ct.member_user_id,u.status FROM team_tokens t JOIN campaigns c ON c.id=t.campaign_id JOIN campaign_teams ct ON ct.campaign_id=t.campaign_id AND ct.team_id=t.team_id JOIN users u ON u.id=ct.member_user_id WHERE t.token_hash=$1 AND t.revoked_at IS NULL AND t.expires_at>now() AND c.window_close_at>now() AND c.state IN ('committed','open') AND u.activated_at IS NOT NULL FOR SHARE OF t`, hash).Scan(&x.CampaignID, &x.TeamID, &x.TokenHash, &x.IssuedAt, &x.ExpiresAt, &uid, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return x, query.ErrNotFound
	}
	if err != nil {
		return x, err
	}
	if status != "approved" {
		return x, query.ErrNotFound
	}
	_, err = tx.Exec(ctx, `INSERT INTO browser_sessions(token_hash,user_id,expires_at,auth_mode,campaign_id,team_id,scope_campaign_id,scope_team_id,source_credential) VALUES($1,$2,$3,'team_token',$4,$5,$4,$5,$6)`, sessionHash, uid, x.ExpiresAt, x.CampaignID, x.TeamID, hash)
	if err != nil {
		return x, err
	}
	return x, tx.Commit(ctx)
}

func (s *TeamEnrollmentStore) RevokeTeamSessions(ctx context.Context, campaign, team string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM browser_sessions WHERE scope_campaign_id=$1 AND scope_team_id=$2`, campaign, team)
	return err
}
