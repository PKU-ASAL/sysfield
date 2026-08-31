package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

func lockPreparationAbortCommand(ctx context.Context, tx pgx.Tx, action, preparationID, idempotencyKey string) error {
	identity := fmt.Sprintf("%d:%s%d:%s%d:%s", len(action), action, len(preparationID), preparationID, len(idempotencyKey), idempotencyKey)
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, identity)
	return mapError(err)
}

func lockCompetitionForAbort(ctx context.Context, tx pgx.Tx, id string) (competition.Competition, error) {
	var c competition.Competition
	var frozen, opened, ended, retain *time.Time
	err := tx.QueryRow(ctx, `SELECT id,name,kind,state,version,created_at,updated_at,frozen_at,opened_at,ended_at,retain_until FROM competitions WHERE id=$1 FOR UPDATE`, id).
		Scan(&c.ID, &c.Name, &c.Kind, &c.State, &c.Version, &c.CreatedAt, &c.UpdatedAt, &frozen, &opened, &ended, &retain)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, sandbox.ErrNotFound
	}
	c.FrozenAt, c.OpenedAt, c.EndedAt, c.RetainUntil = frozen, opened, ended, retain
	return c, mapError(err)
}

func lockPreparationForAbort(ctx context.Context, tx pgx.Tx, competitionID, preparationID string) (competition.Preparation, error) {
	var p competition.Preparation
	err := tx.QueryRow(ctx, `SELECT id,competition_id,frozen_version,state,version,preflight_id,expected_items,created_at,updated_at FROM preparations WHERE id=$1 AND competition_id=$2 FOR UPDATE`, preparationID, competitionID).
		Scan(&p.ID, &p.CompetitionID, &p.FrozenVersion, &p.State, &p.Version, &p.PreflightID, &p.ExpectedItems, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, sandbox.ErrNotFound
	}
	return p, mapError(err)
}

func lockPreparationItemIDs(ctx context.Context, tx pgx.Tx, preparationID string) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT id FROM preparation_items WHERE preparation_id=$1 ORDER BY id FOR UPDATE`, preparationID)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, mapError(err)
		}
		ids = append(ids, id)
	}
	return ids, mapError(rows.Err())
}

func lockPreparationAttemptIDs(ctx context.Context, tx pgx.Tx, itemIDs []string) error {
	rows, err := tx.Query(ctx, `SELECT id FROM preparation_attempts WHERE preparation_item_id=ANY($1::text[]) ORDER BY id FOR UPDATE`, itemIDs)
	if err != nil {
		return mapError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return mapError(err)
		}
	}
	return mapError(rows.Err())
}

func lockPreparationCleanupTargetIDs(ctx context.Context, tx pgx.Tx, preparationID string) error {
	rows, err := tx.Query(ctx, `SELECT id FROM preparation_cleanup_targets WHERE preparation_id=$1 ORDER BY id FOR UPDATE`, preparationID)
	if err != nil {
		return mapError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return mapError(err)
		}
	}
	return mapError(rows.Err())
}

func snapshotPersistedPreparationAttempts(ctx context.Context, tx pgx.Tx, preparationID string, now time.Time) error {
	_, err := tx.Exec(ctx, `INSERT INTO preparation_cleanup_targets(
		id,preparation_id,preparation_item_id,attempt_id,sandbox_id,sandbox_generation,state,created_at,updated_at,completed_at)
		SELECT 'cleanup:'||pa.id,pi.preparation_id,pa.preparation_item_id,pa.id,pa.sandbox_id,pa.sandbox_generation,
		       'pending', pa.created_at,$2::timestamptz,NULL::timestamptz
		FROM preparation_attempts pa JOIN preparation_items pi ON pi.id=pa.preparation_item_id
		JOIN sandboxes s ON s.id=pa.sandbox_id
		LEFT JOIN network_leases nl ON nl.sandbox_id=pa.sandbox_id AND nl.generation=pa.sandbox_generation
		WHERE pi.preparation_id=$1 ON CONFLICT (attempt_id) DO NOTHING`, preparationID, now.UTC())
	return mapError(err)
}
