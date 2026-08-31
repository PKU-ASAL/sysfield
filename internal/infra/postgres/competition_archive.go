package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

// ArchiveCompetitionWithMetadata atomically proves database cleanup and marks
// the bounded metadata that remains available for scoring and writeups.
func (s *Store) ArchiveCompetitionWithMetadata(ctx context.Context, competitionID string, expectedVersion int64, archivedAt time.Time) (competition.Competition, error) {
	if competitionID == "" || expectedVersion < 1 || archivedAt.IsZero() {
		return competition.Competition{}, competition.ErrInvalidCompetitionResource
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return competition.Competition{}, err
	}
	defer tx.Rollback(ctx)

	var c competition.Competition
	var frozen, opened, ended, retainedUntil *time.Time
	err = tx.QueryRow(ctx, `SELECT id,name,kind,state,version,created_at,updated_at,frozen_at,opened_at,ended_at,retain_until FROM competitions WHERE id=$1 FOR UPDATE`, competitionID).
		Scan(&c.ID, &c.Name, &c.Kind, &c.State, &c.Version, &c.CreatedAt, &c.UpdatedAt, &frozen, &opened, &ended, &retainedUntil)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, sandbox.ErrNotFound
	}
	if err != nil {
		return c, mapError(err)
	}
	c.FrozenAt, c.OpenedAt, c.EndedAt, c.RetainUntil = frozen, opened, ended, retainedUntil
	archivedAt = archivedAt.UTC()
	if c.Version != expectedVersion || c.State != competition.CompetitionEnded {
		return c, sandbox.ErrConflict
	}
	if c.RetainUntil == nil || c.RetainUntil.Before(archivedAt) {
		return c, competition.ErrInvalidCompetitionResource
	}

	clean, err := competitionCleanupCompleteTx(ctx, tx, competitionID)
	if err != nil {
		return c, err
	}
	if !clean {
		return c, competition.ErrCompetitionNotReady
	}
	if err := c.Archive(true, archivedAt); err != nil {
		return c, err
	}
	tag, err := tx.Exec(ctx, `UPDATE competitions SET state=$1,version=$2,updated_at=$3 WHERE id=$4 AND version=$5 AND state='ended'`, c.State, c.Version, c.UpdatedAt, c.ID, expectedVersion)
	if err != nil {
		return c, mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return c, sandbox.ErrConflict
	}
	if _, err = tx.Exec(ctx, `UPDATE observation_sources SET archived_at=$2,retained_until=$3 WHERE competition_id=$1`, c.ID, archivedAt, c.RetainUntil); err != nil {
		return c, mapError(err)
	}
	if _, err = tx.Exec(ctx, `UPDATE canary_assignments ca SET archived_at=$2,retained_until=$3 FROM assignments a WHERE ca.assignment_id=a.id AND a.competition_id=$1`, c.ID, archivedAt, c.RetainUntil); err != nil {
		return c, mapError(err)
	}
	if _, err = tx.Exec(ctx, `UPDATE submissions s SET archived_at=$2,retained_until=$3 FROM assignments a WHERE s.assignment_id=a.id AND a.competition_id=$1`, c.ID, archivedAt, c.RetainUntil); err != nil {
		return c, mapError(err)
	}
	if metadata, ok := competition.AuditMetadataFromContext(ctx); ok {
		if metadata.ActorType == "" || metadata.ActorID == "" || metadata.Action == "" || metadata.ResourceType == "" || metadata.ResourceID != c.ID {
			return c, sandbox.ErrConflict
		}
		if _, err = tx.Exec(ctx, `INSERT INTO audit_events(actor_type,actor_id,action,resource_type,resource_id,created_at) VALUES($1,$2,$3,$4,$5,$6)`, metadata.ActorType, metadata.ActorID, metadata.Action, metadata.ResourceType, metadata.ResourceID, archivedAt); err != nil {
			return c, mapError(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return competition.Competition{}, mapError(err)
	}
	return c, nil
}

func competitionCleanupCompleteTx(ctx context.Context, tx pgx.Tx, competitionID string) (bool, error) {
	var clean bool
	err := tx.QueryRow(ctx, `
		WITH owned AS (
			SELECT a.sandbox_id, COALESCE(a.sandbox_generation, 0) AS generation
			FROM assignments a WHERE a.competition_id=$1
			UNION
			SELECT pa.sandbox_id, pa.sandbox_generation
			FROM preparation_attempts pa
			JOIN preparation_items pi ON pi.id=pa.preparation_item_id
			JOIN preparations p ON p.id=pi.preparation_id
			WHERE p.competition_id=$1
		)
		SELECT EXISTS (SELECT 1 FROM owned)
			AND NOT EXISTS (
				SELECT 1 FROM owned o LEFT JOIN sandboxes s ON s.id=o.sandbox_id
				WHERE s.id IS NULL OR s.generation <= o.generation OR s.state <> $2
			)
			AND NOT EXISTS (
				SELECT 1 FROM owned o LEFT JOIN network_leases n ON n.sandbox_id=o.sandbox_id AND n.generation=o.generation
				WHERE n.sandbox_id IS NULL OR n.state NOT IN ('cooling','reusable')
			)
			AND NOT EXISTS (
				SELECT 1 FROM owned o JOIN access_leases l ON l.sandbox_id=o.sandbox_id AND l.sandbox_generation=o.generation
				WHERE l.state <> 'revoked'
			)
			AND NOT EXISTS (
				SELECT 1 FROM owned o JOIN access_profiles ap ON ap.lease_id IN (SELECT l.id FROM access_leases l WHERE l.sandbox_id=o.sandbox_id AND l.sandbox_generation=o.generation)
			)
			AND NOT EXISTS (
				SELECT 1 FROM owned o JOIN access_profile_cleanups ap ON ap.lease_id IN (SELECT l.id FROM access_leases l WHERE l.sandbox_id=o.sandbox_id AND l.sandbox_generation=o.generation)
			)
			AND NOT EXISTS (
				SELECT 1 FROM generated_value_instances v JOIN owned o ON o.sandbox_id=v.sandbox_id AND o.generation=v.generation
				WHERE v.state <> 'retired'
			)`, competitionID, sandbox.SandboxDestroyed).Scan(&clean)
	if err != nil {
		return false, mapError(err)
	}
	return clean, nil
}
