package access

import (
	"context"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	"testing"

	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
)

type resetLeaseStore struct {
	*fakeLeases
	pending               []coreaccess.AccessLease
	pendingErr, errorMark error
}

func (s *resetLeaseStore) PendingDeregistrationForAssignment(context.Context, string) ([]coreaccess.AccessLease, error) {
	return s.pending, s.pendingErr
}
func (s *resetLeaseStore) MarkDeregistered(_ context.Context, keys []string) error {
	if s.errorMark != nil {
		return s.errorMark
	}
	next := s.pending[:0]
	for _, p := range s.pending {
		found := false
		for _, key := range keys {
			if p.PeerID == key {
				found = true
			}
		}
		if !found {
			next = append(next, p)
		}
	}
	s.pending = next
	return nil
}

func TestResetRevocationRetriesAlreadyRevokedPeers(t *testing.T) {
	s := &resetLeaseStore{fakeLeases: &fakeLeases{}, pending: []coreaccess.AccessLease{{AssignmentID: "a", PeerID: "old-peer"}}}
	d := readyDataplane()
	d.deregisterErr = errors.New("data plane timeout")
	u := &UseCase{coordinator: coordination.NewKeyed(), leases: s, dataplane: d}
	if err := u.RevokeForReset(t.Context(), "a"); err == nil || len(s.pending) != 1 {
		t.Fatal("unconfirmed deletion accepted")
	}
	d.deregisterErr = nil
	if err := u.RevokeForReset(t.Context(), "a"); err != nil || len(s.pending) != 0 {
		t.Fatal("retry ignored revoked peer", err)
	}
	if len(d.deregistered) != 2 {
		t.Fatal("pending peer not retried")
	}
	if err := u.RevokeForReset(t.Context(), "a"); err != nil {
		t.Fatal("barrier not idempotent", err)
	}
}

func TestResetRevocationFailsClosedOnMissingInventoryOrConfirmation(t *testing.T) {
	u := &UseCase{coordinator: coordination.NewKeyed(), leases: &fakeLeases{}, dataplane: readyDataplane()}
	if err := u.RevokeForReset(t.Context(), "a"); err == nil {
		t.Fatal("missing scoped query accepted")
	}
	s := &resetLeaseStore{fakeLeases: &fakeLeases{}, pendingErr: errors.New("database unavailable")}
	u.leases = s
	if err := u.RevokeForReset(t.Context(), "a"); err == nil {
		t.Fatal("query failure accepted")
	}
	s.pendingErr = nil
	s.pending = []coreaccess.AccessLease{{AssignmentID: "other", PeerID: "peer"}}
	if err := u.RevokeForReset(t.Context(), "a"); err == nil {
		t.Fatal("other assignment peer consumed")
	}
	s.pending = []coreaccess.AccessLease{{AssignmentID: "a", PeerID: "peer"}}
	s.errorMark = errors.New("confirmation unavailable")
	if err := u.RevokeForReset(t.Context(), "a"); err == nil {
		t.Fatal("confirmation failure accepted")
	}
}

// strandedLeaseStore knows a peer that belongs to a generation stranded on a worker that cannot be reached.
type strandedLeaseStore struct {
	*resetLeaseStore
	forReset []string
}

func (s *strandedLeaseStore) RevokeLease(context.Context, string) ([]string, error) {
	return []string{"stranded-peer"}, nil
}
func (s *strandedLeaseStore) RevokeLeaseForReset(context.Context, string) ([]string, error) {
	return s.forReset, nil
}

func TestResetDoesNotWaitForAStrandedGenerationsPeerButEveryOtherRevocationStillCounts(t *testing.T) {
	d := readyDataplane()
	d.deregisterErr = errors.New("gateway unreachable")
	s := &strandedLeaseStore{resetLeaseStore: &resetLeaseStore{fakeLeases: &fakeLeases{}}}
	u := &UseCase{coordinator: coordination.NewKeyed(), leases: s, dataplane: d}
	if err := u.RevokeForReset(t.Context(), "a"); err != nil {
		t.Fatalf("a stranded peer must not hold the reset: %v", err)
	}
	s.forReset = []string{"current-peer"}
	if err := u.RevokeForReset(t.Context(), "a"); err == nil {
		t.Fatal("a peer that is not stranded still has to be confirmed deleted")
	}
}

func TestOtherPathsStillConfirmEveryPeerIncludingAStrandedOne(t *testing.T) {
	d := readyDataplane()
	d.deregisterErr = errors.New("gateway unreachable")
	s := &strandedLeaseStore{resetLeaseStore: &resetLeaseStore{fakeLeases: &fakeLeases{}}}
	u := &UseCase{coordinator: coordination.NewKeyed(), leases: s, dataplane: d}
	if err := u.revokeAccess(t.Context(), "a"); err == nil {
		t.Fatal("pause and archive revocation must keep waiting for the stranded peer")
	}
}
