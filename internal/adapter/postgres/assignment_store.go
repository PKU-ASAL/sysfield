package postgres

import (
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"strings"
	"time"

	"github.com/pku-asal/cyberfield/internal/app/query"
	"github.com/pku-asal/cyberfield/internal/app/reconcile"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// loadActiveQuery is deliberately not filtered by outcome. Per
// AssignmentStore.LoadActive's doc in internal/app/reconcile/ports.go,
// "从状态重新推导，不从队列" means this port hands back everything relevant
// and lets campaign.Decide sort out what, if anything, to do — including
// terminal assignments in an archived campaign, which still need one more
// pass through Decide to trigger cleanup. Runtime convergence starts only
// after the explicit committed -> open transition. A committed campaign is
// configuration only and must not allocate Sysbox resources.
const loadActiveQuery = `
	SELECT a.id, a.campaign_id, a.team_id, a.revision_id, a.sysbox_revision,
	       a.canary_variable, a.topology_name, a.inputs_digest,
	       a.ready_deadline_at, a.outcome, a.failure_class,
	       a.failure_message, a.generation, a.version, a.active, c.state,
	       COALESCE(ac.state = 'complete', FALSE), ac.assignment_id IS NOT NULL, a.suspend_pending, a.intent_revision, a.suspend_revision,
 ARRAY(SELECT s.team_id FROM matches m JOIN match_seats s ON s.match_id=m.id WHERE m.assignment_id=a.id AND m.finalized ORDER BY s.team_id)
	FROM assignments a
	JOIN campaigns c ON c.id = a.campaign_id
	LEFT JOIN assignment_cleanup ac ON ac.assignment_id = a.id
	WHERE c.state IN ('open', 'archived')
	ORDER BY a.id
`

func (s *AssignmentRepository) LoadActive(ctx context.Context) ([]reconcile.AssignmentRecord, error) {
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

// LoadCandidate performs a single indexed read after resource-scope admission.
func (s *AssignmentRepository) LoadCandidate(ctx context.Context, id string) (reconcile.AssignmentRecord, bool, error) {
	query := strings.Replace(loadActiveQuery, "ORDER BY a.id", "AND a.id=$1", 1)
	record, err := scanAssignmentRecord(s.pool.QueryRow(ctx, query, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return reconcile.AssignmentRecord{}, false, nil
	}
	if err != nil {
		return reconcile.AssignmentRecord{}, false, err
	}
	record.RebuildBudget = s.rebuildBudget
	return record, true, nil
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
		canaryRaw             string
		cleanupComplete       bool
		cleanupTracked        bool
		suspendPending        bool
		participants          []string
	)

	if err := row.Scan(
		&a.ID, &a.CampaignID, &a.TeamID, &a.ScenarioRevisionID, &a.SysboxRevision,
		&canaryRaw, &a.TopologyName, &a.InputsDigest, &a.ReadyDeadlineAt,
		&outcome, &failureClass, &failureMessage, &a.Generation, &version, &a.Active, &state, &cleanupComplete, &cleanupTracked, &suspendPending, &a.IntentRevision, &a.SuspendRevision, &participants,
	); err != nil {
		return reconcile.AssignmentRecord{}, err
	}
	copy(a.ParticipantTeams[:], participants)
	a.CanaryFlags = decodeFlags(canaryRaw)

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
		Assignment:      a,
		CampaignState:   campaign.State(state),
		Version:         version,
		CleanupComplete: cleanupComplete,
		CleanupTracked:  cleanupTracked,
		SuspendPending:  suspendPending,
	}, nil
}

// CommitReady writes the terminal ready outcome. Terminal outcomes are
// written once and never changed (docs/architecture.md 第二节 D1): the
// "outcome IS NULL" guard is a second line of defense alongside the version
// CAS, so even a caller that (incorrectly) reused a stale version number
// cannot flip an already-ready or already-failed assignment.
func (s *AssignmentRepository) CommitReady(ctx context.Context, assignmentID string, expectedVersion int64, event reconcile.Event) (bool, error) {
	if err := validateLifecycleEvent(assignmentID, event); err != nil {
		return false, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	if err := lockAssignmentLifecycle(ctx, tx, assignmentID); err != nil {
		return false, err
	}
	tag, err := tx.Exec(ctx, `
		UPDATE assignments AS a
		SET outcome = 'ready', version = a.version + 1
		FROM campaigns AS c
		WHERE a.id = $1 AND a.version = $2 AND a.outcome IS NULL AND a.active AND NOT a.suspend_pending
		  AND c.id = a.campaign_id AND c.state = 'open'
	`, assignmentID, expectedVersion)
	if err != nil {
		return false, fmt.Errorf("postgres: commit ready: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	if err := appendAssignmentEvent(ctx, tx, event); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// CommitFailed writes the terminal failed outcome with its class and
// message. See CommitReady's doc for why the update also guards on
// outcome IS NULL.
func (s *AssignmentRepository) CommitFailed(ctx context.Context, assignmentID string, expectedVersion int64, class campaign.FailureClass, message string, event reconcile.Event) (bool, error) {
	if err := validateLifecycleEvent(assignmentID, event); err != nil {
		return false, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	if err := lockAssignmentLifecycle(ctx, tx, assignmentID); err != nil {
		return false, err
	}
	tag, err := tx.Exec(ctx, `
		UPDATE assignments AS a
		SET outcome = 'failed', failure_class = $3, failure_message = $4, version = a.version + 1
		FROM campaigns AS c
		WHERE a.id = $1 AND a.version = $2 AND a.outcome IS NULL AND a.active AND NOT a.suspend_pending
		  AND c.id = a.campaign_id AND c.state = 'open'
	`, assignmentID, expectedVersion, string(class), message)
	if err != nil {
		return false, fmt.Errorf("postgres: commit failed: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	if err := appendAssignmentEvent(ctx, tx, event); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// CommitAbandoned writes the archive-only failure and releases any allocation
// left by a generation that never produced a topology. The state predicate
// keeps this cleanup operation from being reused for an active assignment.
func (s *AssignmentRepository) CommitAbandoned(ctx context.Context, assignmentID string, expectedVersion int64, class campaign.FailureClass, message string, event reconcile.Event) (bool, error) {
	if err := validateLifecycleEvent(assignmentID, event); err != nil {
		return false, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("postgres: begin abandoned commit: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // rollback after commit is a documented no-op

	if err := lockSubnetAllocations(ctx, tx); err != nil {
		return false, err
	}
	if err := lockAssignmentLifecycle(ctx, tx, assignmentID); err != nil {
		return false, err
	}
	tag, err := tx.Exec(ctx, `
		UPDATE assignments AS a
		SET outcome = 'failed', failure_class = $3, failure_message = $4,
		    version = a.version + 1
		FROM campaigns AS c
		WHERE a.id = $1 AND a.version = $2 AND a.outcome IS NULL
		  AND c.id = a.campaign_id AND c.state = 'archived'
	`, assignmentID, expectedVersion, string(class), message)
	if err != nil {
		return false, fmt.Errorf("postgres: commit abandoned: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE assignment_subnets
		SET released_at = now()
		WHERE assignment_id = $1 AND released_at IS NULL
	`, assignmentID); err != nil {
		return false, fmt.Errorf("postgres: release abandoned assignment subnets: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO assignment_cleanup (assignment_id, state, completed_at)
		VALUES ($1, 'complete', now())
		ON CONFLICT (assignment_id) DO UPDATE SET state = 'complete', completed_at = now()
	`, assignmentID); err != nil {
		return false, fmt.Errorf("postgres: mark abandoned cleanup: %w", err)
	}
	if err := appendAssignmentEvent(ctx, tx, event); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("postgres: commit abandoned: %w", err)
	}
	return true, nil
}

// CommitRebuild advances the assignment to nextGeneration and reserves a fresh
// subnet in the same transaction. Earlier generations deliberately retain
// their allocations: a reset or a slow Docker teardown must never allow two
// deterministic topology names to request the same CIDR.
func (s *AssignmentRepository) CommitRebuild(ctx context.Context, assignmentID string, expectedVersion int64, nextGeneration int, event reconcile.Event) (bool, error) {
	if err := validateLifecycleEvent(assignmentID, event); err != nil {
		return false, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("postgres: begin rebuild: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // rollback after commit is a documented no-op

	if err := lockSubnetAllocations(ctx, tx); err != nil {
		return false, err
	}
	if err := lockAssignmentLifecycle(ctx, tx, assignmentID); err != nil {
		return false, err
	}
	tag, err := tx.Exec(ctx, `
		UPDATE assignments AS a
		SET generation = $3, intent_revision = a.intent_revision + 1, version = a.version + 1
		FROM campaigns AS c
		WHERE a.id = $1 AND a.version = $2 AND a.generation=$3-1 AND a.outcome IS NULL AND a.active AND NOT a.suspend_pending
		  AND c.id = a.campaign_id AND c.state = 'open'
	`, assignmentID, expectedVersion, nextGeneration)
	if err != nil {
		return false, fmt.Errorf("postgres: commit rebuild: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	if err := s.rotateFlagInstances(ctx, tx, assignmentID, nextGeneration); err != nil {
		return false, err
	}
	if _, err := claimSubnet(ctx, tx, assignmentID, nextGeneration); err != nil {
		return false, err
	}
	// The cleanup intent and generation transition commit together. A crash after
	// this commit cannot strand a superseded topology outside the recovery scan.
	var campaignID, teamID, revisionID string
	var intentRevision int64
	if err := tx.QueryRow(ctx, `SELECT campaign_id,team_id,revision_id,intent_revision FROM assignments WHERE id=$1`, assignmentID).Scan(&campaignID, &teamID, &revisionID, &intentRevision); err != nil {
		return false, err
	}
	topology, err := campaign.DeriveTopologyName(campaignID, teamID, revisionID, nextGeneration-1)
	if err != nil {
		return false, err
	}
	key := reconcile.RuntimeOperationKey(assignmentID, nextGeneration-1, reconcile.RuntimeIntentRebuild, intentRevision)
	// A verified failed Apply already owns the topology; recovery hands that
	// operation to cleanup after observing this newer business intent.
	if _, err := tx.Exec(ctx, `INSERT INTO assignment_runtime_operations(assignment_id,generation,intent,topology,operation_key,intent_revision)
      SELECT $1,$2,'rebuild',$3,$4,$5 WHERE NOT EXISTS (
       SELECT 1 FROM assignment_runtime_operations WHERE topology=$3 AND status NOT IN ('succeeded','handed_off'))`,
		assignmentID, nextGeneration-1, topology, key, intentRevision); err != nil {
		return false, err
	}
	if err := appendAssignmentEvent(ctx, tx, event); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("postgres: commit rebuild: %w", err)
	}
	return true, nil
}

// CommitReset advances a manually reset assignment while clearing its prior
// terminal projection. It intentionally keeps every older subnet allocation
// because those topologies remain available to operators for forensics until
// archive. The supplied fresh deadline never shortens an already-later one and
// never extends past the campaign window. An archived or already-destroyed
// assignment cannot be revived.
func (s *AssignmentRepository) CommitReset(ctx context.Context, assignmentID string, expectedVersion int64, nextGeneration int, readyDeadlineAt time.Time) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("postgres: begin reset: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // rollback after commit is a documented no-op

	if err := lockSubnetAllocations(ctx, tx); err != nil {
		return false, err
	}
	if err := lockAssignmentLifecycle(ctx, tx, assignmentID); err != nil {
		return false, err
	}
	tag, err := tx.Exec(ctx, `
		UPDATE assignments AS a
		SET generation = $3, intent_revision = a.intent_revision + 1, outcome = NULL, failure_class = NULL,
		    failure_message = NULL,
		    ready_deadline_at = LEAST(c.window_close_at, GREATEST(a.ready_deadline_at, $4)),
		    version = a.version + 1
		FROM campaigns AS c
		WHERE a.id = $1 AND a.version = $2 AND a.generation=$3-1 AND c.id = a.campaign_id
		  AND c.state NOT IN ('archived', 'discarded')
		  AND a.outcome IS DISTINCT FROM 'destroyed'
	`, assignmentID, expectedVersion, nextGeneration, readyDeadlineAt)
	if err != nil {
		return false, fmt.Errorf("postgres: commit reset: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	if err := s.rotateFlagInstances(ctx, tx, assignmentID, nextGeneration); err != nil {
		return false, err
	}
	if _, err := claimSubnet(ctx, tx, assignmentID, nextGeneration); err != nil {
		return false, err
	}
	event := reconcile.NewRebuildEvent(assignmentID, time.Now(), nextGeneration)
	event.Reason = "manual_reset"
	if err := appendAssignmentEvent(ctx, tx, event); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("postgres: commit reset: %w", err)
	}
	return true, nil
}

// CommitDestroyed writes the terminal destroyed outcome over ready/failed once
// an archived campaign's topology has been released. Unlike CommitReady and
// CommitFailed it does NOT guard on outcome IS NULL — destroyed deliberately
// overwrites an earlier terminal outcome (archiving outranks convergence) —
// and relies on the version CAS alone for idempotence under concurrent loops.
func (s *AssignmentRepository) CommitDestroyed(ctx context.Context, assignmentID string, expectedVersion int64, event reconcile.Event) (bool, error) {
	if err := validateLifecycleEvent(assignmentID, event); err != nil {
		return false, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("postgres: begin destroy commit: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // rollback after commit is a documented no-op

	if err := lockSubnetAllocations(ctx, tx); err != nil {
		return false, err
	}
	if err := lockAssignmentLifecycle(ctx, tx, assignmentID); err != nil {
		return false, err
	}
	tag, err := tx.Exec(ctx, `
		UPDATE assignments
		SET outcome = 'destroyed', version = version + 1
		WHERE id = $1 AND version = $2
	`, assignmentID, expectedVersion)
	if err != nil {
		return false, fmt.Errorf("postgres: commit destroyed: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE assignment_subnets
		SET released_at = now()
		WHERE assignment_id = $1 AND released_at IS NULL
	`, assignmentID); err != nil {
		return false, fmt.Errorf("postgres: release assignment subnets: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO assignment_cleanup (assignment_id, state, completed_at)
		VALUES ($1, 'complete', now())
		ON CONFLICT (assignment_id) DO UPDATE SET state = 'complete', completed_at = now()
	`, assignmentID); err != nil {
		return false, fmt.Errorf("postgres: mark destroyed cleanup: %w", err)
	}
	if err := appendAssignmentEvent(ctx, tx, event); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("postgres: commit destroyed: %w", err)
	}
	return true, nil
}

// GetAssignment reads one assignment and its optimistic version by id, for the
// reset use case. It returns campaign.ErrNotFound when no such row exists.
func (s *AssignmentRepository) AssignmentForReset(ctx context.Context, id string) (campaign.Assignment, int64, error) {
	row, err := s.GetAssignment(ctx, id)
	if errors.Is(err, query.ErrNotFound) {
		return campaign.Assignment{}, 0, campaign.ErrNotFound
	}
	return row.Assignment, row.Version, err
}
