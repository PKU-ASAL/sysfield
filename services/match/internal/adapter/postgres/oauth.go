package postgres

import (
	"context"
	"encoding/json"
	"errors"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/browserauth"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type IdentityRepository struct{ pool *pgxpool.Pool }

func NewIdentityRepository(pool *pgxpool.Pool) *IdentityRepository {
	return &IdentityRepository{pool: pool}
}
func authErr(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return query.ErrNotFound
	}
	return err
}
func (s *IdentityRepository) SaveFlow(ctx context.Context, f browserauth.Flow) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM oauth_login_flows WHERE expires_at < now()`)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO oauth_login_flows(state_hash,browser_hash,verifier,nonce,return_to,expires_at) VALUES($1,$2,$3,$4,$5,$6)`, f.StateHash, f.BrowserHash, f.Verifier, f.Nonce, f.ReturnTo, f.ExpiresAt)
	return err
}
func (s *IdentityRepository) ConsumeFlow(ctx context.Context, state, browser string) (browserauth.Flow, error) {
	var f browserauth.Flow
	err := s.pool.QueryRow(ctx, `DELETE FROM oauth_login_flows WHERE state_hash=$1 AND browser_hash=$2 AND expires_at>now() RETURNING verifier,nonce,return_to,expires_at`, state, browser).Scan(&f.Verifier, &f.Nonce, &f.ReturnTo, &f.ExpiresAt)
	return f, authErr(err)
}
func (s *IdentityRepository) LoginUser(ctx context.Context, issuer, subject, studentID, name, email string, profile json.RawMessage, bootstrap string) (browserauth.User, error) {
	if issuer == "" || subject == "" || studentID == "" {
		return browserauth.User{}, errors.New("OIDC identity requires issuer, subject and verified student ID")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return browserauth.User{}, err
	}
	defer tx.Rollback(ctx)
	var userID, boundStudent string
	err = tx.QueryRow(ctx, `SELECT user_id,student_id FROM oidc_identities WHERE issuer=$1 AND subject=$2 FOR UPDATE`, issuer, subject).Scan(&userID, &boundStudent)
	switch {
	case err == nil:
		if boundStudent != studentID {
			return browserauth.User{}, errors.New("OIDC subject's verified student ID changed; manual identity recovery required")
		}
		_, err = tx.Exec(ctx, `UPDATE users SET name=COALESCE(NULLIF($2,''),name),email=$3,last_login_at=now() WHERE id=$1`, userID, name, email)
		if err == nil {
			_, err = tx.Exec(ctx, `UPDATE oidc_identities SET profile=$3 WHERE issuer=$1 AND subject=$2`, issuer, subject, profile)
		}
	case errors.Is(err, pgx.ErrNoRows):
		role := "contestant"
		if bootstrap != "" && studentID == bootstrap {
			role = "super_admin"
		}
		err = tx.QueryRow(ctx, `INSERT INTO users(name,email,role,status,last_login_at) VALUES($1,$2,$3,'approved',now()) RETURNING id`, name, email, role).Scan(&userID)
		if err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO account_registration_events(user_id,source,status) VALUES($1,'oidc','approved')`, userID)
		}
		if err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO oidc_identities(issuer,subject,user_id,student_id,profile) VALUES($1,$2,$3,$4,$5)`, issuer, subject, userID, studentID, profile)
		}
	default:
		return browserauth.User{}, err
	}
	if err != nil {
		return browserauth.User{}, err
	}
	// Pending external identifiers become user memberships only after OIDC verification.
	tag, err := tx.Exec(ctx, `UPDATE admin_invites SET status='accepted',accepted_at=now(),accepted_by_user_id=$3 WHERE issuer=$1 AND student_id=$2 AND status='pending' AND EXISTS(SELECT 1 FROM users WHERE id=$3 AND status<>'suspended')`, issuer, studentID, userID)
	if err != nil {
		return browserauth.User{}, err
	}
	if tag.RowsAffected() > 0 {
		if _, err = tx.Exec(ctx, `UPDATE users SET role='admin',status='approved' WHERE id=$1 AND role='contestant' AND status<>'suspended'`, userID); err != nil {
			return browserauth.User{}, err
		}
	}

	u := browserauth.User{StudentID: studentID}
	err = tx.QueryRow(ctx, `SELECT id,COALESCE(name,''),COALESCE(email,''),role,status FROM users WHERE id=$1`, userID).Scan(&u.ID, &u.Name, &u.Email, &u.Role, &u.Status)
	if err != nil {
		return browserauth.User{}, err
	}
	return u, tx.Commit(ctx)
}
func (s *IdentityRepository) SaveSession(ctx context.Context, a browserauth.Session) error {
	if a.Mode == "" {
		a.Mode = "oidc"
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM browser_sessions WHERE expires_at < now()`)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO browser_sessions(token_hash,user_id,expires_at,auth_mode,campaign_id,team_id,scope_campaign_id,scope_team_id,source_credential) VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,''),NULLIF($8,''),NULLIF($9,''))`, a.TokenHash, a.User.ID, a.ExpiresAt, a.Mode, a.CampaignID, a.TeamID, a.ScopeCampaignID, a.ScopeTeamID, a.SourceCredential)
	return err
}
func (s *IdentityRepository) Session(ctx context.Context, hash string) (browserauth.Session, error) {
	var a browserauth.Session
	a.TokenHash = hash
	err := s.pool.QueryRow(ctx, `SELECT u.id,COALESCE((SELECT i.student_id FROM oidc_identities i WHERE i.user_id=u.id ORDER BY i.issuer LIMIT 1),''),COALESCE(u.name,''),COALESCE(u.email,''),u.role,u.status,COALESCE(s.campaign_id,''),COALESCE(s.team_id,''),s.expires_at,s.auth_mode,COALESCE(s.scope_campaign_id,''),COALESCE(s.scope_team_id,''),COALESCE(s.source_credential,'') FROM browser_sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=$1 AND s.expires_at>now() AND u.activated_at IS NOT NULL AND u.status<>'suspended'
 AND (s.source_credential IS NULL OR EXISTS(SELECT 1 FROM team_tokens k WHERE k.token_hash=s.source_credential AND k.revoked_at IS NULL AND k.expires_at>now()))`, hash).Scan(&a.User.ID, &a.User.StudentID, &a.User.Name, &a.User.Email, &a.User.Role, &a.User.Status, &a.CampaignID, &a.TeamID, &a.ExpiresAt, &a.Mode, &a.ScopeCampaignID, &a.ScopeTeamID, &a.SourceCredential)
	if a.ScopeCampaignID != "" {
		a.User.Role = "contestant"
	}
	return a, authErr(err)
}
func (s *IdentityRepository) SessionUser(ctx context.Context, userID string) (browserauth.User, error) {
	var u browserauth.User
	err := s.pool.QueryRow(ctx, `SELECT id,COALESCE(name,''),COALESCE(email,''),role,status FROM users WHERE id=$1`, userID).Scan(&u.ID, &u.Name, &u.Email, &u.Role, &u.Status)
	return u, authErr(err)
}
func (s *IdentityRepository) ListUsers(ctx context.Context) ([]browserauth.User, error) {
	rows, err := s.pool.Query(ctx, `SELECT u.id,COALESCE(i.student_id,''),COALESCE(u.name,''),COALESCE(u.email,''),u.role,u.status FROM users u LEFT JOIN LATERAL (SELECT student_id FROM oidc_identities WHERE user_id=u.id ORDER BY issuer LIMIT 1) i ON true ORDER BY u.created_at DESC,u.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := []browserauth.User{}
	for rows.Next() {
		var u browserauth.User
		if err := rows.Scan(&u.ID, &u.StudentID, &u.Name, &u.Email, &u.Role, &u.Status); err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, rows.Err()
}
func (s *IdentityRepository) ListAvailableCampaigns(ctx context.Context, userID string) ([]browserauth.CampaignParticipation, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.id,c.name,c.state,t.team_id IS NOT NULL,
 (SELECT count(DISTINCT e.assignment_id) FROM match_seats seat JOIN match_environments e ON e.match_id=seat.match_id WHERE seat.campaign_id=c.id AND seat.team_id=t.team_id),
 c.mode, c.mode='adversarial' AND t.team_id IS NOT NULL AND NOT EXISTS(SELECT 1 FROM match_seats seat WHERE seat.campaign_id=c.id AND seat.team_id=t.team_id)
 FROM campaigns c LEFT JOIN campaign_teams t ON t.campaign_id=c.id AND t.member_user_id=$1
 WHERE t.team_id IS NOT NULL OR (c.state IN ('committed','open') AND c.window_close_at>now())
 ORDER BY c.window_open_at DESC,c.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []browserauth.CampaignParticipation{}
	for rows.Next() {
		var item browserauth.CampaignParticipation
		if err := rows.Scan(&item.ID, &item.Name, &item.State, &item.Joined, &item.AssignmentCount, &item.Mode, &item.WaitingForPairing); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *IdentityRepository) SetUserStatus(ctx context.Context, userID, status, actorID string) error {
	if status != "approved" && status != "suspended" {
		return errors.New("invalid user status transition")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var actorRole, actorStatus string
	if err := tx.QueryRow(ctx, `SELECT role,status FROM users WHERE id=$1 FOR SHARE`, actorID).Scan(&actorRole, &actorStatus); err != nil {
		return err
	}
	if actorStatus != "approved" || (actorRole != "admin" && actorRole != "super_admin") {
		return errors.New("administrator required")
	}
	var previous, role string
	if err := tx.QueryRow(ctx, `SELECT status,role FROM users WHERE id=$1 FOR UPDATE`, userID).Scan(&previous, &role); err != nil {
		return authErr(err)
	}
	if role != "contestant" {
		return errors.New("administrator approval status cannot be changed here")
	}
	if previous == status {
		return tx.Commit(ctx)
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET status=$2 WHERE id=$1`, userID, status); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO user_status_events(user_id,actor_user_id,from_status,to_status) VALUES($1,$2,$3,$4)`, userID, actorID, previous, status); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (s *IdentityRepository) DeleteSession(ctx context.Context, hash string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM browser_sessions WHERE token_hash=$1`, hash)
	return err
}
func (s *IdentityRepository) Memberships(ctx context.Context, userID string) ([]browserauth.Membership, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.id,c.name,t.team_id,t.name,c.state,c.mode='adversarial' AND NOT EXISTS(SELECT 1 FROM match_seats seat WHERE seat.campaign_id=c.id AND seat.team_id=t.team_id) FROM campaign_teams t JOIN campaigns c ON c.id=t.campaign_id WHERE t.member_user_id=$1 ORDER BY c.window_open_at DESC,c.id,t.team_id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []browserauth.Membership{}
	for rows.Next() {
		var m browserauth.Membership
		if err := rows.Scan(&m.CampaignID, &m.CampaignName, &m.TeamID, &m.TeamName, &m.State, &m.WaitingForPairing); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
func (s *IdentityRepository) SelectMembership(ctx context.Context, hash, campaign, team string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE browser_sessions s SET campaign_id=$2,team_id=$3 WHERE token_hash=$1 AND expires_at>now() AND (scope_campaign_id IS NULL OR (scope_campaign_id=$2 AND scope_team_id=$3)) AND EXISTS(SELECT 1 FROM campaign_teams t WHERE t.campaign_id=$2 AND t.team_id=$3 AND t.member_user_id=s.user_id)`, hash, campaign, team)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return query.ErrNotFound
	}
	return nil
}
func (s *IdentityRepository) FindAccessCampaign(ctx context.Context, hash string) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, `SELECT id FROM campaigns WHERE access_code_hash=$1 AND state IN ('committed','open') AND window_close_at>now() ORDER BY id LIMIT 1`, hash).Scan(&id)
	return id, authErr(err)
}
func (s *IdentityRepository) AllowJoinAttempt(ctx context.Context, hash string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE browser_sessions SET join_attempts=CASE WHEN join_window<now()-interval '1 minute' THEN 1 ELSE join_attempts+1 END,join_window=CASE WHEN join_window<now()-interval '1 minute' THEN now() ELSE join_window END WHERE token_hash=$1 AND expires_at>now() AND (join_window<now()-interval '1 minute' OR join_attempts<10)`, hash)
	return tag.RowsAffected() > 0, err
}
