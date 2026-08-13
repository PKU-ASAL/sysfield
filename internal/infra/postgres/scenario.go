package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/core"
)

func (s *Store) SaveRevision(ctx context.Context, revision core.ScenarioRevision) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO scenario_revisions (id, scenario_id, provider, source, digest, content, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		revision.ID, revision.ScenarioID, revision.Provider, revision.Source, revision.Digest, revision.Content(), revision.CreatedAt.UTC())
	if err != nil {
		return fmt.Errorf("save scenario revision: %w", mapError(err))
	}
	return nil
}

func (s *Store) GetRevision(ctx context.Context, id string) (core.ScenarioRevision, error) {
	return scanRevision(s.pool.QueryRow(ctx, `
		SELECT id, scenario_id, provider, source, digest, content, created_at
		FROM scenario_revisions WHERE id = $1`, id))
}

func (s *Store) FindRevisionByDigest(ctx context.Context, scenarioID, digest string) (core.ScenarioRevision, error) {
	return scanRevision(s.pool.QueryRow(ctx, `
		SELECT id, scenario_id, provider, source, digest, content, created_at
		FROM scenario_revisions WHERE scenario_id = $1 AND digest = $2`, scenarioID, digest))
}

func scanRevision(row pgx.Row) (core.ScenarioRevision, error) {
	var snapshot core.ScenarioRevisionSnapshot
	if err := row.Scan(&snapshot.ID, &snapshot.ScenarioID, &snapshot.Provider, &snapshot.Source, &snapshot.Digest, &snapshot.Content, &snapshot.CreatedAt); err != nil {
		return core.ScenarioRevision{}, fmt.Errorf("scan scenario revision: %w", mapError(err))
	}
	snapshot.CreatedAt = snapshot.CreatedAt.UTC()
	revision, err := core.RehydrateScenarioRevision(snapshot)
	if err != nil {
		return core.ScenarioRevision{}, fmt.Errorf("rehydrate scenario revision: %w", err)
	}
	return revision, nil
}
