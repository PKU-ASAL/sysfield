package access

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
	"github.com/stretchr/testify/require"
)

type recoveryRunner interface{ ReconcileActive(context.Context) error }
type recoveryStore struct {
	fakeLeases
	mu        sync.Mutex
	rows      map[string]coreaccess.AccessLease
	valid     map[string]bool
	afterList func()
}

func (s *recoveryStore) RecoveryCandidates(context.Context, time.Time) ([]string, error) {
	s.mu.Lock()
	ids := make([]string, 0, len(s.rows))
	for key := range s.rows {
		ids = append(ids, key)
	}
	s.mu.Unlock()
	if s.afterList != nil {
		s.afterList()
	}
	return ids, nil
}
func (s *recoveryStore) RecoverableLease(_ context.Context, key string, now time.Time) (coreaccess.AccessLease, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.rows[key]
	l.DestinationCIDRs = append([]string(nil), l.DestinationCIDRs...)
	return l, ok && s.valid[key] && l.RevokedAt.IsZero() && l.DeregisteredAt.IsZero() && now.Before(l.ExpiresAt), nil
}
func (s *recoveryStore) RevokePeer(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.rows[key]
	l.RevokedAt = time.Now()
	s.rows[key] = l
	return nil
}
func (s *recoveryStore) RevokeLease(ctx context.Context, id string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var keys []string
	for key, l := range s.rows {
		if l.AssignmentID == id && l.DeregisteredAt.IsZero() {
			l.RevokedAt = time.Now()
			s.rows[key] = l
			keys = append(keys, key)
		}
	}
	return keys, nil
}
func (s *recoveryStore) MarkDeregistered(_ context.Context, keys []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, key := range keys {
		l := s.rows[key]
		l.DeregisteredAt = time.Now()
		s.rows[key] = l
	}
	return nil
}

type recoveryPlane struct {
	fakeDataplane
	mu             sync.Mutex
	peers          map[string]coreaccess.PeerAccess
	attempts       []string
	withdrawn      []string
	beforeRegister func()
	afterRegister  func()
	registerErr    error
	deregisterErr  error
}

func (d *recoveryPlane) RegisterPeer(_ context.Context, p coreaccess.PeerAccess) error {
	if d.beforeRegister != nil {
		d.beforeRegister()
	}
	d.mu.Lock()
	d.peers[p.PublicKey] = p
	d.attempts = append(d.attempts, p.PublicKey)
	d.mu.Unlock()
	if d.afterRegister != nil {
		d.afterRegister()
	}
	return d.registerErr
}
func (d *recoveryPlane) DeregisterPeer(_ context.Context, key string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.withdrawn = append(d.withdrawn, key)
	if d.deregisterErr != nil {
		// A failed delete leaves the peer installed, exactly as the real data
		// plane does.
		return d.deregisterErr
	}
	delete(d.peers, key)
	return nil
}
func recoveryFixture(t *testing.T) (*UseCase, *recoveryStore, *recoveryPlane, recoveryRunner) {
	t.Helper()
	l := coreaccess.AccessLease{AssignmentID: "a", PeerID: "peer-a", TunnelIP: "100.64.0.2", Generation: 1, DestinationCIDRs: []string{"10.204.1.0/24"}, ExpiresAt: time.Now().Add(time.Hour)}
	store := &recoveryStore{rows: map[string]coreaccess.AccessLease{l.PeerID: l}, valid: map[string]bool{l.PeerID: true}}
	plane := &recoveryPlane{peers: make(map[string]coreaccess.PeerAccess)}
	u := newUseCase(nil, nil, nil, store, plane, ClockFunc(time.Now))
	runner, ok := any(u).(recoveryRunner)
	require.True(t, ok, "access service must reconcile persisted valid peers after a restart")
	return u, store, plane, runner
}
func TestRecoveryRestoresExistingIdentityAfterRestart(t *testing.T) {
	_, store, plane, runner := recoveryFixture(t)
	require.NoError(t, runner.ReconcileActive(t.Context()))
	require.Equal(t, store.rows["peer-a"].PeerAccess(), plane.peers["peer-a"])
	plane.peers = make(map[string]coreaccess.PeerAccess)
	require.NoError(t, runner.ReconcileActive(t.Context()))
	require.Equal(t, store.rows["peer-a"].PeerAccess(), plane.peers["peer-a"])
	require.Empty(t, store.saved, "recovery does not allocate a new lease or client key")
}
func TestRecoveryRechecksCandidatesRevokedAfterListing(t *testing.T) {
	u, store, plane, runner := recoveryFixture(t)
	store.afterList = func() { require.NoError(t, u.RevokeAccess(t.Context(), "a")) }
	require.NoError(t, runner.ReconcileActive(t.Context()))
	require.Empty(t, plane.attempts)
	require.Empty(t, plane.peers)
}
func TestRecoverySkipsExpiredAndIneligibleLeases(t *testing.T) {
	for _, mode := range []string{"expired", "ineligible", "revoked"} {
		t.Run(mode, func(t *testing.T) {
			_, store, plane, runner := recoveryFixture(t)
			l := store.rows["peer-a"]
			switch mode {
			case "expired":
				l.ExpiresAt = time.Now().Add(-time.Second)
			case "ineligible":
				store.valid["peer-a"] = false
			case "revoked":
				l.RevokedAt = time.Now()
			}
			store.rows["peer-a"] = l
			require.NoError(t, runner.ReconcileActive(t.Context()))
			require.Empty(t, plane.peers)
		})
	}
}
func TestRecoveryAndRevocationCannotLeavePeerRecreated(t *testing.T) {
	u, store, plane, runner := recoveryFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	plane.beforeRegister = func() { close(entered); <-release }
	restored := make(chan error, 1)
	go func() { restored <- runner.ReconcileActive(t.Context()) }()
	<-entered
	blocked, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, u.coordinator.Run(blocked, "a", func(context.Context) error { t.Error("same assignment ownership interleaved"); return nil }), context.DeadlineExceeded)
	revoked := make(chan error, 1)
	go func() { revoked <- u.RevokeAccess(t.Context(), "a") }()
	close(release)
	require.NoError(t, <-restored)
	require.NoError(t, <-revoked)
	require.Empty(t, plane.peers)
	require.False(t, store.rows["peer-a"].RevokedAt.IsZero())
	plane.beforeRegister = nil
	require.NoError(t, runner.ReconcileActive(t.Context()))
	require.Empty(t, plane.peers)
}
func TestRecoveryRevalidatesAfterRegistration(t *testing.T) {
	_, store, plane, runner := recoveryFixture(t)
	plane.afterRegister = func() { store.mu.Lock(); store.valid["peer-a"] = false; store.mu.Unlock() }
	_ = runner.ReconcileActive(t.Context())
	require.Empty(t, plane.peers, "scope invalidation during HTTP registration must be compensated")
	require.False(t, store.rows["peer-a"].RevokedAt.IsZero())
}
func TestRecoveryRetriesAmbiguousRegistrationWithoutRevokingValidLease(t *testing.T) {
	_, store, plane, runner := recoveryFixture(t)
	plane.registerErr = errors.New("response lost after registration")
	require.Error(t, runner.ReconcileActive(t.Context()))
	require.True(t, store.rows["peer-a"].RevokedAt.IsZero())
	plane.registerErr = nil
	require.NoError(t, runner.ReconcileActive(t.Context()))
	require.Len(t, plane.attempts, 2, "the failed replay must be attempted again, not assumed done")
}

// An unconfirmed deletion must keep the address reserved, exactly as the grant
// and revoke paths do: releasing it while the data plane still holds the peer
// hands the same address to another team, whose registration the data plane then
// refuses, and no pending scan retries a row marked deregistered.
func TestRecoveryKeepsAddressWhenWithdrawalIsNotConfirmed(t *testing.T) {
	_, store, plane, runner := recoveryFixture(t)
	plane.afterRegister = func() { store.mu.Lock(); store.valid["peer-a"] = false; store.mu.Unlock() }
	plane.deregisterErr = errors.New("data plane unreachable")

	require.Error(t, runner.ReconcileActive(t.Context()))
	require.Equal(t, []string{"peer-a"}, plane.withdrawn, "the withdrawal must still be attempted")
	require.False(t, store.rows["peer-a"].RevokedAt.IsZero(), "the revoked lease stays revoked")
	require.True(t, store.rows["peer-a"].DeregisteredAt.IsZero(),
		"an unconfirmed deletion must keep the address reserved for retry")
	require.Contains(t, plane.peers, "peer-a", "the fake keeps the peer when the delete fails")
}

// A round that runs out of time must not make the peers at the end of the sorted
// candidate list permanently unreachable: the next round starts after the peer
// the previous one reached.
func TestRecoveryResumesAfterThePeerItReached(t *testing.T) {
	_, store, plane, runner := recoveryFixture(t)
	for i, id := range []string{"peer-b", "peer-c"} {
		store.rows[id] = coreaccess.AccessLease{AssignmentID: "a", PeerID: id, TunnelIP: fmt.Sprintf("100.64.0.%d", i+3), Generation: 1, DestinationCIDRs: []string{"10.204.1.0/24"}, ExpiresAt: time.Now().Add(time.Hour)}
		store.valid[id] = true
	}
	round, cancel := context.WithCancel(t.Context())
	var once sync.Once
	plane.afterRegister = func() { once.Do(cancel) }

	require.Error(t, runner.ReconcileActive(round))
	require.Equal(t, []string{"peer-a"}, plane.attempts, "the round stops where its deadline caught it")

	require.NoError(t, runner.ReconcileActive(t.Context()))
	require.Equal(t, []string{"peer-b", "peer-c", "peer-a"}, plane.attempts[1:],
		"the next round resumes after the peer the last one reached, then wraps")
}
