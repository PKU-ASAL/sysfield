package postgres

import (
	"context"
	"slices"

	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

// FreezeCompetition atomically fences membership changes and compares the
// Challenge snapshot that was externally verified before committing frozen
// state. addCompetitionMember takes the same row lock, so a concurrent add is
// either included in this comparison or observes the frozen state and fails.
func (s *Store) FreezeCompetition(ctx context.Context, c competition.Competition, expected int64, validated []competition.Challenge) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if c.State != competition.CompetitionFrozen || c.Version != expected+1 || len(validated) == 0 {
		return sandbox.ErrConflict
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var state competition.CompetitionState
	var version int64
	var name string
	if err := tx.QueryRow(ctx, `SELECT state,version,name FROM competitions WHERE id=$1 FOR UPDATE`, c.ID).Scan(&state, &version, &name); err != nil {
		return mapError(err)
	}
	if state != competition.CompetitionDraft || version != expected || name != c.Name {
		return sandbox.ErrConflict
	}
	rows, err := tx.Query(ctx, `SELECT challenge.id,challenge.name,membership.revision_id,membership.preparation_lane
		FROM challenges AS challenge
		JOIN competition_challenges AS membership ON membership.challenge_id=challenge.id
		WHERE membership.competition_id=$1 ORDER BY challenge.id`, c.ID)
	if err != nil {
		return mapError(err)
	}
	var current []competition.Challenge
	for rows.Next() {
		var challenge competition.Challenge
		if err := rows.Scan(&challenge.ID, &challenge.Name, &challenge.RevisionID, &challenge.PreparationLane); err != nil {
			rows.Close()
			return mapError(err)
		}
		current = append(current, challenge)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return mapError(err)
	}
	rows.Close()
	for i := range current {
		current[i].PreparationLane = current[i].PreparationLane.Normalize()
	}
	validatedCanonical := append([]competition.Challenge(nil), validated...)
	for i := range validatedCanonical {
		validatedCanonical[i].PreparationLane = validatedCanonical[i].PreparationLane.Normalize()
	}
	if !slices.Equal(current, validatedCanonical) {
		return sandbox.ErrConflict
	}
	tag, err := tx.Exec(ctx, `UPDATE competitions SET state=$1,version=$2,updated_at=$3,frozen_at=$4,opened_at=$5,ended_at=$6,retain_until=$7
		WHERE id=$8 AND state=$9 AND version=$10 AND name=$11`, c.State, c.Version, c.UpdatedAt, c.FrozenAt, c.OpenedAt, c.EndedAt, c.RetainUntil, c.ID, competition.CompetitionDraft, expected, c.Name)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return sandbox.ErrConflict
	}
	return tx.Commit(ctx)
}

var _ competition.CompetitionFreezer = (*Store)(nil)
