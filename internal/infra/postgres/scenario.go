package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/core"
)

func (s *Store) SaveRevision(ctx context.Context, revision core.ScenarioRevision) error {
	var bundleDigest, bundleRef any
	var bundleSize, manifestVersion any
	if revision.Bundle != nil {
		bundleDigest = revision.Bundle.Digest
		bundleRef = revision.Bundle.Ref
		bundleSize = revision.Bundle.Size
		manifestVersion = revision.Bundle.ManifestVersion
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO scenario_revisions (id, scenario_id, provider, source, digest, content, created_at, bundle_digest, bundle_ref, bundle_size, manifest_version)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		revision.ID, revision.ScenarioID, revision.Provider, revision.Source, revision.Digest, revision.Content(), revision.CreatedAt.UTC(), bundleDigest, bundleRef, bundleSize, manifestVersion)
	if err != nil {
		return fmt.Errorf("save scenario revision: %w", mapError(err))
	}
	return nil
}

func (s *Store) GetRevision(ctx context.Context, id string) (core.ScenarioRevision, error) {
	return scanRevision(s.pool.QueryRow(ctx, `
		SELECT id, scenario_id, provider, source, digest, content, created_at, bundle_digest, bundle_ref, bundle_size, manifest_version
		FROM scenario_revisions WHERE id = $1`, id))
}

func (s *Store) FindRevisionByDigest(ctx context.Context, scenarioID, digest string) (core.ScenarioRevision, error) {
	return scanRevision(s.pool.QueryRow(ctx, `
		SELECT id, scenario_id, provider, source, digest, content, created_at, bundle_digest, bundle_ref, bundle_size, manifest_version
		FROM scenario_revisions WHERE scenario_id = $1 AND digest = $2`, scenarioID, digest))
}

func scanRevision(row pgx.Row) (core.ScenarioRevision, error) {
	var snapshot core.ScenarioRevisionSnapshot
	var bundleDigest, bundleRef sql.NullString
	var bundleSize sql.NullInt64
	var manifestVersion sql.NullInt32
	if err := row.Scan(&snapshot.ID, &snapshot.ScenarioID, &snapshot.Provider, &snapshot.Source, &snapshot.Digest, &snapshot.Content, &snapshot.CreatedAt, &bundleDigest, &bundleRef, &bundleSize, &manifestVersion); err != nil {
		return core.ScenarioRevision{}, fmt.Errorf("scan scenario revision: %w", mapError(err))
	}
	if bundleDigest.Valid {
		snapshot.Bundle = &core.BundleDescriptor{Digest: bundleDigest.String, Ref: bundleRef.String, Size: bundleSize.Int64, ManifestVersion: int(manifestVersion.Int32)}
	}
	snapshot.CreatedAt = snapshot.CreatedAt.UTC()
	revision, err := core.RehydrateScenarioRevision(snapshot)
	if err != nil {
		return core.ScenarioRevision{}, fmt.Errorf("rehydrate scenario revision: %w", err)
	}
	return revision, nil
}
