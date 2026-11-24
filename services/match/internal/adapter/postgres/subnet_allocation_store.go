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

// SubnetInventory reads the runtime hosts' occupied slots, reporting by name the hosts that did not answer.
type SubnetInventory interface {
	Read(ctx context.Context) (indexes []int, unreachable []string, err error)
}

// WithSubnetInventory supplies a per-worker inventory. Hosts that do not answer are tolerated only when the
// platform's own records say it can do without them (see NonExemptSources); it replaces WithSubnetExclusions.
func (s *AssignmentRepository) WithSubnetInventory(inventory SubnetInventory) *AssignmentRepository {
	s.subnetInventory = inventory
	return s
}

// nonExempt names, among the given workers, the ones whose inventory the allocator may not do without.
// A worker may be done without when it is retired, or when an administrator has acknowledged that one of its
// generations is stranded there and nothing has proved that generation released. Everything the platform holds on
// such a worker (assignment_subnets rows) still excludes its slots, so nothing is lent out twice.
const nonExempt = `
SELECT n FROM unnest($1::text[]) AS n
WHERE NOT EXISTS (SELECT 1 FROM workers w WHERE w.name = n AND w.state = 'retired')
  AND NOT EXISTS (SELECT 1 FROM assignment_generations g
                  WHERE g.residue_worker = n AND g.residue_acknowledged_at IS NOT NULL AND g.residue_resolved_at IS NULL)
ORDER BY n`

// NonExemptSources returns the workers in names that the allocator must not do without.
func (s *AssignmentRepository) NonExemptSources(ctx context.Context, names []string) ([]string, error) {
	return nonExemptSources(ctx, s.pool, names)
}

type subnetQuerier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func nonExemptSources(ctx context.Context, q subnetQuerier, names []string) ([]string, error) {
	if len(names) == 0 {
		return nil, nil
	}
	rows, err := q.Query(ctx, nonExempt, names)
	if err != nil {
		return nil, fmt.Errorf("postgres: read subnet source exemptions: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// exclusionSource is what claimSubnet reads the occupied slots from: the per-worker inventory when there is one,
// judged inside the allocation transaction, otherwise the all-or-nothing source.
func (s *AssignmentRepository) exclusionSource(tx pgx.Tx) func(context.Context) ([]int, error) {
	if s.subnetInventory == nil {
		return s.subnetExclusions
	}
	return func(ctx context.Context) ([]int, error) {
		indexes, unreachable, err := s.subnetInventory.Read(ctx)
		if err != nil {
			return nil, err
		}
		blocking, err := nonExemptSources(ctx, tx, unreachable)
		if err != nil {
			return nil, err
		}
		if len(blocking) > 0 {
			return nil, fmt.Errorf("Docker network inventory of %v is unavailable", blocking)
		}
		return indexes, nil
	}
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
	index, err := claimSubnet(ctx, tx, assignmentID, generation, s.exclusionSource(tx))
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
