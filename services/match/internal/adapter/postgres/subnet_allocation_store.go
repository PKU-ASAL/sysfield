package postgres

import (
	"context"
	"errors"
	"fmt"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"github.com/jackc/pgx/v5"
)

// subnetAllocationLock serializes selection of the first free Docker address
// slot across reconciler processes. The unique partial index remains the final
// database invariant; the advisory lock makes exhaustion deterministic rather
// than turning routine concurrent claims into retry loops.
const subnetAllocationLock int64 = 2026090806

// WithSubnetExclusions supplies the runtime host's occupied slots. Configure
// before serving; retained generations keep their original allocation.
func (s *AssignmentRepository) WithSubnetExclusions(source func(context.Context) ([]int, error)) *AssignmentRepository {
	s.subnetExclusions = source
	return s
}

// ReserveSubnet returns an existing active allocation for a generation or
// atomically claims the lowest free slot. A generation whose slot was released
// belongs to an archived topology and must never be recreated under the same
// deterministic topology name.
func (s *AssignmentRepository) ReserveSubnet(ctx context.Context, assignmentID string, generation int) (int, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("postgres: begin subnet allocation: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // rollback after commit is a documented no-op

	if err := lockSubnetAllocations(ctx, tx); err != nil {
		return 0, err
	}
	if err := lockAssignmentLifecycle(ctx, tx, assignmentID); err != nil {
		return 0, err
	}
	var allowed bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM assignments AS a
			JOIN campaigns AS c ON c.id = a.campaign_id
			WHERE a.id = $1 AND a.generation = $2 AND a.active
			  AND a.outcome IS NULL AND NOT a.suspend_pending AND c.window_close_at > now() AND c.state = 'open'
		)
	`, assignmentID, generation).Scan(&allowed); err != nil {
		return 0, fmt.Errorf("postgres: validate subnet lifecycle: %w", err)
	}
	if !allowed {
		return 0, fmt.Errorf("postgres: subnet reservation rejected for assignment %s generation %d", assignmentID, generation)
	}
	index, err := claimSubnet(ctx, tx, assignmentID, generation, s.subnetExclusions)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("postgres: commit subnet allocation: %w", err)
	}
	return index, nil
}

func lockSubnetAllocations(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, subnetAllocationLock); err != nil {
		return fmt.Errorf("postgres: lock subnet allocation: %w", err)
	}
	return nil
}

// claimSubnet runs inside a transaction holding subnetAllocationLock. It is
// shared by initial creates and generation transitions so a successful reset
// or rebuild cannot advance an assignment without reserving a CIDR for it.
func claimSubnet(ctx context.Context, tx pgx.Tx, assignmentID string, generation int, sources ...func(context.Context) ([]int, error)) (int, error) {
	if generation < 0 {
		return 0, fmt.Errorf("postgres: invalid subnet generation %d", generation)
	}

	var (
		index    int
		released bool
	)
	err := tx.QueryRow(ctx, `
		SELECT subnet_index, released_at IS NOT NULL
		FROM assignment_subnets
		WHERE assignment_id = $1 AND generation = $2
	`, assignmentID, generation).Scan(&index, &released)
	if err == nil {
		if released {
			return 0, fmt.Errorf("postgres: subnet for assignment %s generation %d was released", assignmentID, generation)
		}
		return index, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("postgres: read subnet allocation: %w", err)
	}
	excluded := []int{}
	if len(sources) > 0 && sources[0] != nil {
		indexes, err := sources[0](ctx)
		if err != nil {
			return 0, fmt.Errorf("postgres: inspect occupied subnets: %w", err)
		}
		excluded = append(excluded, indexes...)
	}

	err = tx.QueryRow(ctx, `
		SELECT candidate
		FROM generate_series(0, $1 - 1) AS candidate
		WHERE NOT EXISTS (
			SELECT 1
			FROM assignment_subnets
			WHERE subnet_index = candidate AND released_at IS NULL
		)
		AND NOT (candidate = ANY($2::integer[]))
		ORDER BY candidate
		LIMIT 1
	`, reconcile.SubnetIndexCapacity, excluded).Scan(&index)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("%w: all %d slots are retained or occupied", reconcile.ErrSubnetExhausted, reconcile.SubnetIndexCapacity)
	}
	if err != nil {
		return 0, fmt.Errorf("postgres: select free subnet allocation: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO assignment_subnets (assignment_id, generation, subnet_index)
		VALUES ($1, $2, $3)
	`, assignmentID, generation, index); err != nil {
		return 0, fmt.Errorf("postgres: insert subnet allocation: %w", err)
	}
	return index, nil
}

// ReadSubnet reads an already-retained generation without reserving or changing
// lifecycle state. Pending Apply replay may belong to a prior generation after
// reset or to an archived assignment, and must use its original network.
func (s *AssignmentRepository) ReadSubnet(ctx context.Context, assignmentID string, generation int) (int, error) {
	var index int
	err := s.pool.QueryRow(ctx, `SELECT subnet_index FROM assignment_subnets WHERE assignment_id=$1 AND generation=$2 AND released_at IS NULL`, assignmentID, generation).Scan(&index)
	if err != nil {
		return 0, fmt.Errorf("postgres: read retained subnet: %w", err)
	}
	return index, nil
}
