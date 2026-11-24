package postgres

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"github.com/jackc/pgx/v5/pgxpool"
)

// AssignmentRepository implements both reconcile.AssignmentStore and reconcile.EventAppender
// over a single PostgreSQL connection pool. Splitting them into two Go types
// would suggest they touch different data; in truth every method here reads
// or writes assignments and assignment_events in the same database, so one
// type keeps that honest.
type AssignmentRepository struct {
	pool *pgxpool.Pool

	// rebuildBudget is attached to every AssignmentRecord LoadActive returns
	// (reconcile.AssignmentRecord.RebuildBudget). Nothing in
	// docs/concepts/architecture.md 第六节's schema gives it a column — the budget is
	// operational configuration, not campaign data — so it is supplied once
	// here rather than invented as a table nothing else asks for.
	rebuildBudget    int
	flagKey          []byte
	subnetExclusions func(context.Context) ([]int, error)
	subnetInventory  SubnetInventory
}

// NewAssignmentRepository builds an assignment repository over an already-connected pool. rebuildBudget is
// the generation ceiling campaign.Decide compares against
// (DecisionInput.RebuildBudget); the caller — not this package — owns
// deciding its value.
func NewAssignmentRepository(pool *pgxpool.Pool, budgets ...int) *AssignmentRepository {
	rebuildBudget := 2
	if len(budgets) > 0 {
		rebuildBudget = budgets[0]
	}
	return &AssignmentRepository{pool: pool, rebuildBudget: rebuildBudget}
}

// Compile-time assertions that Store actually satisfies both ports
// internal/app/reconcile declares. Either one failing to compile is a build
// break, not a test failure someone could skip past.
var (
	_ reconcile.AssignmentStore = (*AssignmentRepository)(nil)
	_ reconcile.EventAppender   = (*AssignmentRepository)(nil)
)

// WithFlagKey supplies the same deployment key used by Apply and submission.
// Configure before serving requests; repositories without it fail closed on rotation.
func (s *AssignmentRepository) WithFlagKey(key []byte) *AssignmentRepository {
	s.flagKey = append([]byte(nil), key...)
	return s
}
