package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/observation"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"time"
)

func (s *Store) UpsertObservationSource(ctx context.Context, v observation.Source) error {
	if err := v.Validate(); err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var state competition.CompetitionState
	if err := tx.QueryRow(ctx, `SELECT state FROM competitions WHERE id=$1 FOR UPDATE`, v.CompetitionID).Scan(&state); err != nil {
		return mapError(err)
	}
	if state == competition.CompetitionArchived {
		return sandbox.ErrConflict
	}
	_, err = tx.Exec(ctx, `INSERT INTO observation_sources(id,competition_id,team_id,challenge_id,assignment_id,sandbox_id,generation,node_id,source_type,status,correlation_id,external_ref,failure_class,window_start,window_end,updated_at)
	VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
	ON CONFLICT (id) DO UPDATE SET status=EXCLUDED.status,external_ref=EXCLUDED.external_ref,failure_class=EXCLUDED.failure_class,window_start=EXCLUDED.window_start,window_end=EXCLUDED.window_end,updated_at=EXCLUDED.updated_at`,
		v.ID, v.CompetitionID, v.TeamID, v.ChallengeID, v.AssignmentID, v.SandboxID, v.Generation, v.NodeID, v.Type, v.Status, v.CorrelationID, v.ExternalRef, v.FailureClass, nullableObservationTime(v.WindowStart), nullableObservationTime(v.WindowEnd), v.UpdatedAt)
	if err != nil {
		return mapError(err)
	}
	return mapError(tx.Commit(ctx))
}

func (s *Store) GetObservationSource(ctx context.Context, id string) (observation.Source, error) {
	var v observation.Source
	err := s.pool.QueryRow(ctx, observationSelect+` WHERE id=$1`, id).Scan(&v.ID, &v.CompetitionID, &v.TeamID, &v.ChallengeID, &v.AssignmentID, &v.SandboxID, &v.Generation, &v.NodeID, &v.Type, &v.Status, &v.CorrelationID, &v.ExternalRef, &v.FailureClass, &v.WindowStart, &v.WindowEnd, &v.UpdatedAt, &v.ArchivedAt, &v.RetainedUntil)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, sandbox.ErrNotFound
	}
	return v, mapError(err)
}

func (s *Store) ListObservationSources(ctx context.Context, competitionID string) ([]observation.Source, error) {
	rows, err := s.pool.Query(ctx, observationSelect+` WHERE competition_id=$1 ORDER BY id`, competitionID)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	var out []observation.Source
	for rows.Next() {
		var v observation.Source
		if err := rows.Scan(&v.ID, &v.CompetitionID, &v.TeamID, &v.ChallengeID, &v.AssignmentID, &v.SandboxID, &v.Generation, &v.NodeID, &v.Type, &v.Status, &v.CorrelationID, &v.ExternalRef, &v.FailureClass, &v.WindowStart, &v.WindowEnd, &v.UpdatedAt, &v.ArchivedAt, &v.RetainedUntil); err != nil {
			return nil, mapError(err)
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

const observationSelect = `SELECT id,competition_id,team_id,challenge_id,assignment_id,sandbox_id,generation,node_id,source_type,status,correlation_id,external_ref,failure_class,COALESCE(window_start,'0001-01-01 00:00:00+00'),COALESCE(window_end,'0001-01-01 00:00:00+00'),updated_at,archived_at,retained_until FROM observation_sources`

var _ observation.Repository = (*Store)(nil)

func nullableObservationTime(value time.Time) *time.Time {
	if value.IsZero() {
		return nil
	}
	value = value.UTC()
	return &value
}
