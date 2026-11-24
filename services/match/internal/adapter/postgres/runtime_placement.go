package postgres

import (
	"context"
	"errors"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/placement"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// RuntimePlacementStore keeps the worker each topology runs on.
type RuntimePlacementStore struct{ pool *pgxpool.Pool }

func NewRuntimePlacementStore(pool *pgxpool.Pool) *RuntimePlacementStore {
	return &RuntimePlacementStore{pool: pool}
}

// placementLock serialises decisions so two concurrent placements cannot both
// read the same load and pick the same last free slot.
const placementLock = "sysfield:runtime-placement"

// liveLoad counts, per worker, the topologies whose release the journal has
// not proven. A placed topology holds its slot from the moment it is placed,
// and gives it back only when its newest operation is a completed release:
// an unfinished or failed release still owns resources on that worker.
const liveLoad = `
SELECT p.worker, count(*)
FROM runtime_placements p
LEFT JOIN LATERAL (
    SELECT o.intent, o.status FROM assignment_runtime_operations o
    WHERE o.topology = p.topology
    ORDER BY o.intent_revision DESC, o.created_at DESC, o.id DESC LIMIT 1
) latest ON true
WHERE latest.intent IS NULL OR latest.intent = 'apply' OR latest.status <> 'succeeded'
GROUP BY p.worker`

// unsettled counts, per worker, the placed topologies whose newest operation is an Apply that the runtime has not
// accepted yet (still pending, or waiting for its inputs again). What a runtime says about its remaining capacity does
// not include them, so placement must not trust that statement while any is in flight. An Apply the runtime refuses
// stays pending and keeps counting: a worker that refused an environment has no room to lend anyway.
const unsettled = `
SELECT p.worker, count(*)
FROM runtime_placements p
JOIN LATERAL (
    SELECT o.intent, o.status FROM assignment_runtime_operations o
    WHERE o.topology = p.topology
    ORDER BY o.intent_revision DESC, o.created_at DESC, o.id DESC LIMIT 1
) latest ON true
WHERE latest.intent = 'apply' AND latest.status IN ('pending','resupply')
GROUP BY p.worker`

// Existing returns the worker a topology is already placed on.
func (s *RuntimePlacementStore) Existing(ctx context.Context, topology string) (string, bool, error) {
	worker, _, placed, err := s.Placement(ctx, topology)
	return worker, placed, err
}

// Place is PlaceState for a policy that needs only the load, the previous worker and the hint.
func (s *RuntimePlacementStore) Place(ctx context.Context, assignmentID, topology string, choose func(map[string]int, string, placement.Hint) (string, error)) (string, error) {
	return s.PlaceState(ctx, assignmentID, topology, func(state placement.State) (string, error) {
		return choose(state.Load, state.Previous, state.Hint)
	})
}

// PlaceState returns the worker already on record for topology, or records the one choose returns. choose
// receives, read under the placement lock, the live load per worker, the environments in flight per worker, the
// worker of this assignment's most recent earlier placement ("" when there is none) and the administrator's hint
// recorded with this topology's generation.
func (s *RuntimePlacementStore) PlaceState(ctx context.Context, assignmentID, topology string, choose func(placement.State) (string, error)) (string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, placementLock); err != nil {
		return "", err
	}
	var worker string
	err = tx.QueryRow(ctx, `SELECT worker FROM runtime_placements WHERE topology=$1`, topology).Scan(&worker)
	if err == nil {
		return worker, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	load, err := countPerWorker(ctx, tx, liveLoad)
	if err != nil {
		return "", err
	}
	inFlight, err := countPerWorker(ctx, tx, unsettled)
	if err != nil {
		return "", err
	}
	var previous string
	err = tx.QueryRow(ctx, `SELECT worker FROM runtime_placements WHERE assignment_id=$1 ORDER BY placed_at DESC, topology DESC LIMIT 1`, assignmentID).Scan(&previous)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	var hint placement.Hint
	err = tx.QueryRow(ctx, `SELECT COALESCE(placement_mode,''),COALESCE(placement_worker,'') FROM assignment_generations WHERE assignment_id=$1 AND topology=$2`, assignmentID, topology).Scan(&hint.Mode, &hint.Worker)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	worker, err = choose(placement.State{Load: load, Unsettled: inFlight, Previous: previous, Hint: hint})
	if err != nil {
		return "", err
	}
	if worker == "" {
		return "", errors.New("postgres: placement chose no worker")
	}
	if _, err = tx.Exec(ctx, `INSERT INTO runtime_placements(topology, assignment_id, worker) VALUES($1,$2,$3)`, topology, assignmentID, worker); err != nil {
		return "", fmt.Errorf("postgres: record placement of %s: %w", topology, err)
	}
	return worker, tx.Commit(ctx)
}

type countQuerier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func countPerWorker(ctx context.Context, q countQuerier, query string) (map[string]int, error) {
	out := map[string]int{}
	rows, err := q.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var count int
		if err = rows.Scan(&name, &count); err != nil {
			return nil, err
		}
		out[name] = count
	}
	return out, rows.Err()
}

// Placement reports the worker a topology was placed on and when, if it was.
func (s *RuntimePlacementStore) Placement(ctx context.Context, topology string) (string, time.Time, bool, error) {
	var worker string
	var placedAt time.Time
	err := s.pool.QueryRow(ctx, `SELECT worker, placed_at FROM runtime_placements WHERE topology=$1`, topology).Scan(&worker, &placedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", time.Time{}, false, nil
	}
	if err != nil {
		return "", time.Time{}, false, err
	}
	return worker, placedAt, true, nil
}
