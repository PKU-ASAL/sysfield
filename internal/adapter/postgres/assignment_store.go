package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/app/reconcile"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// loadActiveQuery is deliberately not filtered by outcome. Per
// AssignmentStore.LoadActive's doc in internal/app/reconcile/ports.go,
// "从状态重新推导，不从队列" means this port hands back everything relevant
// and lets campaign.Decide sort out what, if anything, to do — including
// terminal assignments in an archived campaign, which still need one more
// pass through Decide to trigger cleanup. The only filter here is on the
// campaign's own state: draft (not yet committed, nothing to converge) and
// discarded (never happened) are the two states LoadActive must never
// surface.
const loadActiveQuery = `
	SELECT a.id, a.campaign_id, a.team_id, a.revision_id, a.sysbox_revision,
	       a.canary_variable, a.topology_name, a.inputs_digest,
	       a.ready_deadline_at, a.outcome, a.failure_class,
	       a.failure_message, a.generation, a.version, c.state
	FROM assignments a
	JOIN campaigns c ON c.id = a.campaign_id
	WHERE c.state NOT IN ('draft', 'discarded')
	ORDER BY a.id
`

func (s *Store) LoadActive(ctx context.Context) ([]reconcile.AssignmentRecord, error) {
	rows, err := s.pool.Query(ctx, loadActiveQuery)
	if err != nil {
		return nil, fmt.Errorf("postgres: load active assignments: %w", err)
	}
	defer rows.Close()

	var records []reconcile.AssignmentRecord
	for rows.Next() {
		record, err := scanAssignmentRecord(rows)
		if err != nil {
			return nil, fmt.Errorf("postgres: scan assignment: %w", err)
		}
		record.RebuildBudget = s.rebuildBudget
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: iterate assignments: %w", err)
	}
	return records, nil
}

// rowScanner is the subset of pgx.Rows this package needs to scan one
// assignment; satisfied by both pgx.Rows (LoadActive) and pgx.Row
// (nothing here yet needs a single-row variant, but keeping the scan logic
// independent of which one called it avoids duplicating the outcome/
// failure_class/failure_message nullability handling).
type rowScanner interface {
	Scan(dest ...any) error
}

// scanAssignmentRecord reads one row of loadActiveQuery's column list.
// outcome and failure_class are nullable — an assignment reads as NULL in
// both until a Commit* method writes a terminal outcome exactly once — so
// they scan through *string before campaign.Assignment's typed fields are
// populated.
func scanAssignmentRecord(row rowScanner) (reconcile.AssignmentRecord, error) {
	var (
		a                     campaign.Assignment
		state                 string
		version               int64
		outcome, failureClass *string
		failureMessage        *string
	)

	if err := row.Scan(
		&a.ID, &a.CampaignID, &a.TeamID, &a.ScenarioRevisionID, &a.SysboxRevision,
		&a.CanaryVariable, &a.TopologyName, &a.InputsDigest, &a.ReadyDeadlineAt,
		&outcome, &failureClass, &failureMessage, &a.Generation, &version, &state,
	); err != nil {
		return reconcile.AssignmentRecord{}, err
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

	return reconcile.AssignmentRecord{
		Assignment:    a,
		CampaignState: campaign.State(state),
		Version:       version,
	}, nil
}

// CommitReady writes the terminal ready outcome. Terminal outcomes are
// written once and never changed (docs/architecture.md 第二节 D1): the
// "outcome IS NULL" guard is a second line of defense alongside the version
// CAS, so even a caller that (incorrectly) reused a stale version number
// cannot flip an already-ready or already-failed assignment.
func (s *Store) CommitReady(ctx context.Context, assignmentID string, expectedVersion int64) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE assignments
		SET outcome = 'ready', version = version + 1
		WHERE id = $1 AND version = $2 AND outcome IS NULL
	`, assignmentID, expectedVersion)
	if err != nil {
		return false, fmt.Errorf("postgres: commit ready: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// CommitFailed writes the terminal failed outcome with its class and
// message. See CommitReady's doc for why the update also guards on
// outcome IS NULL.
func (s *Store) CommitFailed(ctx context.Context, assignmentID string, expectedVersion int64, class campaign.FailureClass, message string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE assignments
		SET outcome = 'failed', failure_class = $3, failure_message = $4, version = version + 1
		WHERE id = $1 AND version = $2 AND outcome IS NULL
	`, assignmentID, expectedVersion, string(class), message)
	if err != nil {
		return false, fmt.Errorf("postgres: commit failed: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// CommitRebuild advances the assignment to nextGeneration. Unlike
// CommitReady/CommitFailed this never touches outcome — a rebuild only ever
// happens to a non-terminal assignment (campaign.Decide never returns
// ActionRebuild for one that already has an outcome) — so the version CAS
// alone is the whole guard.
func (s *Store) CommitRebuild(ctx context.Context, assignmentID string, expectedVersion int64, nextGeneration int) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE assignments
		SET generation = $3, version = version + 1
		WHERE id = $1 AND version = $2
	`, assignmentID, expectedVersion, nextGeneration)
	if err != nil {
		return false, fmt.Errorf("postgres: commit rebuild: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// CommitDestroyed writes the terminal destroyed outcome over ready/failed once
// an archived campaign's topology has been released. Unlike CommitReady and
// CommitFailed it does NOT guard on outcome IS NULL — destroyed deliberately
// overwrites an earlier terminal outcome (archiving outranks convergence) —
// and relies on the version CAS alone for idempotence under concurrent loops.
func (s *Store) CommitDestroyed(ctx context.Context, assignmentID string, expectedVersion int64) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE assignments
		SET outcome = 'destroyed', version = version + 1
		WHERE id = $1 AND version = $2
	`, assignmentID, expectedVersion)
	if err != nil {
		return false, fmt.Errorf("postgres: commit destroyed: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// GetAssignment reads one assignment and its optimistic version by id, for the
// reset use case. It returns campaign.ErrNotFound when no such row exists.
func (s *Store) GetAssignment(ctx context.Context, assignmentID string) (campaign.Assignment, int64, error) {
	row, err := scanAssignmentRow(s.pool.QueryRow(ctx, `
		SELECT `+readAssignmentColumns+`
		FROM assignments
		WHERE id = $1
	`, assignmentID))
	if errors.Is(err, pgx.ErrNoRows) {
		return campaign.Assignment{}, 0, campaign.ErrNotFound
	}
	if err != nil {
		return campaign.Assignment{}, 0, fmt.Errorf("postgres: get assignment %s: %w", assignmentID, err)
	}
	return row.Assignment, row.Version, nil
}
