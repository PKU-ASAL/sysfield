package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type AuthUser struct {
	ID        string `json:"id"`
	StudentID string `json:"student_id,omitempty"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	Role      string `json:"role"`
}
type AuthMembership struct {
	CampaignID   string `json:"campaign_id"`
	CampaignName string `json:"campaign_name"`
	TeamID       string `json:"team_id"`
	TeamName     string `json:"team_name"`
	State        string `json:"state"`
}
type AuthFlow struct {
	StateHash, BrowserHash, Verifier, Nonce, ReturnTo string
	ExpiresAt                                         time.Time
}
type AuthSession struct {
	TokenHash          string
	User               AuthUser
	CampaignID, TeamID string
	Mode               string
	ExpiresAt          time.Time
}
type IdentityRepository struct{ pool *pgxpool.Pool }

func NewIdentityRepository(pool *pgxpool.Pool) *IdentityRepository {
	return &IdentityRepository{pool: pool}
}
func authErr(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
func (s *IdentityRepository) SaveFlow(ctx context.Context, f AuthFlow) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM oauth_login_flows WHERE expires_at < now()`)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO oauth_login_flows(state_hash,browser_hash,verifier,nonce,return_to,expires_at) VALUES($1,$2,$3,$4,$5,$6)`, f.StateHash, f.BrowserHash, f.Verifier, f.Nonce, f.ReturnTo, f.ExpiresAt)
	return err
}
func (s *IdentityRepository) ConsumeFlow(ctx context.Context, state, browser string) (AuthFlow, error) {
	var f AuthFlow
	err := s.pool.QueryRow(ctx, `DELETE FROM oauth_login_flows WHERE state_hash=$1 AND browser_hash=$2 AND expires_at>now() RETURNING verifier,nonce,return_to,expires_at`, state, browser).Scan(&f.Verifier, &f.Nonce, &f.ReturnTo, &f.ExpiresAt)
	return f, authErr(err)
}
func (s *IdentityRepository) LoginUser(ctx context.Context, issuer, subject, studentID, name, email string, profile json.RawMessage, bootstrap string) (AuthUser, error) {
	if issuer == "" || subject == "" || studentID == "" {
		return AuthUser{}, errors.New("OIDC identity requires issuer, subject and verified student ID")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return AuthUser{}, err
	}
	defer tx.Rollback(ctx)
	var userID, boundStudent string
	err = tx.QueryRow(ctx, `SELECT user_id,student_id FROM oidc_identities WHERE issuer=$1 AND subject=$2 FOR UPDATE`, issuer, subject).Scan(&userID, &boundStudent)
	switch {
	case err == nil:
		if boundStudent != studentID {
			return AuthUser{}, errors.New("OIDC subject's verified student ID changed; manual identity recovery required")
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
		err = tx.QueryRow(ctx, `INSERT INTO users(name,email,role,last_login_at) VALUES($1,$2,$3,now()) RETURNING id`, name, email, role).Scan(&userID)
		if err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO oidc_identities(issuer,subject,user_id,student_id,profile) VALUES($1,$2,$3,$4,$5)`, issuer, subject, userID, studentID, profile)
		}
	default:
		return AuthUser{}, err
	}
	if err != nil {
		return AuthUser{}, err
	}
	// Pending external identifiers become user memberships only after OIDC verification.
	tag, err := tx.Exec(ctx, `UPDATE admin_invites SET status='accepted',accepted_at=now(),accepted_by_user_id=$3 WHERE issuer=$1 AND student_id=$2 AND status='pending'`, issuer, studentID, userID)
	if err != nil {
		return AuthUser{}, err
	}
	if tag.RowsAffected() > 0 {
		if _, err = tx.Exec(ctx, `UPDATE users SET role='admin' WHERE id=$1 AND role='contestant'`, userID); err != nil {
			return AuthUser{}, err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE campaign_teams SET member_user_id=$3 WHERE invited_issuer=$1 AND invited_student_id=$2 AND (member_user_id IS NULL OR member_user_id=$3)`, issuer, studentID, userID); err != nil {
		return AuthUser{}, err
	}
	u := AuthUser{StudentID: studentID}
	err = tx.QueryRow(ctx, `SELECT id,COALESCE(name,''),COALESCE(email,''),role FROM users WHERE id=$1`, userID).Scan(&u.ID, &u.Name, &u.Email, &u.Role)
	if err != nil {
		return AuthUser{}, err
	}
	return u, tx.Commit(ctx)
}
func (s *IdentityRepository) SaveSession(ctx context.Context, a AuthSession) error {
	if a.Mode == "" {
		a.Mode = "oidc"
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM browser_sessions WHERE expires_at < now()`)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO browser_sessions(token_hash,user_id,expires_at,auth_mode) VALUES($1,$2,$3,$4)`, a.TokenHash, a.User.ID, a.ExpiresAt, a.Mode)
	return err
}
func (s *IdentityRepository) Session(ctx context.Context, hash string) (AuthSession, error) {
	var a AuthSession
	a.TokenHash = hash
	err := s.pool.QueryRow(ctx, `SELECT u.id,COALESCE((SELECT i.student_id FROM oidc_identities i WHERE i.user_id=u.id ORDER BY i.issuer LIMIT 1),''),COALESCE(u.name,''),COALESCE(u.email,''),u.role,s.campaign_id,s.team_id,s.expires_at,s.auth_mode FROM browser_sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=$1 AND s.expires_at>now()`, hash).Scan(&a.User.ID, &a.User.StudentID, &a.User.Name, &a.User.Email, &a.User.Role, &a.CampaignID, &a.TeamID, &a.ExpiresAt, &a.Mode)
	return a, authErr(err)
}
func (s *IdentityRepository) DeleteSession(ctx context.Context, hash string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM browser_sessions WHERE token_hash=$1`, hash)
	return err
}
func (s *IdentityRepository) Memberships(ctx context.Context, userID string) ([]AuthMembership, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.id,c.name,t.team_id,t.name,c.state FROM campaign_teams t JOIN campaigns c ON c.id=t.campaign_id WHERE t.member_user_id=$1 ORDER BY c.window_open_at DESC,c.id,t.team_id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuthMembership{}
	for rows.Next() {
		var m AuthMembership
		if err := rows.Scan(&m.CampaignID, &m.CampaignName, &m.TeamID, &m.TeamName, &m.State); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
func (s *IdentityRepository) SelectMembership(ctx context.Context, hash, campaign, team string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE browser_sessions s SET campaign_id=$2,team_id=$3 WHERE token_hash=$1 AND expires_at>now() AND EXISTS(SELECT 1 FROM campaign_teams t WHERE t.campaign_id=$2 AND t.team_id=$3 AND t.member_user_id=s.user_id)`, hash, campaign, team)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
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
