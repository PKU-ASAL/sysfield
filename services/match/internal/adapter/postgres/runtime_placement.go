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

// Place returns the worker on record for topology, or records the one choose
// returns. choose receives the live load per worker and the worker of this
// assignment's most recent earlier placement ("" when there is none).
func (s *RuntimePlacementStore) Place(ctx context.Context, assignmentID, topology string, choose func(map[string]int, string, placement.Hint) (string, error)) (string, error) {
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
	load := map[string]int{}
	rows, err := tx.Query(ctx, liveLoad)
	if err != nil {
		return "", err
	}
	for rows.Next() {
		var name string
		var count int
		if err = rows.Scan(&name, &count); err != nil {
			rows.Close()
			return "", err
		}
		load[name] = count
	}
	if err = rows.Err(); err != nil {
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
	worker, err = choose(load, previous, hint)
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
