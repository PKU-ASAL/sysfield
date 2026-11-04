package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5/pgconn"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
)

// Append inserts one row into assignment_events. Nothing here ever updates a
// row — this is the only write path this package exposes against that
// table, which is what makes the ledger append-only in practice, not just in
// the schema's shape.
func (s *AssignmentRepository) Append(ctx context.Context, event reconcile.Event) error {
	return appendAssignmentEvent(ctx, s.pool, event)
}

type eventWriter interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func appendAssignmentEvent(ctx context.Context, writer eventWriter, event reconcile.Event) error {
	conditionsJSON, err := encodeConditions(event)
	if err != nil {
		return err
	}

	_, err = writer.Exec(ctx, `
		INSERT INTO assignment_events
			(assignment_id, occurred_at, actor, from_phase, to_phase, reason, message, observed, conditions)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb)
	`,
		event.AssignmentID, event.OccurredAt, event.Actor, event.FromPhase, event.ToPhase,
		event.Reason, event.Message, event.Observed, conditionsJSON,
	)
	if err != nil {
		return fmt.Errorf("postgres: append event: %w", err)
	}
	return nil
}

// encodeConditions marshals event.Conditions to a JSON text value, or
// returns nil for a genuinely absent slice so the column stores SQL NULL
// rather than the JSON literal "null". The distinction matters:
// event.go's Event.Observed already carries "was anything observed at
// all", and Conditions being nil vs. an explicitly empty, marshaled slice
// is preserved faithfully through this round trip rather than collapsed
// into one case. Passing a *string (not a bare []byte) as the pgx
// parameter keeps the encoding unambiguous regardless of how pgx would
// otherwise guess a []byte's wire type.
func encodeConditions(event reconcile.Event) (*string, error) {
	if event.Conditions == nil {
		return nil, nil
	}
	raw, err := json.Marshal(event.Conditions)
	if err != nil {
		return nil, fmt.Errorf("postgres: marshal event conditions: %w", err)
	}
	text := string(raw)
	return &text, nil
}

// A lifecycle commit cannot persist an unrelated or empty ledger entry.
func validateLifecycleEvent(id string, event reconcile.Event) error {
	if event.AssignmentID != id || event.OccurredAt.IsZero() || event.Actor == "" || event.ToPhase == "" || event.Reason == "" {
		return fmt.Errorf("postgres: lifecycle event is missing or does not match assignment %s", id)
	}
	return nil
}
