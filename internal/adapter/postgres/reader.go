package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/canary"
)

// ErrNotFound reports that a read looked for a row that does not exist. The
// HTTP adapter maps it to 404; the reconcile store never needs it because
// LoadActive works over a set, not a keyed lookup.
var ErrNotFound = errors.New("postgres: not found")

// Reader is the HTTP read path's view of the database, kept deliberately
// separate from Store. Store implements the reconcile ports
// (AssignmentStore/EventAppender) and is shaped for the convergence loop:
// LoadActive hands back everything relevant and lets campaign.Decide sort out
// what to do. The HTTP API asks different questions — "list one campaign's
// assignments", "show one assignment's timeline", "which assignment owns this
// value" — and answering them over the same pool is a different concern, not
// a different database.
type Reader struct {
	pool *pgxpool.Pool
}

// NewReader builds a Reader over an already-connected pool.
func NewReader(pool *pgxpool.Pool) *Reader {
	return &Reader{pool: pool}
}

// AssignmentRow is one assignment as the read path sees it. TopologyName is
// deliberately not populated: the stored column is a reconciliation artifact
// the convergence loop itself ignores in favor of campaign.DeriveTopologyName,
// and the HTTP layer re-derives the name the same way so its phase projection
// matches the topology the loop actually created.
type AssignmentRow struct {
	Assignment campaign.Assignment
	Version    int64
}

// EventRow is one assignment_events row read back for the timeline. Conditions
// is never nil here: the ledger stores SQL NULL for "no snapshot was taken"
// (a ready event) and the API contract exposes an array, so the reader
// normalizes NULL to an empty slice. Observed already records the
// nil-vs-snapshot distinction the ledger cares about.
type EventRow struct {
	OccurredAt time.Time
	Actor      string
	FromPhase  string
	ToPhase    string
	Reason     string
	Message    string
	Observed   bool
	Conditions []campaign.Condition
}

// ObservationRow is one observations row read back for the observations
// endpoint. It carries only bounded metadata and an external reference — never
// the raw sensor events themselves, which live in the external observability
// system (see docs/design/observability-sensor.md).
type ObservationRow struct {
	Source      string
	ExternalRef string
	OccurredAt  time.Time
	Metadata    map[string]any
}

// readAssignmentColumns is the column list both assignment read queries
// select. It omits topology_name, inputs_digest and ready_deadline_at on
// purpose: none of them feed the HTTP API, and topology_name in particular is
// a trap — reading it back and projecting phase from it would diverge from
// the name the loop derives.
const readAssignmentColumns = `
		id, campaign_id, team_id, revision_id,
		outcome, failure_class, failure_message, generation, version
`

// ListAssignments returns every assignment of one campaign, ordered by id.
// It does not filter by campaign state: the overview is a projection over
// whatever was committed, and hiding a draft campaign's rows would be a policy
// decision the store has no business making.
func (r *Reader) ListAssignments(ctx context.Context, campaignID string) ([]AssignmentRow, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+readAssignmentColumns+`
		FROM assignments
		WHERE campaign_id = $1
		ORDER BY id
	`, campaignID)
	if err != nil {
		return nil, fmt.Errorf("postgres: list assignments for campaign %s: %w", campaignID, err)
	}
	defer rows.Close()

	var out []AssignmentRow
	for rows.Next() {
		row, err := scanAssignmentRow(rows)
		if err != nil {
			return nil, fmt.Errorf("postgres: scan assignment: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: iterate assignments: %w", err)
	}
	return out, nil
}

// GetAssignment returns one assignment by id, or ErrNotFound when no such row
// exists.
func (r *Reader) GetAssignment(ctx context.Context, assignmentID string) (AssignmentRow, error) {
	row, err := scanAssignmentRow(r.pool.QueryRow(ctx, `
		SELECT `+readAssignmentColumns+`
		FROM assignments
		WHERE id = $1
	`, assignmentID))
	if errors.Is(err, pgx.ErrNoRows) {
		return AssignmentRow{}, ErrNotFound
	}
	if err != nil {
		return AssignmentRow{}, fmt.Errorf("postgres: get assignment %s: %w", assignmentID, err)
	}
	return row, nil
}

func scanAssignmentRow(row rowScanner) (AssignmentRow, error) {
	var (
		a                     campaign.Assignment
		version               int64
		outcome, failureClass *string
		failureMessage        *string
	)
	if err := row.Scan(
		&a.ID, &a.CampaignID, &a.TeamID, &a.ScenarioRevisionID,
		&outcome, &failureClass, &failureMessage, &a.Generation, &version,
	); err != nil {
		return AssignmentRow{}, err
	}

	if outcome != nil {
		o := campaign.Outcome(*outcome)
		a.Outcome = &o
	}
	if failureClass != nil {
		a.FailureClass = campaign.FailureClass(*failureClass)
	}
	if failureMessage != nil {
		a.FailureMessage = *failureMessage
	}

	return AssignmentRow{Assignment: a, Version: version}, nil
}

// ListEvents returns one assignment's event timeline in ascending time order,
// with the serial id as a tiebreaker so two events sharing a timestamp keep
// their insertion order.
func (r *Reader) ListEvents(ctx context.Context, assignmentID string) ([]EventRow, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT occurred_at, actor, from_phase, to_phase, reason, message, observed, conditions
		FROM assignment_events
		WHERE assignment_id = $1
		ORDER BY occurred_at ASC, id ASC
	`, assignmentID)
	if err != nil {
		return nil, fmt.Errorf("postgres: list events for assignment %s: %w", assignmentID, err)
	}
	defer rows.Close()

	var out []EventRow
	for rows.Next() {
		var (
			event      EventRow
			conditions []byte
		)
		if err := rows.Scan(
			&event.OccurredAt, &event.Actor, &event.FromPhase, &event.ToPhase,
			&event.Reason, &event.Message, &event.Observed, &conditions,
		); err != nil {
			return nil, fmt.Errorf("postgres: scan event: %w", err)
		}
		event.Conditions = decodeConditions(conditions)
		out = append(out, event)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: iterate events: %w", err)
	}
	return out, nil
}

// decodeConditions turns a jsonb column's bytes back into a condition slice.
// SQL NULL becomes an empty (non-nil) slice because the API contract exposes
// conditions as an array, never null; the nil-vs-snapshot distinction the
// ledger keeps is carried by EventRow.Observed, not by this slice.
func decodeConditions(raw []byte) []campaign.Condition {
	if raw == nil {
		return []campaign.Condition{}
	}
	var conditions []campaign.Condition
	if err := json.Unmarshal(raw, &conditions); err != nil {
		// A condition snapshot we wrote ourselves always unmarshals; this
		// branch only guards against a hand-edited row, in which case an
		// empty slice is more honest than crashing the whole timeline.
		return []campaign.Condition{}
	}
	if conditions == nil {
		return []campaign.Condition{}
	}
	return conditions
}

// ListObservations returns one assignment's observation references, ordered by
// occurrence. Each row is bounded metadata plus an external reference — raw
// sensor events stay in the external observability system, never here.
func (r *Reader) ListObservations(ctx context.Context, assignmentID string) ([]ObservationRow, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT source, external_ref, occurred_at, metadata
		FROM observations
		WHERE assignment_id = $1
		ORDER BY occurred_at
	`, assignmentID)
	if err != nil {
		return nil, fmt.Errorf("postgres: list observations %s: %w", assignmentID, err)
	}
	defer rows.Close()

	var out []ObservationRow
	for rows.Next() {
		var (
			o        ObservationRow
			metadata []byte
		)
		if err := rows.Scan(&o.Source, &o.ExternalRef, &o.OccurredAt, &metadata); err != nil {
			return nil, fmt.Errorf("postgres: scan observation: %w", err)
		}
		if err := json.Unmarshal(metadata, &o.Metadata); err != nil {
			return nil, fmt.Errorf("postgres: unmarshal observation metadata: %w", err)
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: iterate observations: %w", err)
	}
	return out, nil
}

// ListCanaryCandidates returns every (assignment_id, key, digest) triple in
// the canaries table, across all assignments. verify-flag must search the
// whole table rather than filter by assignment because a scoring platform
// submits a value without naming an assignment — answering which assignment
// and flag owns it is exactly the point. The order is deterministic so
// canary.Identify's first-match behavior is stable.
func (r *Reader) ListCanaryCandidates(ctx context.Context) ([]canary.Candidate, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT assignment_id, key, digest
		FROM canaries
		ORDER BY assignment_id, key
	`)
	if err != nil {
		return nil, fmt.Errorf("postgres: list canary candidates: %w", err)
	}
	defer rows.Close()

	var out []canary.Candidate
	for rows.Next() {
		var candidate canary.Candidate
		if err := rows.Scan(&candidate.AssignmentID, &candidate.FlagName, &candidate.Digest); err != nil {
			return nil, fmt.Errorf("postgres: scan canary candidate: %w", err)
		}
		out = append(out, candidate)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: iterate canary candidates: %w", err)
	}
	return out, nil
}
