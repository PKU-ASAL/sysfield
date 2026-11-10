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
}

func NewSecurityStore(p *pgxpool.Pool) *SecurityStore { return &SecurityStore{pool: p} }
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
		var scopeCampaign, scopeTeam, source *string
		err := s.pool.QueryRow(ctx, `SELECT u.id,u.role,u.status,COALESCE(s.campaign_id,''),COALESCE(s.team_id,''),s.scope_campaign_id,s.scope_team_id,s.source_credential,s.auth_mode FROM browser_sessions s JOIN users u ON u.id=s.user_id WHERE token_hash=$1 AND expires_at>now() AND u.activated_at IS NOT NULL`, hash).Scan(&p.SubjectID, &p.Role, &status, &p.CampaignID, &p.TeamID, &scopeCampaign, &scopeTeam, &source, &p.AuthMethod)
		if err != nil {
			return p, securityErr(err)
		}
		if scopeCampaign != nil {
			p.ScopeCampaignID = *scopeCampaign
			p.ScopeTeamID = *scopeTeam
			p.Role = "contestant"
		}
		if source != nil {
			p.SourceCredential = *source
			var valid bool
			if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM team_tokens WHERE token_hash=$1 AND revoked_at IS NULL AND expires_at>now())`, *source).Scan(&valid); err != nil {
				return p, err
			}
			if !valid {
				return identity.Principal{}, identity.ErrUnauthenticated
			}
		}
		if p.ScopeCampaignID != "" && (p.CampaignID != p.ScopeCampaignID || p.TeamID != p.ScopeTeamID) {
			return identity.Principal{}, identity.ErrUnauthenticated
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
	} else {
		return p, identity.ErrUnauthenticated
	}
	return p, nil
}
