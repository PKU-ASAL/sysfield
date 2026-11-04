package postgres

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/browserauth"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"time"
)

type LocalAccountStore struct{ pool *pgxpool.Pool }

func NewLocalAccountStore(pool *pgxpool.Pool) *LocalAccountStore {
	return &LocalAccountStore{pool: pool}
}
func registrationDigest(code string) string {
	h := sha256.Sum256([]byte(code))
	return hex.EncodeToString(h[:])
}
func (s *LocalAccountStore) Register(ctx context.Context, name, password, invite string) (browserauth.User, error) {
	if !validLocalUsername(name) || len(invite) > 256 {
		return browserauth.User{}, browserauth.ErrRegistration
	}
	hash, err := HashLocalPassword(password)
	if err != nil {
		return browserauth.User{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return browserauth.User{}, err
	}
	defer tx.Rollback(ctx)
	// Same lock as bootstrap: the two credential tables share one username namespace.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(2026092001)`); err != nil {
		return browserauth.User{}, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM local_admin_credentials WHERE username=$1 UNION ALL SELECT 1 FROM local_user_credentials WHERE username=$1)`, name).Scan(&exists); err != nil {
		return browserauth.User{}, err
	}
	if exists {
		return browserauth.User{}, browserauth.ErrRegistration
	}
	status := "pending"
	var digest *string
	if invite != "" {
		d := registrationDigest(invite)
		var found string
		err = tx.QueryRow(ctx, `SELECT digest FROM registration_invitations WHERE digest=$1 AND redeemed_by IS NULL AND expires_at>now() FOR UPDATE`, d).Scan(&found)
		if errors.Is(err, pgx.ErrNoRows) {
			return browserauth.User{}, browserauth.ErrRegistration
		}
		if err != nil {
			return browserauth.User{}, err
		}
		digest = &d
		status = "approved"
	}
	user := browserauth.User{Name: name, Role: "contestant", Status: status}
	if err = tx.QueryRow(ctx, `INSERT INTO users(name,role,status) VALUES($1,'contestant',$2) RETURNING id`, name, status).Scan(&user.ID); err != nil {
		return browserauth.User{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO local_user_credentials(user_id,username,password_hash) VALUES($1,$2,$3)`, user.ID, name, hash); err != nil {
		return browserauth.User{}, err
	}
	if digest != nil {
		if _, err = tx.Exec(ctx, `UPDATE registration_invitations SET redeemed_by=$2,redeemed_at=now() WHERE digest=$1`, *digest, user.ID); err != nil {
			return browserauth.User{}, err
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO account_registration_events(user_id,source,status,invitation_digest) VALUES($1,'password',$2,$3)`, user.ID, status, digest); err != nil {
		return browserauth.User{}, err
	}
	return user, tx.Commit(ctx)
}
func (s *LocalAccountStore) IssueRegistrationInvite(ctx context.Context, actor string, expires time.Time) (string, error) {
	if !expires.After(time.Now()) || expires.After(time.Now().Add(7*24*time.Hour)) {
		return "", browserauth.ErrRegistration
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	code := base64.RawURLEncoding.EncodeToString(raw)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	var role, status string
	if err = tx.QueryRow(ctx, `SELECT role,status FROM users WHERE id=$1 FOR SHARE`, actor).Scan(&role, &status); err != nil {
		return "", err
	}
	if status != "approved" || (role != "admin" && role != "super_admin") {
		return "", browserauth.ErrRegistration
	}
	if _, err = tx.Exec(ctx, `INSERT INTO registration_invitations(digest,issued_by,expires_at) VALUES($1,$2,$3)`, registrationDigest(code), actor, expires); err != nil {
		return "", err
	}
	return code, tx.Commit(ctx)
}
func (s *LocalAccountStore) Login(ctx context.Context, name, password string) (browserauth.User, error) {
	if len(password) > 1024 || !validLocalUsername(name) {
		return browserauth.User{}, query.ErrNotFound
	}
	u, err := NewLocalAdminStore(s.pool).Login(ctx, name, password)
	if err == nil {
		return u, nil
	}
	if !errors.Is(err, query.ErrNotFound) {
		return browserauth.User{}, err
	}
	var hash string
	err = s.pool.QueryRow(ctx, `SELECT u.id,u.name,COALESCE(u.email,''),u.role,u.status,c.password_hash FROM local_user_credentials c JOIN users u ON u.id=c.user_id WHERE username=$1`, name).Scan(&u.ID, &u.Name, &u.Email, &u.Role, &u.Status, &hash)
	if err != nil {
		return browserauth.User{}, authErr(err)
	}
	if !VerifyLocalPassword(hash, password) || u.Status == "suspended" {
		return browserauth.User{}, query.ErrNotFound
	}
	u.PasswordAccount = true
	return u, nil
}
func (s *LocalAccountStore) ChangePassword(ctx context.Context, name, old, next string) error {
	var ordinary bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM local_user_credentials WHERE username=$1)`, name).Scan(&ordinary); err != nil {
		return err
	}
	if !ordinary {
		return NewLocalAdminStore(s.pool).ChangePassword(ctx, name, old, next)
	}
	hash, err := HashLocalPassword(next)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var id, stored string
	if err = tx.QueryRow(ctx, `SELECT user_id,password_hash FROM local_user_credentials WHERE username=$1 FOR UPDATE`, name).Scan(&id, &stored); err != nil {
		return authErr(err)
	}
	if !VerifyLocalPassword(stored, old) {
		return query.ErrNotFound
	}
	if _, err = tx.Exec(ctx, `UPDATE local_user_credentials SET password_hash=$2 WHERE user_id=$1`, id, hash); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM browser_sessions WHERE user_id=$1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
