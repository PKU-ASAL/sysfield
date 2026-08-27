package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

func (s *Store) SaveRevision(ctx context.Context, revision scenario.ScenarioRevision) error {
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
		return fmt.Errorf("save scenario revision: %w", mapCatalogError(err))
	}
	return nil
}

func (s *Store) GetRevision(ctx context.Context, id string) (scenario.ScenarioRevision, error) {
	return scanRevision(s.pool.QueryRow(ctx, `
		SELECT id, scenario_id, provider, source, digest, content, created_at, bundle_digest, bundle_ref, bundle_size, manifest_version
		FROM scenario_revisions WHERE id = $1`, id))
}

func (s *Store) FindRevisionByDigest(ctx context.Context, scenarioID, digest string) (scenario.ScenarioRevision, error) {
	return scanRevision(s.pool.QueryRow(ctx, `
		SELECT id, scenario_id, provider, source, digest, content, created_at, bundle_digest, bundle_ref, bundle_size, manifest_version
		FROM scenario_revisions WHERE scenario_id = $1 AND digest = $2`, scenarioID, digest))
}

// ListScenarios returns the latest revision for every published scenario,
// ordered by scenario id.
func (s *Store) ListScenarios(ctx context.Context) ([]scenario.ScenarioRevision, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT ON (scenario_id) id, scenario_id, provider, source, digest, content, created_at, bundle_digest, bundle_ref, bundle_size, manifest_version
		FROM scenario_revisions
		ORDER BY scenario_id, created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list scenarios: %w", err)
	}
	defer rows.Close()
	out := make([]scenario.ScenarioRevision, 0)
	for rows.Next() {
		var snapshot scenario.ScenarioRevisionSnapshot
		var bundleDigest, bundleRef sql.NullString
		var bundleSize sql.NullInt64
		var manifestVersion sql.NullInt32
		if err := rows.Scan(&snapshot.ID, &snapshot.ScenarioID, &snapshot.Provider, &snapshot.Source, &snapshot.Digest, &snapshot.Content, &snapshot.CreatedAt, &bundleDigest, &bundleRef, &bundleSize, &manifestVersion); err != nil {
			return nil, fmt.Errorf("scan scenario: %w", err)
		}
		if bundleDigest.Valid {
			snapshot.Bundle = &scenario.BundleDescriptor{Digest: bundleDigest.String, Ref: bundleRef.String, Size: bundleSize.Int64, ManifestVersion: int(manifestVersion.Int32)}
		}
		snapshot.CreatedAt = snapshot.CreatedAt.UTC()
		revision, err := scenario.RehydrateScenarioRevision(snapshot)
		if err != nil {
			return nil, fmt.Errorf("rehydrate scenario: %w", err)
		}
		out = append(out, revision)
	}
	return out, rows.Err()
}

func (s *Store) ListInfrastructureEvidenceCandidates(ctx context.Context) ([]scenario.ScenarioRevision, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT r.id,r.scenario_id,r.provider,r.source,r.digest,r.content,r.created_at,r.bundle_digest,r.bundle_ref,r.bundle_size,r.manifest_version
		FROM scenario_revisions r
		JOIN competition_challenges ch ON ch.revision_id=r.id
		JOIN competitions c ON c.id=ch.competition_id
		WHERE c.state IN ('frozen','preparing','ready','running') AND r.provider='sysbox'
		ORDER BY r.id`)
	if err != nil {
		return nil, fmt.Errorf("list infrastructure evidence candidates: %w", err)
	}
	defer rows.Close()
	var revisions []scenario.ScenarioRevision
	for rows.Next() {
		var snapshot scenario.ScenarioRevisionSnapshot
		var bundleDigest, bundleRef sql.NullString
		var bundleSize sql.NullInt64
		var manifestVersion sql.NullInt32
		if err := rows.Scan(&snapshot.ID, &snapshot.ScenarioID, &snapshot.Provider, &snapshot.Source, &snapshot.Digest, &snapshot.Content, &snapshot.CreatedAt, &bundleDigest, &bundleRef, &bundleSize, &manifestVersion); err != nil {
			return nil, fmt.Errorf("scan infrastructure evidence candidate: %w", err)
		}
		if bundleDigest.Valid {
			snapshot.Bundle = &scenario.BundleDescriptor{Digest: bundleDigest.String, Ref: bundleRef.String, Size: bundleSize.Int64, ManifestVersion: int(manifestVersion.Int32)}
		}
		revision, err := scenario.RehydrateScenarioRevision(snapshot)
		if err != nil {
			return nil, fmt.Errorf("rehydrate infrastructure evidence candidate: %w", err)
		}
		revisions = append(revisions, revision)
	}
	return revisions, rows.Err()
}

func scanRevision(row pgx.Row) (scenario.ScenarioRevision, error) {
	var snapshot scenario.ScenarioRevisionSnapshot
	var bundleDigest, bundleRef sql.NullString
	var bundleSize sql.NullInt64
	var manifestVersion sql.NullInt32
	if err := row.Scan(&snapshot.ID, &snapshot.ScenarioID, &snapshot.Provider, &snapshot.Source, &snapshot.Digest, &snapshot.Content, &snapshot.CreatedAt, &bundleDigest, &bundleRef, &bundleSize, &manifestVersion); err != nil {
		return scenario.ScenarioRevision{}, fmt.Errorf("scan scenario revision: %w", mapCatalogError(err))
	}
	if bundleDigest.Valid {
		snapshot.Bundle = &scenario.BundleDescriptor{Digest: bundleDigest.String, Ref: bundleRef.String, Size: bundleSize.Int64, ManifestVersion: int(manifestVersion.Int32)}
	}
	snapshot.CreatedAt = snapshot.CreatedAt.UTC()
	revision, err := scenario.RehydrateScenarioRevision(snapshot)
	if err != nil {
		return scenario.ScenarioRevision{}, fmt.Errorf("rehydrate scenario revision: %w", err)
	}
	return revision, nil
}

func mapCatalogError(err error) error {
	mapped := mapError(err)
	switch {
	case errors.Is(mapped, sandbox.ErrNotFound):
		return scenario.ErrNotFound
	case errors.Is(mapped, sandbox.ErrAlreadyExists):
		return scenario.ErrAlreadyExists
	default:
		return mapped
	}
}
