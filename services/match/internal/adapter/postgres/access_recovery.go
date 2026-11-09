package postgres

import (
	"context"
	"errors"
	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
	release "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenariorelease"
	"github.com/jackc/pgx/v5"
	"time"
)

// recoverableAccess selects the leases a data plane restart may restore: live
// in the database, still inside their granted lifetime, and belonging to an
// assignment and campaign that are still eligible. The eligibility joins make
// recovery refuse a peer whose revocation has not caught up yet, so an archived
// campaign, a deactivated assignment or a superseded generation cannot come
// back through this path.
//
// A lease that passes these conditions cannot point at an environment network
// that has been recycled: the two commits that give up a topology set a terminal
// outcome and release the subnet in the same transaction (CommitDestroyed,
// CommitAbandoned), and both are refused here. That is why recovery does not
// repeat GrantAccess's Observe call — if a future path ever frees a subnet
// without changing the outcome, this query needs the check back.
//
// expires_at is read as granted rather than recomputed from the campaign
// window: it is the value the data plane was told at grant time, and recovery
// must install exactly that or a live peer would be re-registered with a
// different expiry on every round.
const recoverableAccess = ` FROM access_leases l
 JOIN assignments a ON a.id=l.assignment_id
 JOIN campaigns c ON c.id=a.campaign_id
 WHERE l.revoked_at IS NULL AND l.deregistered_at IS NULL
 AND l.tunnel_ip IS NOT NULL AND l.expires_at>$1
 AND a.active AND a.outcome='ready' AND a.generation=l.generation
 AND c.state='open' AND c.window_open_at<=$1 AND c.window_close_at>$1 `

func (s *AccessStore) RecoveryCandidates(ctx context.Context, now time.Time) ([]string, error) {
	rows, err := s.pool.Query(ctx, "SELECT l.peer_id"+recoverableAccess+" ORDER BY l.peer_id", now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var key string
		if err = rows.Scan(&key); err != nil {
			return nil, err
		}
		out = append(out, key)
	}
	return out, rows.Err()
}

// RecoverableLease re-reads one candidate and re-applies every eligibility
// rule, so a lease revoked or expired since the candidate listing is refused
// here rather than restored.
func (s *AccessStore) RecoverableLease(ctx context.Context, key string, now time.Time) (coreaccess.AccessLease, bool, error) {
	var l coreaccess.AccessLease
	err := s.pool.QueryRow(ctx, `SELECT l.assignment_id,l.peer_id,l.generation,host(l.tunnel_ip),l.destination_cidrs,l.granted_at,l.expires_at`+recoverableAccess+" AND l.peer_id=$2", now, key).Scan(&l.AssignmentID, &l.PeerID, &l.Generation, &l.TunnelIP, &l.DestinationCIDRs, &l.GrantedAt, &l.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return l, false, nil
	}
	if err != nil {
		return l, false, err
	}
	if err = requireRelease(ctx, s.pool, l.AssignmentID); err != nil {
		var locked *release.Locked
		if errors.As(err, &locked) {
			return l, false, nil
		}
		return l, false, err
	}
	l.State = coreaccess.LeaseGranted
	return l, true, nil
}
