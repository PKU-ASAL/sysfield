package postgres

import (
	"context"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SecurityStore resolves current authority, never roles snapshotted in a credential.
type SecurityStore struct {
	pool *pgxpool.Pool
	mode string
}

func NewSecurityStore(p *pgxpool.Pool) *SecurityStore        { return &SecurityStore{pool: p, mode: "oidc"} }
func (s *SecurityStore) WithMode(mode string) *SecurityStore { s.mode = mode; return s }
func securityErr(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return identity.ErrUnauthenticated
	}
	return err
}
func (s *SecurityStore) AuthenticateSession(ctx context.Context, kind, hash string) (identity.Principal, error) {
	p := identity.Principal{}
	if kind == "user" {
		p.Kind = identity.User
		var status string
		err := s.pool.QueryRow(ctx, `SELECT u.id,u.role,u.status,s.campaign_id,s.team_id FROM browser_sessions s JOIN users u ON u.id=s.user_id WHERE token_hash=$1 AND expires_at>now() AND (s.auth_mode=$2 OR s.auth_mode='password')`, hash, s.mode).Scan(&p.SubjectID, &p.Role, &status, &p.CampaignID, &p.TeamID)
		if err != nil {
			return p, securityErr(err)
		}
		if status == "suspended" {
			return identity.Principal{}, identity.ErrUnauthenticated
		}
		if status != "approved" {
			p.CampaignID = ""
			p.TeamID = ""
		}
		if p.CampaignID != "" {
			var exists bool
			err = s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2 AND member_user_id=$3)`, p.CampaignID, p.TeamID, p.SubjectID).Scan(&exists)
			if err != nil {
				return identity.Principal{}, err
			}
			if !exists {
				p.CampaignID = ""
				p.TeamID = ""
			}
		}
	} else if kind == "team" {
		p.Kind = identity.Team
		err := s.pool.QueryRow(ctx, `SELECT t.team_id,t.campaign_id,t.team_id FROM team_sessions s JOIN campaign_teams t USING(campaign_id,team_id) JOIN campaigns c ON c.id=t.campaign_id WHERE token_hash=$1 AND revoked_at IS NULL AND expires_at>now() AND c.window_close_at>now() AND c.state='open' AND t.member_user_id IS NULL`, hash).Scan(&p.SubjectID, &p.CampaignID, &p.TeamID)
		if err != nil {
			return p, securityErr(err)
		}
	} else {
		return p, identity.ErrUnauthenticated
	}
	return p, nil
}
