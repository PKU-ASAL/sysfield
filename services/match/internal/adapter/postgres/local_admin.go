package postgres

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/browserauth"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/argon2"
)

const localHashMemory = 32 * 1024

func HashLocalPassword(password string) (string, error) {
	if len(password) < 16 || len(password) > 1024 {
		return "", browserauth.ErrInvalidLocalPassword
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hash := argon2.IDKey([]byte(password), salt, 2, localHashMemory, 1, 32)
	return "argon2id$v=19$m=32768,t=2,p=1$" + base64.RawStdEncoding.EncodeToString(salt) + "$" + base64.RawStdEncoding.EncodeToString(hash), nil
}

func VerifyLocalPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 5 || parts[0] != "argon2id" || parts[1] != "v=19" || parts[2] != "m=32768,t=2,p=1" {
		return false
	}
	salt, e1 := base64.RawStdEncoding.DecodeString(parts[3])
	expected, e2 := base64.RawStdEncoding.DecodeString(parts[4])
	if e1 != nil || e2 != nil || len(salt) != 16 || len(expected) != 32 {
		return false
	}
	actual := argon2.IDKey([]byte(password), salt, 2, localHashMemory, 1, 32)
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

type LocalAdminStore struct{ pool *pgxpool.Pool }

func NewLocalAdminStore(pool *pgxpool.Pool) *LocalAdminStore { return &LocalAdminStore{pool: pool} }

func validLocalUsername(name string) bool {
	if len(name) < 2 || len(name) > 32 || name[0] < 'a' || name[0] > 'z' {
		return false
	}
	for _, r := range name[1:] {
		if r < 'a' || r > 'z' {
			if r < '0' || r > '9' {
				if r != '_' && r != '-' {
					return false
				}
			}
		}
	}
	return true
}

func (s *LocalAdminStore) Bootstrap(ctx context.Context, username, password string) error {
	if !validLocalUsername(username) {
		return errors.New("invalid local admin username")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(2026092001)`); err != nil {
		return err
	}
	var existing string
	err = tx.QueryRow(ctx, `SELECT username FROM local_admin_credentials WHERE id=1`).Scan(&existing)
	if err == nil {
		if existing != username {
			return errors.New("configured local admin username differs from initialized account")
		}
		return tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	var collision bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM local_user_credentials WHERE username=$1)`, username).Scan(&collision); err != nil {
		return err
	}
	if collision {
		return errors.New("bootstrap username already registered")
	}
	hash, err := HashLocalPassword(password)
	if err != nil {
		return err
	}
	var id string
	if err = tx.QueryRow(ctx, `INSERT INTO users(name,role,status) VALUES($1,'super_admin','approved') RETURNING id`, username).Scan(&id); err != nil {
		return fmt.Errorf("bootstrap local admin user: %w", err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO local_admin_credentials(id,user_id,username,password_hash) VALUES(1,$1,$2,$3)`, id, username, hash); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *LocalAdminStore) Login(ctx context.Context, username, password string) (browserauth.User, error) {
	var user browserauth.User
	var hash string
	err := s.pool.QueryRow(ctx, `SELECT u.id,COALESCE(u.name,''),COALESCE(u.email,''),u.role,u.status,c.password_hash FROM local_admin_credentials c JOIN users u ON u.id=c.user_id WHERE c.username=$1`, username).Scan(&user.ID, &user.Name, &user.Email, &user.Role, &user.Status, &hash)
	if err != nil {
		return browserauth.User{}, authErr(err)
	}
	if !VerifyLocalPassword(hash, password) || user.Role != "super_admin" {
		return browserauth.User{}, query.ErrNotFound
	}
	return user, nil
}

func (s *LocalAdminStore) ChangePassword(ctx context.Context, username, oldPassword, newPassword string) error {
	hash, err := HashLocalPassword(newPassword)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var id, stored string
	err = tx.QueryRow(ctx, `SELECT user_id,password_hash FROM local_admin_credentials WHERE username=$1 FOR UPDATE`, username).Scan(&id, &stored)
	if err != nil {
		return authErr(err)
	}
	if !VerifyLocalPassword(stored, oldPassword) {
		return query.ErrNotFound
	}
	if _, err = tx.Exec(ctx, `UPDATE local_admin_credentials SET password_hash=$2 WHERE user_id=$1`, id, hash); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM browser_sessions WHERE user_id=$1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *LocalAdminStore) ResetPassword(ctx context.Context, username, password string) error {
	hash, err := HashLocalPassword(password)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var id string
	err = tx.QueryRow(ctx, `UPDATE local_admin_credentials SET password_hash=$2 WHERE username=$1 RETURNING user_id`, username, hash).Scan(&id)
	if err != nil {
		return authErr(err)
	}
	if _, err = tx.Exec(ctx, `DELETE FROM browser_sessions WHERE user_id=$1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
