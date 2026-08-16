package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"github.com/pku-asal/cyberfield/internal/core"
	"time"
)

func profileHash(token string) string {
	d := sha256.Sum256([]byte(token))
	return hex.EncodeToString(d[:])
}
func (s *Store) PutAccessProfile(ctx context.Context, token, leaseID, profile string, expires time.Time) error {
	if token == "" || leaseID == "" || profile == "" || expires.IsZero() {
		return core.ErrConflict
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO access_profiles(token_hash,lease_id,profile,expires_at,created_at) VALUES($1,$2,$3,$4,now())`, profileHash(token), leaseID, profile, expires)
	return mapError(err)
}
func (s *Store) ConsumeAccessProfile(ctx context.Context, leaseID, token string, now time.Time) (string, error) {
	var profile string
	err := s.pool.QueryRow(ctx, `UPDATE access_profiles SET consumed_at=$3 WHERE token_hash=$1 AND lease_id=$2 AND consumed_at IS NULL AND expires_at>$3 RETURNING profile`, profileHash(token), leaseID, now).Scan(&profile)
	if err != nil {
		return "", mapError(err)
	}
	return profile, nil
}

var _ core.AccessProfileStore = (*Store)(nil)
