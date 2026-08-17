package profile

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/stretchr/testify/require"
)

type recordStoreStub struct {
	ref         string
	refs        []string
	consumed    bool
	consumeN    int
	lookupErr   error
	putErr      error
	queueErr    error
	completeErr error
	queued      []core.AccessProfileCleanup
	completed   []core.AccessProfileCleanup
	dueCalls    int
}

func (s *recordStoreStub) PutAccessProfileRecord(context.Context, string, string, string, time.Time) error {
	return s.putErr
}
func (s *recordStoreStub) GetAccessProfileRecord(context.Context, string, string, time.Time) (string, error) {
	if s.lookupErr != nil {
		return "", s.lookupErr
	}
	if s.consumed {
		return "", core.ErrNotFound
	}
	return s.ref, nil
}
func (s *recordStoreStub) ConsumeAccessProfileRecordAndQueueCleanup(_ context.Context, leaseID, _ string, _ time.Time) (string, error) {
	s.consumeN++
	if s.consumed {
		return "", core.ErrNotFound
	}
	s.consumed = true
	s.queued = append(s.queued, core.AccessProfileCleanup{LeaseID: leaseID, SecretRef: s.ref})
	return s.ref, nil
}

func (s *recordStoreStub) QueueAccessProfileCleanupsForLease(_ context.Context, leaseID string) error {
	if s.queueErr != nil {
		return s.queueErr
	}
	refs := s.refs
	if len(refs) == 0 && s.ref != "" {
		refs = []string{s.ref}
	}
	for _, ref := range refs {
		s.queued = append(s.queued, core.AccessProfileCleanup{LeaseID: leaseID, SecretRef: ref})
	}
	return nil
}

func (s *recordStoreStub) QueueAccessProfileCleanup(_ context.Context, cleanup core.AccessProfileCleanup) error {
	if s.queueErr != nil {
		return s.queueErr
	}
	s.queued = append(s.queued, cleanup)
	return nil
}

func (s *recordStoreStub) QueueDueAccessProfileCleanups(context.Context, time.Time) error {
	s.dueCalls++
	return nil
}

func (s *recordStoreStub) ListAccessProfileCleanups(_ context.Context, afterRef string, limit int) ([]core.AccessProfileCleanup, error) {
	out := make([]core.AccessProfileCleanup, 0, limit)
	for _, cleanup := range s.queued {
		if cleanup.SecretRef <= afterRef {
			continue
		}
		out = append(out, cleanup)
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

func (s *recordStoreStub) CompleteAccessProfileCleanup(_ context.Context, cleanup core.AccessProfileCleanup) error {
	if s.completeErr != nil {
		return s.completeErr
	}
	s.completed = append(s.completed, cleanup)
	for i, queued := range s.queued {
		if queued == cleanup {
			s.queued = append(s.queued[:i], s.queued[i+1:]...)
			break
		}
	}
	return nil
}

type secretStoreStub struct {
	value     []byte
	putValue  []byte
	getErr    error
	deleteErr error
	deleted   bool
}

func (s *secretStoreStub) Put(_ context.Context, _ string, value []byte) (string, error) {
	s.putValue = append([]byte(nil), value...)
	return "profile.secret", nil
}
func (s *secretStoreStub) Get(context.Context, string, string) ([]byte, error) {
	return s.value, s.getErr
}
func (s *secretStoreStub) Delete(context.Context, string) error {
	s.deleted = true
	return s.deleteErr
}

func TestConsumeDoesNotBurnTokenWhenSecretCannotBeRead(t *testing.T) {
	records := &recordStoreStub{ref: "profile.secret"}
	secrets := &secretStoreStub{getErr: errors.New("temporary storage failure")}
	service := &Service{Records: records, Secrets: secrets}

	_, err := service.ConsumeAccessProfile(context.Background(), "lease-a", "token-a", time.Now().UTC())
	require.ErrorContains(t, err, "temporary storage failure")
	require.False(t, records.consumed)
	require.Zero(t, records.consumeN)
}

func TestStageAndRecoverPreserveTokenButConsumeReturnsOnlyProfile(t *testing.T) {
	records := &recordStoreStub{ref: "profile.secret"}
	secrets := &secretStoreStub{}
	service := &Service{Records: records, Secrets: secrets}

	ref, err := service.StageAccessProfile(context.Background(), "lease-a", "token-a", "wireguard-profile")
	require.NoError(t, err)
	require.Equal(t, "profile.secret", ref)
	secrets.value = secrets.putValue
	token, err := service.RecoverAccessProfileToken(context.Background(), "lease-a", ref)
	require.NoError(t, err)
	require.Equal(t, "token-a", token)

	profile, err := service.ConsumeAccessProfile(context.Background(), "lease-a", "token-a", time.Now().UTC())
	require.NoError(t, err)
	require.Equal(t, "wireguard-profile", profile)
	require.NotContains(t, profile, "token-a")
}

func TestConsumeAtomicallyQueuesSecretCleanupAndReturnsProfileOnce(t *testing.T) {
	records := &recordStoreStub{ref: "profile.secret"}
	secrets := &secretStoreStub{value: []byte("[Interface]\nPrivateKey = secret")}
	service := &Service{Records: records, Secrets: secrets}

	profile, err := service.ConsumeAccessProfile(context.Background(), "lease-a", "token-a", time.Now().UTC())
	require.NoError(t, err)
	require.Contains(t, profile, "PrivateKey")
	require.True(t, records.consumed)
	require.Equal(t, []core.AccessProfileCleanup{{LeaseID: "lease-a", SecretRef: "profile.secret"}}, records.queued)
	require.False(t, secrets.deleted, "external deletion belongs to retryable reconciliation")
	_, err = service.ConsumeAccessProfile(context.Background(), "lease-a", "token-a", time.Now().UTC())
	require.Error(t, err)
}

func TestDiscardDurablyQueuesCurrentSnapshotWithoutDeletingRecords(t *testing.T) {
	records := &recordStoreStub{refs: []string{"profile-a.secret"}}
	secrets := &secretStoreStub{}
	service := &Service{Records: records, Secrets: secrets}

	require.NoError(t, service.DiscardAccessProfile(context.Background(), "lease-a"))
	records.refs = append(records.refs, "profile-created-later.secret")
	require.Equal(t, []core.AccessProfileCleanup{{LeaseID: "lease-a", SecretRef: "profile-a.secret"}}, records.queued)
	require.False(t, secrets.deleted)
}

func TestCleanupReconciliationRetriesExternalDeletionBeforeCompletingRecord(t *testing.T) {
	cleanup := core.AccessProfileCleanup{LeaseID: "lease-a", SecretRef: "profile.secret"}
	records := &recordStoreStub{queued: []core.AccessProfileCleanup{cleanup}}
	deleteErr := errors.New("temporary cleanup failure")
	secrets := &secretStoreStub{deleteErr: deleteErr}
	service := &Service{Records: records, Secrets: secrets}

	count, err := service.ReconcileAccessProfileCleanups(context.Background(), 100)
	require.Zero(t, count)
	require.ErrorIs(t, err, deleteErr)
	require.Equal(t, []core.AccessProfileCleanup{cleanup}, records.queued)
	require.Empty(t, records.completed)

	secrets.deleteErr = nil
	count, err = service.ReconcileAccessProfileCleanups(context.Background(), 100)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	require.Empty(t, records.queued)
	require.Equal(t, []core.AccessProfileCleanup{cleanup}, records.completed)
	require.Equal(t, 2, records.dueCalls, "each reconciliation must discover cleanup missed by call sites")
}

func TestPutFailureDurablyQueuesOrphanWhenImmediateSecretDeleteFails(t *testing.T) {
	putErr := errors.New("record write failed")
	deleteErr := errors.New("secret delete failed")
	records := &recordStoreStub{putErr: putErr}
	secrets := &secretStoreStub{deleteErr: deleteErr}
	service := &Service{Records: records, Secrets: secrets}

	err := service.PutAccessProfile(context.Background(), "token-a", "lease-a", "profile", time.Now().UTC().Add(time.Hour))

	require.ErrorIs(t, err, putErr)
	require.ErrorIs(t, err, deleteErr)
	require.Equal(t, []core.AccessProfileCleanup{{LeaseID: "lease-a", SecretRef: "profile.secret"}}, records.queued)
}

func TestPutFailureReturnsQueueFailureWithOriginalCleanupErrors(t *testing.T) {
	putErr := errors.New("record write failed")
	deleteErr := errors.New("secret delete failed")
	queueErr := errors.New("cleanup queue failed")
	records := &recordStoreStub{putErr: putErr, queueErr: queueErr}
	service := &Service{Records: records, Secrets: &secretStoreStub{deleteErr: deleteErr}}

	err := service.PutAccessProfile(context.Background(), "token-a", "lease-a", "profile", time.Now().UTC().Add(time.Hour))

	require.ErrorIs(t, err, putErr)
	require.ErrorIs(t, err, deleteErr)
	require.ErrorIs(t, err, queueErr)
}

func TestCleanupReconciliationRetriesCompletionAfterSecretWasDeleted(t *testing.T) {
	cleanup := core.AccessProfileCleanup{LeaseID: "lease-a", SecretRef: "profile.secret"}
	completeErr := errors.New("database completion failed")
	records := &recordStoreStub{queued: []core.AccessProfileCleanup{cleanup}, completeErr: completeErr}
	secrets := &secretStoreStub{}
	service := &Service{Records: records, Secrets: secrets}

	count, err := service.ReconcileAccessProfileCleanups(context.Background(), 100)
	require.Zero(t, count)
	require.ErrorIs(t, err, completeErr)
	require.Equal(t, []core.AccessProfileCleanup{cleanup}, records.queued)

	records.completeErr = nil
	count, err = service.ReconcileAccessProfileCleanups(context.Background(), 100)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	require.Empty(t, records.queued)
}

var _ core.AccessProfileRecordStore = (*recordStoreStub)(nil)
