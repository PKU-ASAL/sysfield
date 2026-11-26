package postgres

import (
	"context"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/enrollment"
	"github.com/jackc/pgx/v5"
)

func (s *TeamEnrollmentStore) Invitation(ctx context.Context, digest string) (enrollment.Invitation, error) {
	var out enrollment.Invitation
	err := s.pool.QueryRow(ctx, `SELECT i.campaign_id,i.team_id,t.name,i.expires_at FROM team_invitations i JOIN campaign_teams t USING(campaign_id,team_id) JOIN campaigns c ON c.id=i.campaign_id WHERE i.digest=$1 AND i.used_at IS NULL AND i.revoked_at IS NULL AND i.expires_at>now() AND c.window_close_at>now() AND c.state IN ('committed','open')`, digest).Scan(&out.CampaignID, &out.TeamID, &out.Name, &out.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, enrollment.ErrInvitation
	}
	return out, err
}
func (s *TeamEnrollmentStore) Activate(ctx context.Context, digest, tokenHash string) (enrollment.Invitation, error) {
	out, err := s.Invitation(ctx, digest)
	if err != nil {
		return out, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	var uid string
	// Match lifecycle lock order: campaign then team, then invitation/credentials.
	var state string
	if err = tx.QueryRow(ctx, `SELECT state FROM campaigns WHERE id=$1 AND window_close_at>now() FOR SHARE`, out.CampaignID).Scan(&state); err != nil {
		return out, enrollment.ErrInvitation
	}
	if state != "committed" && state != "open" {
		return out, enrollment.ErrInvitation
	}
	if err = tx.QueryRow(ctx, `SELECT member_user_id FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2 FOR UPDATE`, out.CampaignID, out.TeamID).Scan(&uid); err != nil {
		return out, err
	}
	tag, err := tx.Exec(ctx, `UPDATE team_invitations SET used_at=now() WHERE digest=$1 AND used_at IS NULL AND revoked_at IS NULL AND expires_at>now()`, digest)
	if err != nil {
		return out, err
	}
	if tag.RowsAffected() != 1 {
		return out, enrollment.ErrInvitation
	}
	tag, err = tx.Exec(ctx, `UPDATE users SET activated_at=COALESCE(activated_at,now()) WHERE id=$1 AND status='approved'`, uid)
	if err != nil {
		return out, err
	}
	if tag.RowsAffected() != 1 {
		return out, enrollment.ErrInvitation
	}
	if _, err = tx.Exec(ctx, `INSERT INTO team_tokens(campaign_id,team_id,token_hash,issued_at,expires_at) SELECT id,$2,$3,now(),window_close_at FROM campaigns WHERE id=$1`, out.CampaignID, out.TeamID, tokenHash); err != nil {
		return out, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO team_identity_events(campaign_id,team_id,action,actor) VALUES($1,$2,'activate',$3)`, out.CampaignID, out.TeamID, uid); err != nil {
		return out, err
	}
	return out, tx.Commit(ctx)
}
func (s *TeamEnrollmentStore) ResetInvitation(ctx context.Context, campaign, team, digest, actor string) (enrollment.Invitation, error) {
	var out enrollment.Invitation
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	var uid string
	var role, status string
	if err = tx.QueryRow(ctx, `SELECT role,status FROM users WHERE id=$1 FOR SHARE`, actor).Scan(&role, &status); err != nil {
		return out, err
	}
	if status != "approved" || (role != "admin" && role != "super_admin") {
		return out, errors.New("administrator required")
	}
	if err = tx.QueryRow(ctx, `SELECT id,LEAST(window_close_at,now()+make_interval(secs => $2)) FROM campaigns WHERE id=$1 AND state IN ('committed','open') AND window_close_at>now() FOR SHARE`, campaign, s.invitationSeconds()).Scan(&out.CampaignID, &out.ExpiresAt); err != nil {
		return out, err
	}
	if err = tx.QueryRow(ctx, `SELECT team_id,name,member_user_id FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2 FOR UPDATE`, campaign, team).Scan(&out.TeamID, &out.Name, &uid); err != nil {
		return out, err
	}
	for _, query := range []string{
		`UPDATE team_tokens SET revoked_at=COALESCE(revoked_at,now()) WHERE campaign_id=$1 AND team_id=$2`,
		`DELETE FROM browser_sessions WHERE source_credential IN (SELECT token_hash FROM team_tokens WHERE campaign_id=$1 AND team_id=$2)`,
		`UPDATE api_credentials SET revoked_at=COALESCE(revoked_at,now()) WHERE campaign_id=$1 AND team_id=$2`,
		`UPDATE team_invitations SET revoked_at=COALESCE(revoked_at,now()) WHERE campaign_id=$1 AND team_id=$2 AND used_at IS NULL`,
	} {
		if _, err = tx.Exec(ctx, query, campaign, team); err != nil {
			return out, err
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO team_invitations(digest,campaign_id,team_id,expires_at) VALUES($1,$2,$3,$4)`, digest, campaign, team, out.ExpiresAt); err != nil {
		return out, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO team_identity_events(campaign_id,team_id,action,actor) VALUES($1,$2,'reset_credentials',$3)`, campaign, team, actor); err != nil {
		return out, err
	}
	return out, tx.Commit(ctx)
}
