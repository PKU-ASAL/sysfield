package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

func verifyCommittedPreparation(ctx context.Context, tx pgx.Tx, p competition.Preparation, c competition.Competition) error {
	var state competition.PreparationState
	var version int64
	if err := tx.QueryRow(ctx, `SELECT state,version FROM preparations WHERE id=$1 AND competition_id=$2`, p.ID, c.ID).Scan(&state, &version); err != nil {
		return mapError(err)
	}
	if state != p.State || version != p.Version {
		return sandbox.ErrConflict
	}
	var count int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM assignments WHERE competition_id=$1 AND preparation_id=$2`, c.ID, p.ID).Scan(&count); err != nil {
		return mapError(err)
	}
	if count != p.ExpectedItems {
		return sandbox.ErrConflict
	}
	var canaries int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM canary_assignments ca JOIN assignments a ON a.id=ca.assignment_id WHERE a.competition_id=$1 AND a.preparation_id=$2`, c.ID, p.ID).Scan(&canaries); err != nil {
		return mapError(err)
	}
	if canaries != p.ExpectedItems {
		return sandbox.ErrConflict
	}
	rows, err := tx.Query(ctx, `SELECT pi.team_id,pi.challenge_id,pi.sandbox_id,pi.sandbox_generation,a.team_id,a.challenge_id,a.sandbox_id,a.sandbox_generation FROM preparation_items pi LEFT JOIN assignments a ON a.preparation_id=pi.preparation_id AND a.team_id=pi.team_id AND a.challenge_id=pi.challenge_id WHERE pi.preparation_id=$1`, p.ID)
	if err != nil {
		return mapError(err)
	}
	defer rows.Close()
	seen := 0
	for rows.Next() {
		var expectedTeam, expectedChallenge, expectedSandbox, actualTeam, actualChallenge, actualSandbox string
		var expectedGeneration, actualGeneration int64
		if err := rows.Scan(&expectedTeam, &expectedChallenge, &expectedSandbox, &expectedGeneration, &actualTeam, &actualChallenge, &actualSandbox, &actualGeneration); err != nil {
			return mapError(err)
		}
		if expectedTeam != actualTeam || expectedChallenge != actualChallenge || expectedSandbox != actualSandbox || expectedGeneration != actualGeneration {
			return sandbox.ErrConflict
		}
		seen++
	}
	if err := rows.Err(); err != nil {
		return mapError(err)
	}
	if seen != p.ExpectedItems {
		return sandbox.ErrConflict
	}
	return nil
}
