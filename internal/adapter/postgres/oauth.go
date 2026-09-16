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
	StudentID string `json:"student_id"`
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
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return AuthUser{}, err
	}
	defer tx.Rollback(ctx)
	// Never trust a role claim from the provider. Only the configured bootstrap ID can be promoted here.
	role := "contestant"
	if bootstrap != "" && studentID == bootstrap {
		role = "super_admin"
	}
	_, err = tx.Exec(ctx, `INSERT INTO users(student_id,name,email,profile,role,last_login_at) VALUES($1,$2,$3,$4,$5,now()) ON CONFLICT(student_id) DO UPDATE SET name=COALESCE(NULLIF(EXCLUDED.name,''),users.name),email=EXCLUDED.email,profile=EXCLUDED.profile,last_login_at=now(),role=CASE WHEN EXCLUDED.role='super_admin' THEN 'super_admin' ELSE users.role END`, studentID, name, email, profile, role)
	if err != nil {
		return AuthUser{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO oauth_identities(issuer,subject,student_id) VALUES($1,$2,$3) ON CONFLICT(issuer,subject) DO NOTHING`, issuer, subject, studentID)
	if err != nil {
		return AuthUser{}, err
	}
	var bound string
	err = tx.QueryRow(ctx, `SELECT student_id FROM oauth_identities WHERE issuer=$1 AND subject=$2`, issuer, subject).Scan(&bound)
	if err != nil {
		return AuthUser{}, err
	}
	if bound != studentID {
		return AuthUser{}, errors.New("OIDC subject is already bound to another student")
	}
	// Accept a pending invitation only after the provider identity has been verified.
	tag, err := tx.Exec(ctx, `UPDATE admin_invites SET status='accepted',accepted_at=now() WHERE student_id=$1 AND status='pending'`, studentID)
	if err != nil {
		return AuthUser{}, err
	}
	if tag.RowsAffected() > 0 {
		if _, err = tx.Exec(ctx, `UPDATE users SET role='admin' WHERE student_id=$1 AND role='contestant'`, studentID); err != nil {
			return AuthUser{}, err
		}
	}
	var u AuthUser
	err = tx.QueryRow(ctx, `SELECT student_id,COALESCE(name,''),COALESCE(email,''),role FROM users WHERE student_id=$1`, studentID).Scan(&u.StudentID, &u.Name, &u.Email, &u.Role)
	if err != nil {
		return AuthUser{}, err
	}
	return u, tx.Commit(ctx)
}
func (s *IdentityRepository) SaveSession(ctx context.Context, a AuthSession) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM oauth_sessions WHERE expires_at < now()`)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO oauth_sessions(token_hash,student_id,expires_at) VALUES($1,$2,$3)`, a.TokenHash, a.User.StudentID, a.ExpiresAt)
	return err
}
func (s *IdentityRepository) Session(ctx context.Context, hash string) (AuthSession, error) {
	var a AuthSession
	a.TokenHash = hash
	err := s.pool.QueryRow(ctx, `SELECT u.student_id,COALESCE(u.name,''),COALESCE(u.email,''),u.role,s.campaign_id,s.team_id,s.expires_at FROM oauth_sessions s JOIN users u USING(student_id) WHERE s.token_hash=$1 AND s.expires_at>now()`, hash).Scan(&a.User.StudentID, &a.User.Name, &a.User.Email, &a.User.Role, &a.CampaignID, &a.TeamID, &a.ExpiresAt)
	return a, authErr(err)
}
func (s *IdentityRepository) DeleteSession(ctx context.Context, hash string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM oauth_sessions WHERE token_hash=$1`, hash)
	return err
}
func (s *IdentityRepository) Memberships(ctx context.Context, student string) ([]AuthMembership, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.id,c.name,t.team_id,t.name,c.state FROM campaign_teams t JOIN campaigns c ON c.id=t.campaign_id WHERE t.student_id=$1 ORDER BY c.window_open_at DESC,c.id,t.team_id`, student)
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
	tag, err := s.pool.Exec(ctx, `UPDATE oauth_sessions s SET campaign_id=$2,team_id=$3 WHERE token_hash=$1 AND expires_at>now() AND EXISTS(SELECT 1 FROM campaign_teams t WHERE t.campaign_id=$2 AND t.team_id=$3 AND t.student_id=s.student_id)`, hash, campaign, team)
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
	tag, err := s.pool.Exec(ctx, `UPDATE oauth_sessions SET join_attempts=CASE WHEN join_window<now()-interval '1 minute' THEN 1 ELSE join_attempts+1 END,join_window=CASE WHEN join_window<now()-interval '1 minute' THEN now() ELSE join_window END WHERE token_hash=$1 AND expires_at>now() AND (join_window<now()-interval '1 minute' OR join_attempts<10)`, hash)
	return tag.RowsAffected() > 0, err
}
