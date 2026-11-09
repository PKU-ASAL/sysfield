package postgres

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/provision"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PackageStore encrypts private WireGuard material before persistence.
type PackageStore struct {
	pool *pgxpool.Pool
	aead cipher.AEAD
}

func NewPackageStore(pool *pgxpool.Pool, key []byte) *PackageStore {
	// Persisted cryptographic domain: branding changes must not change existing values.
	derived := sha256.Sum256(append([]byte("cyberfield:package:v1:"), key...))
	block, _ := aes.NewCipher(derived[:])
	aead, _ := cipher.NewGCM(block)
	return &PackageStore{pool: pool, aead: aead}
}
func (s *PackageStore) ReadPackage(ctx context.Context, id string) (provision.Record, error) {
	var r provision.Record
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT assignment_version,expires_at,encrypted_payload FROM provisioned_packages WHERE assignment_id=$1`, id).Scan(&r.Version, &r.ExpiresAt, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, provision.ErrNotPrepared
	}
	if err != nil {
		return r, err
	}
	n := s.aead.NonceSize()
	if len(raw) < n {
		return r, errors.New("invalid encrypted package")
	}
	plain, err := s.aead.Open(nil, raw[:n], raw[n:], []byte(id))
	if err != nil {
		return r, err
	}
	err = json.Unmarshal(plain, &r.Payload)
	return r, err
}
func (s *PackageStore) SavePackage(ctx context.Context, id string, r provision.Record) error {
	raw, err := json.Marshal(r.Payload)
	if err != nil {
		return err
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return err
	}
	encrypted := s.aead.Seal(nonce, nonce, raw, []byte(id))
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = lockAssignmentLifecycle(ctx, tx, id); err != nil {
		return err
	}
	if err = requireRelease(ctx, tx, id); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO provisioned_packages(assignment_id,assignment_version,expires_at,encrypted_payload)
SELECT a.id,$2,$3,$4
FROM assignments AS a
JOIN campaigns AS c ON c.id = a.campaign_id
WHERE a.id=$1 AND a.version=$2 AND a.active AND a.outcome='ready' AND NOT a.suspend_pending AND c.state='open' AND c.window_close_at>clock_timestamp()
ON CONFLICT(assignment_id) DO UPDATE SET assignment_version=EXCLUDED.assignment_version,expires_at=EXCLUDED.expires_at,encrypted_payload=EXCLUDED.encrypted_payload`, id, r.Version, r.ExpiresAt, encrypted)
	if err == nil && tag.RowsAffected() == 0 {
		return provision.ErrNotPrepared
	}
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}
