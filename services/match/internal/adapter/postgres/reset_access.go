package postgres

import (
	"context"
	"time"

	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
)

// PendingDeregistrationForAssignment is the optional reset barrier query. Do
// not use the limited global work queue to infer absence for this assignment.
func (s *AccessStore) PendingDeregistrationForAssignment(ctx context.Context, assignmentID string) ([]coreaccess.AccessLease, error) {
	rows, err := s.pool.Query(ctx, `SELECT assignment_id,peer_id,granted_at,expires_at,revoked_at,deregistered_at
		FROM access_leases WHERE assignment_id=$1 AND revoked_at IS NOT NULL AND deregistered_at IS NULL ORDER BY peer_id`, assignmentID)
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
