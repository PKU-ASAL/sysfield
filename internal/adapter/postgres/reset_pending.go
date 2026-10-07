package postgres

import "context"

// HasPendingRuntime is evaluated under the application's team scope. Legacy
// reset does not call this guard. Suspended teardown and old-generation work
// must settle before a new generation can be published.
func (s *AssignmentRepository) HasPendingRuntime(ctx context.Context, id string) (bool, error) {
	var pending bool
	err := s.pool.QueryRow(ctx, `SELECT a.suspend_pending OR EXISTS(SELECT 1 FROM assignment_runtime_operations o WHERE o.assignment_id=a.id AND (o.status NOT IN ('succeeded','handed_off','apply_failed') OR (o.status='apply_failed' AND NOT EXISTS (SELECT 1 FROM assignment_runtime_operations cleaned WHERE cleaned.topology=o.topology AND cleaned.intent IN ('destroy','suspend','archive','rebuild') AND cleaned.status='succeeded' AND cleaned.created_at>o.created_at)))) FROM assignments a WHERE a.id=$1`, id).Scan(&pending)
	return pending, err
}

// HasUnfinishedRuntimeOperations protects rollback: legacy execution cannot
// bypass externally pending operations admitted by the modern controller.
func (s *AssignmentRepository) HasUnfinishedRuntimeOperations(ctx context.Context) (bool, error) {
	var pending bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM assignment_runtime_operations WHERE status NOT IN ('succeeded','handed_off'))`).Scan(&pending)
	return pending, err
}
