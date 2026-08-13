package postgres

import (
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/core"
)

func (s *Store) EnsureGeneratedValue(ctx context.Context, candidate core.GeneratedValueInstance) (core.GeneratedValueInstance, bool, error) {
	tag, err := s.pool.Exec(ctx, `INSERT INTO generated_value_instances(id,sandbox_id,generation,definition_key,purpose,secret_ref,digest,state,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(sandbox_id,generation,definition_key) DO NOTHING`, candidate.ID, candidate.SandboxID, candidate.Generation, candidate.DefinitionKey, candidate.Purpose, candidate.SecretRef, candidate.Digest, candidate.State, candidate.CreatedAt.UTC())
	if err != nil {
		return core.GeneratedValueInstance{}, false, mapError(err)
	}
	winner, err := s.getGeneratedValueByTuple(ctx, candidate.SandboxID, candidate.Generation, candidate.DefinitionKey)
	return winner, tag.RowsAffected() == 1, err
}
func (s *Store) getGeneratedValueByTuple(ctx context.Context, sandbox string, generation int64, key string) (core.GeneratedValueInstance, error) {
	var v core.GeneratedValueInstance
	err := s.pool.QueryRow(ctx, `SELECT id,sandbox_id,generation,definition_key,purpose,secret_ref,digest,state,created_at,COALESCE(retired_at,'0001-01-01'::timestamptz) FROM generated_value_instances WHERE sandbox_id=$1 AND generation=$2 AND definition_key=$3`, sandbox, generation, key).Scan(&v.ID, &v.SandboxID, &v.Generation, &v.DefinitionKey, &v.Purpose, &v.SecretRef, &v.Digest, &v.State, &v.CreatedAt, &v.RetiredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, core.ErrNotFound
	}
	return v, err
}
func (s *Store) RetireGeneratedValue(ctx context.Context, id string) (core.GeneratedValueInstance, error) {
	var v core.GeneratedValueInstance
	err := s.pool.QueryRow(ctx, `UPDATE generated_value_instances SET state='retired',retired_at=COALESCE(retired_at,now()) WHERE id=$1 RETURNING id,sandbox_id,generation,definition_key,purpose,secret_ref,digest,state,created_at,retired_at`, id).Scan(&v.ID, &v.SandboxID, &v.Generation, &v.DefinitionKey, &v.Purpose, &v.SecretRef, &v.Digest, &v.State, &v.CreatedAt, &v.RetiredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, core.ErrNotFound
	}
	if err != nil {
		return v, fmt.Errorf("retire generated value: %w", err)
	}
	return v, nil
}
