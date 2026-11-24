package postgres

import (
	"context"
	"time"

	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
)

// PendingDeregistrationForAssignment is the optional reset barrier query. Do
// not use the limited global work queue to infer absence for this assignment.
func (s *AccessStore) PendingDeregistrationForAssignment(ctx context.Context, assignmentID string) ([]coreaccess.AccessLease, error) {
	rows, err := s.pool.Query(ctx, `SELECT l.assignment_id,l.peer_id,l.granted_at,l.expires_at,l.revoked_at,l.deregistered_at
		FROM access_leases l WHERE l.assignment_id=$1 AND l.revoked_at IS NOT NULL AND l.deregistered_at IS NULL AND `+notStrandedLease+` ORDER BY l.peer_id`, assignmentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	leases := []coreaccess.AccessLease{}
	for rows.Next() {
		var lease coreaccess.AccessLease
		var revoked, deregistered *time.Time
		if err := rows.Scan(&lease.AssignmentID, &lease.PeerID, &lease.GrantedAt, &lease.ExpiresAt, &revoked, &deregistered); err != nil {
			return nil, err
		}
		if revoked != nil {
			lease.RevokedAt = *revoked
		}
		if deregistered != nil {
			lease.DeregisteredAt = *deregistered
		}
		leases = append(leases, lease)
	}
	return leases, rows.Err()
}
