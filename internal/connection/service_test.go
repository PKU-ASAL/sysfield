package connection

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/stretchr/testify/require"
)

type competitionStoreStub struct {
	assignments        map[string]core.Assignment
	connections        map[string]core.Connection
	updateErr          error
	atomicPromotions   int
	promotionOldLease  string
	atomicCreates      int
	atomicUpdates      int
	operations         map[string]core.ConnectionAccessResult
	createCommitErr    error
	updateCommitErr    error
	operationLookupErr error
	operationLookups   int
	lookupErrAfter     int
	connectionCursors  []string
	compensatedLeases  []string
}

func (s *competitionStoreStub) GetAssignment(_ context.Context, id string) (core.Assignment, error) {
	value, ok := s.assignments[id]
	if !ok {
		return core.Assignment{}, core.ErrNotFound
	}
	return value, nil
}
func (s *competitionStoreStub) GetConnection(_ context.Context, id string) (core.Connection, error) {
	value, ok := s.connections[id]
	if !ok {
		return core.Connection{}, core.ErrNotFound
	}
	return value, nil
}
func (s *competitionStoreStub) GetConnectionByAssignment(_ context.Context, id string) (core.Connection, error) {
	for _, value := range s.connections {
		if value.AssignmentID == id {
			return value, nil
		}
	}
	return core.Connection{}, core.ErrNotFound
}
func (s *competitionStoreStub) CreateConnection(_ context.Context, value core.Connection) error {
	s.connections[value.ID] = value
	return nil
}
func (s *competitionStoreStub) UpdateConnection(_ context.Context, value core.Connection, expected int64) error {
	if s.updateErr != nil {
		return s.updateErr
	}
	current := s.connections[value.ID]
	if current.Version != expected {
		return core.ErrConflict
	}
	s.connections[value.ID] = value
	return nil
}
func (s *competitionStoreStub) PromoteConnectionWithLeaseRevoke(_ context.Context, value core.Connection, expected int64, oldLeaseID string) error {
	s.atomicPromotions++
	s.promotionOldLease = oldLeaseID
	return s.UpdateConnection(context.Background(), value, expected)
}
func (s *competitionStoreStub) CreateConnectionAccess(_ context.Context, request core.ConnectionAccessRequest) error {
	s.atomicCreates++
	if s.updateErr != nil {
		return s.updateErr
	}
	s.connections[request.Connection.ID] = request.Connection
	s.putOperation(request)
	return s.createCommitErr
}
func (s *competitionStoreStub) UpdateConnectionAccess(_ context.Context, request core.ConnectionAccessRequest, expected int64, _ string) error {
	s.atomicUpdates++
	if err := s.UpdateConnection(context.Background(), request.Connection, expected); err != nil {
		return err
	}
	s.putOperation(request)
	return s.updateCommitErr
}
func (s *competitionStoreStub) GetConnectionAccessOperation(_ context.Context, operation core.ConnectionOperationType, scope, key string, _ time.Time) (core.ConnectionAccessResult, error) {
	s.operationLookups++
	if s.operationLookupErr != nil && s.operationLookups > s.lookupErrAfter {
		return core.ConnectionAccessResult{}, s.operationLookupErr
	}
	result, ok := s.operations[string(operation)+":"+scope+":"+key]
	if !ok {
		return core.ConnectionAccessResult{}, core.ErrNotFound
	}
	return result, nil
}
func (s *competitionStoreStub) putOperation(request core.ConnectionAccessRequest) {
	if request.Operation.Type == "" {
		return
	}
	if s.operations == nil {
		s.operations = map[string]core.ConnectionAccessResult{}
	}
	scope := request.Operation.ConnectionID
	if request.Operation.Type == core.ConnectionOperationCreate {
		scope = request.Operation.AssignmentID
	}
	s.operations[string(request.Operation.Type)+":"+scope+":"+request.Operation.IdempotencyKeyHash] = core.ConnectionAccessResult{Connection: request.Connection, Lease: request.Lease, SecretRef: request.Profile.SecretRef, ProfileAvailable: true}
}
func (s *competitionStoreStub) ListConnections(context.Context) ([]core.Connection, error) {
	values := make([]core.Connection, 0, len(s.connections))
	for _, value := range s.connections {
		values = append(values, value)
	}
	return values, nil
}
func (s *competitionStoreStub) ListConnectionsPage(_ context.Context, afterID string, limit int) ([]core.Connection, error) {
	s.connectionCursors = append(s.connectionCursors, afterID)
	values, _ := s.ListConnections(context.Background())
	sort.Slice(values, func(i, j int) bool { return values[i].ID < values[j].ID })
	out := make([]core.Connection, 0, limit)
	for _, value := range values {
		if value.ID <= afterID {
			continue
		}
		out = append(out, value)
		if len(out) == limit {
			break
		}
	}
	return out, nil
}
func (s *competitionStoreStub) CompensateConnectionTimeout(_ context.Context, value core.Connection, expected int64, pendingLeaseID string) error {
	s.compensatedLeases = append(s.compensatedLeases, pendingLeaseID)
	return s.UpdateConnection(context.Background(), value, expected)
}
func (*competitionStoreStub) CreateTeam(context.Context, core.Team) error { return nil }
func (*competitionStoreStub) GetTeamByTokenHash(context.Context, []byte) (core.Team, error) {
	return core.Team{}, core.ErrNotFound
}
func (*competitionStoreStub) CreateChallenge(context.Context, core.Challenge) error   { return nil }
func (*competitionStoreStub) CreateAssignment(context.Context, core.Assignment) error { return nil }
func (*competitionStoreStub) ListAssignments(context.Context) ([]core.Assignment, error) {
	return nil, nil
}
func (*competitionStoreStub) AppendAuditEvent(context.Context, string, string, string, string, string) error {
	return nil
}

type profileStoreStub struct {
	values    map[string]string
	discarded []string
	staged    map[string]string
	deleted   []string
}

func (s *profileStoreStub) PutAccessProfile(_ context.Context, token, leaseID, value string, _ time.Time) error {
	s.values[token+":"+leaseID] = value
	return nil
}
func (*profileStoreStub) ConsumeAccessProfile(context.Context, string, string, time.Time) (string, error) {
	return "", core.ErrNotFound
}
func (s *profileStoreStub) DiscardAccessProfile(_ context.Context, leaseID string) error {
	s.discarded = append(s.discarded, leaseID)
	return nil
}
func (s *profileStoreStub) StageAccessProfile(_ context.Context, leaseID, token, _ string) (string, error) {
	if s.staged == nil {
		s.staged = map[string]string{}
	}
	s.staged[leaseID] = token
	return "secret-" + leaseID, nil
}
func (s *profileStoreStub) RecoverAccessProfileToken(_ context.Context, leaseID, _ string) (string, error) {
	token, ok := s.staged[leaseID]
	if !ok {
		return "", core.ErrNotFound
	}
	return token, nil
}
func (s *profileStoreStub) DeleteAccessProfileSecret(_ context.Context, ref string) error {
	s.deleted = append(s.deleted, ref)
	for leaseID := range s.staged {
		if "secret-"+leaseID == ref {
			delete(s.staged, leaseID)
		}
	}
	return nil
}

type ingressStub struct {
	created core.AccessLease
	leases  map[string]core.AccessLease
	revoked []string
	gets    []string
	getErrs map[string]error
}

func (s *ingressStub) PrepareAsync(context.Context, string) (core.AccessLease, string, error) {
	return s.created, "wireguard-profile", nil
}

func (s *ingressStub) CreateAsync(context.Context, string) (core.AccessLease, string, error) {
	s.leases[s.created.ID()] = s.created
	return s.created, "wireguard-profile", nil
}
func (s *ingressStub) RevokeAsync(_ context.Context, id string) (core.AccessLease, error) {
	s.revoked = append(s.revoked, id)
	lease := s.leases[id]
	if lease.State() != core.AccessRevoked && lease.State() != core.AccessRevoking {
		if err := lease.BeginRevoke(); err != nil {
			return lease, err
		}
		s.leases[id] = lease
	}
	return lease, nil
}
func (s *ingressStub) GetAccessLease(_ context.Context, id string) (core.AccessLease, error) {
	s.gets = append(s.gets, id)
	if err := s.getErrs[id]; err != nil {
		return core.AccessLease{}, err
	}
	lease, ok := s.leases[id]
	if !ok {
		return core.AccessLease{}, core.ErrNotFound
	}
	return lease, nil
}

func TestCreateAtomicallyOwnsPreparedLeaseBeforeApplyIntent(t *testing.T) {
	assignment := core.Assignment{ID: "assignment-create", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
	lease := accessLease(t, "lease-create", "public-create", core.AccessConfiguring)
	store := &competitionStoreStub{assignments: map[string]core.Assignment{assignment.ID: assignment}, connections: map[string]core.Connection{}}
	profiles := &profileStoreStub{values: map[string]string{}}
	ingress := &ingressStub{created: lease, leases: map[string]core.AccessLease{}}
	service := &Service{Store: store, Profiles: profiles, Ingress: ingress}

	result, err := service.Create(context.Background(), assignment.ID, "create-request-a")
	require.NoError(t, err)
	require.Equal(t, 1, store.atomicCreates)
	require.Equal(t, lease.ID(), result.Connection.PendingLeaseID)
	retried, err := service.Create(context.Background(), assignment.ID, "create-request-a")
	require.NoError(t, err)
	require.Equal(t, result.Connection.ID, retried.Connection.ID)
	require.Equal(t, result.Lease.ID(), retried.Lease.ID())
	require.Equal(t, result.Token, retried.Token)
	require.Equal(t, 1, store.atomicCreates)
	keyHash, err := idempotencyHash("create-request-a")
	require.NoError(t, err)
	operationKey := string(core.ConnectionOperationCreate) + ":" + assignment.ID + ":" + keyHash
	consumed := store.operations[operationKey]
	consumed.ProfileAvailable = false
	store.operations[operationKey] = consumed
	_, err = service.Create(context.Background(), assignment.ID, "create-request-a")
	require.ErrorIs(t, err, core.ErrConflict, "idempotent recovery must not reissue a consumed profile token")
}

func TestCreateRecoversAmbiguousCommitWithoutDeletingCommittedProfileSecret(t *testing.T) {
	assignment := core.Assignment{ID: "assignment-ambiguous-create", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
	lease := accessLease(t, "lease-ambiguous-create", "public-ambiguous-create", core.AccessConfiguring)
	store := &competitionStoreStub{
		assignments:     map[string]core.Assignment{assignment.ID: assignment},
		connections:     map[string]core.Connection{},
		createCommitErr: context.DeadlineExceeded,
	}
	profiles := &profileStoreStub{values: map[string]string{}}
	service := &Service{Store: store, Profiles: profiles, Ingress: &ingressStub{created: lease, leases: map[string]core.AccessLease{}}}

	result, err := service.Create(context.Background(), assignment.ID, "ambiguous-create")
	require.NoError(t, err)
	require.Equal(t, lease.ID(), result.Lease.ID())
	require.NotEmpty(t, result.Token)
	require.Empty(t, profiles.deleted, "the operation references this staged secret, so an ambiguous commit must preserve it")
}

func TestCreatePreservesStagedSecretWhenAmbiguousCommitLookupFails(t *testing.T) {
	assignment := core.Assignment{ID: "assignment-lookup-failure", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
	lease := accessLease(t, "lease-lookup-failure", "public-lookup-failure", core.AccessConfiguring)
	lookupErr := errors.New("operation lookup unavailable")
	store := &competitionStoreStub{
		assignments:        map[string]core.Assignment{assignment.ID: assignment},
		connections:        map[string]core.Connection{},
		createCommitErr:    context.DeadlineExceeded,
		operationLookupErr: lookupErr,
		lookupErrAfter:     1,
	}
	profiles := &profileStoreStub{values: map[string]string{}}
	service := &Service{Store: store, Profiles: profiles, Ingress: &ingressStub{created: lease, leases: map[string]core.AccessLease{}}}

	_, err := service.Create(context.Background(), assignment.ID, "lookup-failure")
	require.ErrorIs(t, err, lookupErr)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Empty(t, profiles.deleted, "unknown commit status must preserve the encrypted staged secret")
}

func TestRotatePromotesActiveReplacementBeforeRevokingOldLease(t *testing.T) {
	assignment := core.Assignment{ID: "assignment-a", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
	oldLease := accessLease(t, "lease-old", "public-old", core.AccessActive)
	newLease := accessLease(t, "lease-new", "public-new", core.AccessConfiguring)
	connection, err := core.NewConnection("connection-a", assignment, oldLease.ID(), oldLease.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	store := &competitionStoreStub{assignments: map[string]core.Assignment{assignment.ID: assignment}, connections: map[string]core.Connection{connection.ID: connection}}
	ingress := &ingressStub{created: newLease, leases: map[string]core.AccessLease{oldLease.ID(): oldLease}}
	service := &Service{Store: store, Profiles: &profileStoreStub{values: map[string]string{}}, Ingress: ingress}

	result, err := service.Rotate(context.Background(), connection.ID, "rotate-a")
	require.NoError(t, err)
	require.Equal(t, core.ConnectionRotating, result.Connection.State)
	require.Empty(t, ingress.revoked, "the old lease must remain active until its replacement is active")
	retried, err := service.Rotate(context.Background(), connection.ID, "rotate-a")
	require.NoError(t, err)
	require.Equal(t, result.Connection.ID, retried.Connection.ID)
	require.Equal(t, result.Lease.ID(), retried.Lease.ID())
	require.Equal(t, result.Token, retried.Token)
	require.Equal(t, 1, store.atomicUpdates)

	activeNew := newLease
	require.NoError(t, activeNew.Activate("helper-new"))
	ingress.leases[newLease.ID()] = activeNew
	count, err := service.Reconcile(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, count)
	current := store.connections[connection.ID]
	require.Equal(t, core.ConnectionActive, current.State)
	require.Equal(t, newLease.ID(), current.CurrentLeaseID)
	require.Equal(t, assignment.SandboxID, current.SandboxID)
	require.Equal(t, oldLease.ID(), store.promotionOldLease)
	require.Empty(t, ingress.revoked)
}

func TestRotateRecoversAmbiguousCommitWithoutDeletingCommittedProfileSecret(t *testing.T) {
	assignment := core.Assignment{ID: "assignment-ambiguous-rotate", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
	oldLease := accessLease(t, "lease-ambiguous-old", "public-ambiguous-old", core.AccessActive)
	newLease := accessLease(t, "lease-ambiguous-new", "public-ambiguous-new", core.AccessConfiguring)
	connection, err := core.NewConnection("connection-ambiguous-rotate", assignment, oldLease.ID(), oldLease.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	store := &competitionStoreStub{
		assignments:     map[string]core.Assignment{assignment.ID: assignment},
		connections:     map[string]core.Connection{connection.ID: connection},
		updateCommitErr: context.DeadlineExceeded,
	}
	profiles := &profileStoreStub{values: map[string]string{}}
	service := &Service{Store: store, Profiles: profiles, Ingress: &ingressStub{created: newLease, leases: map[string]core.AccessLease{oldLease.ID(): oldLease}}}

	result, err := service.Rotate(context.Background(), connection.ID, "ambiguous-rotate")
	require.NoError(t, err)
	require.Equal(t, newLease.ID(), result.Lease.ID())
	require.NotEmpty(t, result.Token)
	require.Empty(t, profiles.deleted, "the operation references this staged secret, so an ambiguous commit must preserve it")
}

func TestReconcileAtomicallyPromotesReplacementAndRequestsOldLeaseRevoke(t *testing.T) {
	assignment := core.Assignment{ID: "assignment-a", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
	oldLease := accessLease(t, "lease-old-atomic", "public-old-atomic", core.AccessActive)
	newLease := accessLease(t, "lease-new-atomic", "public-new-atomic", core.AccessActive)
	connection, err := core.NewConnection("connection-atomic", assignment, oldLease.ID(), oldLease.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	require.NoError(t, connection.BeginRotation(newLease.ID(), newLease.ExpiresAt()))
	store := &competitionStoreStub{
		assignments: map[string]core.Assignment{assignment.ID: assignment},
		connections: map[string]core.Connection{connection.ID: connection},
	}
	ingress := &ingressStub{leases: map[string]core.AccessLease{oldLease.ID(): oldLease, newLease.ID(): newLease}}
	service := &Service{Store: store, Profiles: &profileStoreStub{values: map[string]string{}}, Ingress: ingress}

	count, err := service.Reconcile(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, count)
	require.Equal(t, 1, store.atomicPromotions)
	require.Equal(t, oldLease.ID(), store.promotionOldLease)
	require.Empty(t, ingress.revoked, "the old lease revoke must be durable before the connection forgets its ID")
}

func TestRotateConflictDurablyRevokesLosingReplacement(t *testing.T) {
	assignment := core.Assignment{ID: "assignment-a", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
	oldLease := accessLease(t, "lease-old", "public-old", core.AccessActive)
	newLease := accessLease(t, "lease-loser", "public-loser", core.AccessConfiguring)
	connection, err := core.NewConnection("connection-a", assignment, oldLease.ID(), oldLease.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	store := &competitionStoreStub{assignments: map[string]core.Assignment{assignment.ID: assignment}, connections: map[string]core.Connection{connection.ID: connection}, updateErr: core.ErrConflict}
	ingress := &ingressStub{created: newLease, leases: map[string]core.AccessLease{oldLease.ID(): oldLease}}
	profiles := &profileStoreStub{values: map[string]string{}}
	service := &Service{Store: store, Profiles: profiles, Ingress: ingress}

	_, err = service.Rotate(context.Background(), connection.ID, "rotate-conflict")
	require.ErrorIs(t, err, core.ErrConflict)
	require.Empty(t, ingress.revoked, "a rolled-back prepared lease was never persisted or made applicable")
	require.Empty(t, profiles.discarded, "profile metadata was part of the rolled-back transaction")
}

func TestRetryReplacesFailedPendingLeaseWithoutChangingSandbox(t *testing.T) {
	assignment := core.Assignment{ID: "assignment-a", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
	failedLease := accessLease(t, "lease-failed", "public-failed", core.AccessConfiguring)
	require.NoError(t, failedLease.Fail())
	replacement := accessLease(t, "lease-replacement", "public-replacement", core.AccessConfiguring)
	now := time.Now().UTC()
	connection, err := core.RehydrateConnection(core.Connection{ID: "connection-a", AssignmentID: assignment.ID, SandboxID: assignment.SandboxID, PendingLeaseID: failedLease.ID(), State: core.ConnectionFailed, ExpiresAt: now.Add(time.Hour), Version: 3, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	store := &competitionStoreStub{assignments: map[string]core.Assignment{assignment.ID: assignment}, connections: map[string]core.Connection{connection.ID: connection}}
	ingress := &ingressStub{created: replacement, leases: map[string]core.AccessLease{failedLease.ID(): failedLease}}
	service := &Service{Store: store, Profiles: &profileStoreStub{values: map[string]string{}}, Ingress: ingress}

	result, err := service.Retry(context.Background(), connection.ID, "retry-a")
	require.NoError(t, err)
	require.Equal(t, core.ConnectionConfiguring, result.Connection.State)
	require.Equal(t, assignment.SandboxID, result.Connection.SandboxID)
	require.Equal(t, replacement.ID(), result.Connection.PendingLeaseID)
	require.Equal(t, 1, store.atomicUpdates)
	require.Empty(t, ingress.revoked, "old pending revoke is committed by the atomic access update")
	retried, err := service.Retry(context.Background(), connection.ID, "retry-a")
	require.NoError(t, err)
	require.Equal(t, result.Lease.ID(), retried.Lease.ID())
	require.Equal(t, result.Token, retried.Token)
	require.Equal(t, 1, store.atomicUpdates)
	keyHash, err := idempotencyHash("retry-a")
	require.NoError(t, err)
	operationKey := string(core.ConnectionOperationRetry) + ":" + connection.ID + ":" + keyHash
	consumed := store.operations[operationKey]
	consumed.ProfileAvailable = false
	store.operations[operationKey] = consumed
	_, err = service.Retry(context.Background(), connection.ID, "retry-a")
	require.ErrorIs(t, err, core.ErrConflict)
}

func TestRetryRecoversAmbiguousCommitWithoutDeletingCommittedProfileSecret(t *testing.T) {
	assignment := core.Assignment{ID: "assignment-ambiguous-retry", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
	failedLease := accessLease(t, "lease-ambiguous-failed", "public-ambiguous-failed", core.AccessConfiguring)
	require.NoError(t, failedLease.Fail())
	replacement := accessLease(t, "lease-ambiguous-retry", "public-ambiguous-retry", core.AccessConfiguring)
	now := time.Now().UTC()
	connection, err := core.RehydrateConnection(core.Connection{ID: "connection-ambiguous-retry", AssignmentID: assignment.ID, SandboxID: assignment.SandboxID, PendingLeaseID: failedLease.ID(), State: core.ConnectionFailed, ExpiresAt: now.Add(time.Hour), Version: 3, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	store := &competitionStoreStub{
		assignments:     map[string]core.Assignment{assignment.ID: assignment},
		connections:     map[string]core.Connection{connection.ID: connection},
		updateCommitErr: context.DeadlineExceeded,
	}
	profiles := &profileStoreStub{values: map[string]string{}}
	service := &Service{Store: store, Profiles: profiles, Ingress: &ingressStub{created: replacement, leases: map[string]core.AccessLease{failedLease.ID(): failedLease}}}

	result, err := service.Retry(context.Background(), connection.ID, "ambiguous-retry")
	require.NoError(t, err)
	require.Equal(t, replacement.ID(), result.Lease.ID())
	require.NotEmpty(t, result.Token)
	require.Empty(t, profiles.deleted)
}

func TestReconcileMarksConnectionFailedWhenCurrentLeaseIsNotActive(t *testing.T) {
	assignment := core.Assignment{ID: "assignment-a", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
	lease := accessLease(t, "lease-current", "public-current", core.AccessActive)
	require.NoError(t, lease.BeginRevoke())
	require.NoError(t, lease.Revoke())
	connection, err := core.NewConnection("connection-a", assignment, lease.ID(), lease.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	store := &competitionStoreStub{assignments: map[string]core.Assignment{assignment.ID: assignment}, connections: map[string]core.Connection{connection.ID: connection}}
	ingress := &ingressStub{leases: map[string]core.AccessLease{lease.ID(): lease}}
	service := &Service{Store: store, Profiles: &profileStoreStub{values: map[string]string{}}, Ingress: ingress}

	count, err := service.Reconcile(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, count)
	require.Equal(t, core.ConnectionFailed, store.connections[connection.ID].State)
}

func TestReconcileMarksConfiguringAndRotatingConnectionsFailedAfterPendingCleanup(t *testing.T) {
	for _, state := range []core.ConnectionState{core.ConnectionConfiguring, core.ConnectionRotating} {
		t.Run(string(state), func(t *testing.T) {
			assignment := core.Assignment{ID: "assignment-" + string(state), TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
			pending := accessLease(t, "lease-pending-"+string(state), "public-pending", core.AccessConfiguring)
			require.NoError(t, pending.BeginRevoke())
			require.NoError(t, pending.Revoke())
			connection, oldLease := connectionAwaitingPending(t, assignment, pending, state)
			store := &competitionStoreStub{assignments: map[string]core.Assignment{assignment.ID: assignment}, connections: map[string]core.Connection{connection.ID: connection}}
			ingress := &ingressStub{leases: map[string]core.AccessLease{pending.ID(): pending}}
			if oldLease.ID() != "" {
				ingress.leases[oldLease.ID()] = oldLease
			}
			profiles := &profileStoreStub{values: map[string]string{}}
			service := &Service{Store: store, Profiles: profiles, Ingress: ingress}

			count, err := service.Reconcile(context.Background())
			require.NoError(t, err)
			require.Equal(t, 1, count)
			got := store.connections[connection.ID]
			wantState := core.ConnectionFailed
			wantPending := pending.ID()
			if state == core.ConnectionRotating {
				wantState = core.ConnectionActive
				wantPending = ""
			}
			require.Equal(t, wantState, got.State)
			require.Equal(t, assignment.SandboxID, got.SandboxID)
			require.Equal(t, connection.CurrentLeaseID, got.CurrentLeaseID)
			require.Equal(t, wantPending, got.PendingLeaseID)
			require.Equal(t, []string{pending.ID()}, store.compensatedLeases)
			require.Equal(t, []string{pending.ID()}, profiles.discarded)
		})
	}
}

func TestReconcileWaitsForPendingLeaseCleanupBeforeFailingConnection(t *testing.T) {
	for _, state := range []core.ConnectionState{core.ConnectionConfiguring, core.ConnectionRotating} {
		t.Run(string(state), func(t *testing.T) {
			assignment := core.Assignment{ID: "assignment-wait-" + string(state), TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
			pending := accessLease(t, "lease-revoking-"+string(state), "public-pending", core.AccessConfiguring)
			require.NoError(t, pending.BeginRevoke())
			connection, oldLease := connectionAwaitingPending(t, assignment, pending, state)
			store := &competitionStoreStub{assignments: map[string]core.Assignment{assignment.ID: assignment}, connections: map[string]core.Connection{connection.ID: connection}}
			ingress := &ingressStub{leases: map[string]core.AccessLease{pending.ID(): pending}}
			if oldLease.ID() != "" {
				ingress.leases[oldLease.ID()] = oldLease
			}
			profiles := &profileStoreStub{values: map[string]string{}}
			service := &Service{Store: store, Profiles: profiles, Ingress: ingress}

			count, err := service.Reconcile(context.Background())
			require.NoError(t, err)
			require.Zero(t, count)
			require.Equal(t, state, store.connections[connection.ID].State)
			require.Empty(t, profiles.discarded)
		})
	}
}

func TestRotateAfterFailedRotationCleanupPreservesSandboxAndCurrentLease(t *testing.T) {
	assignment := core.Assignment{ID: "assignment-retry-cleanup", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
	pending := accessLease(t, "lease-cleaned", "public-cleaned", core.AccessConfiguring)
	require.NoError(t, pending.BeginRevoke())
	require.NoError(t, pending.Revoke())
	connection, oldLease := connectionAwaitingPending(t, assignment, pending, core.ConnectionRotating)
	store := &competitionStoreStub{assignments: map[string]core.Assignment{assignment.ID: assignment}, connections: map[string]core.Connection{connection.ID: connection}}
	ingress := &ingressStub{leases: map[string]core.AccessLease{pending.ID(): pending, oldLease.ID(): oldLease}}
	service := &Service{Store: store, Profiles: &profileStoreStub{values: map[string]string{}}, Ingress: ingress}

	_, err := service.Reconcile(context.Background())
	require.NoError(t, err)
	replacement := accessLease(t, "lease-retry-cleanup", "public-retry", core.AccessConfiguring)
	ingress.created = replacement

	result, err := service.Rotate(context.Background(), connection.ID, "rotate-after-cleanup")
	require.NoError(t, err)
	require.Equal(t, core.ConnectionRotating, result.Connection.State)
	require.Equal(t, assignment.SandboxID, result.Connection.SandboxID)
	require.Equal(t, oldLease.ID(), result.Connection.CurrentLeaseID)
	require.Equal(t, replacement.ID(), result.Connection.PendingLeaseID)
}

func TestReconcileRepairsMissingLeaseRevokeForRevokingConnection(t *testing.T) {
	assignment := core.Assignment{ID: "assignment-a", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
	lease := accessLease(t, "lease-revoke-repair", "public-revoke-repair", core.AccessActive)
	connection, err := core.NewConnection("connection-revoke-repair", assignment, lease.ID(), lease.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	require.NoError(t, connection.BeginRevoke())
	store := &competitionStoreStub{assignments: map[string]core.Assignment{assignment.ID: assignment}, connections: map[string]core.Connection{connection.ID: connection}}
	ingress := &ingressStub{leases: map[string]core.AccessLease{lease.ID(): lease}}
	service := &Service{Store: store, Profiles: &profileStoreStub{values: map[string]string{}}, Ingress: ingress}

	count, err := service.Reconcile(context.Background())
	require.NoError(t, err)
	require.Zero(t, count)
	require.Equal(t, []string{lease.ID()}, ingress.revoked)
	require.Equal(t, core.ConnectionRevoking, store.connections[connection.ID].State)
}

func TestReconcileContinuesAfterBadFirstConnectionAndTraversesEveryPage(t *testing.T) {
	now := time.Now().UTC()
	store := &competitionStoreStub{connections: map[string]core.Connection{}}
	ingress := &ingressStub{leases: map[string]core.AccessLease{}}
	for i := 0; i < 1001; i++ {
		assignment := core.Assignment{ID: fmt.Sprintf("assignment-%04d", i), SandboxID: "sandbox-a"}
		lease := accessLease(t, fmt.Sprintf("lease-%04d", i), fmt.Sprintf("public-%04d", i), core.AccessActive)
		connection, err := core.NewConnection(fmt.Sprintf("connection-%04d", i), assignment, lease.ID(), lease.ExpiresAt())
		require.NoError(t, err)
		_, err = connection.PromotePending()
		require.NoError(t, err)
		store.connections[connection.ID] = connection
		ingress.leases[lease.ID()] = lease
	}
	readErr := errors.New("lease read failed")
	ingress.getErrs = map[string]error{"lease-0000": readErr}
	last := store.connections["connection-1000"]
	lastLease := ingress.leases[last.CurrentLeaseID]
	require.NoError(t, lastLease.BeginRevoke())
	require.NoError(t, lastLease.Revoke())
	ingress.leases[last.CurrentLeaseID] = lastLease
	service := &Service{Store: store, Profiles: &profileStoreStub{values: map[string]string{}}, Ingress: ingress, Now: func() time.Time { return now }}

	count, err := service.Reconcile(context.Background())

	require.ErrorIs(t, err, readErr)
	require.Equal(t, 1, count)
	require.Len(t, ingress.gets, 1001)
	require.Equal(t, []string{"", "connection-0999"}, store.connectionCursors)
	require.Equal(t, core.ConnectionFailed, store.connections["connection-1000"].State)
}

type nonAdvancingConnectionStore struct {
	*competitionStoreStub
	page []core.Connection
}

func (s *nonAdvancingConnectionStore) ListConnectionsPage(context.Context, string, int) ([]core.Connection, error) {
	return s.page, nil
}

func TestReconcileRejectsNonAdvancingConnectionCursor(t *testing.T) {
	assignment := core.Assignment{ID: "assignment-cursor", SandboxID: "sandbox-a"}
	lease := accessLease(t, "lease-cursor", "public-cursor", core.AccessActive)
	connection, err := core.NewConnection("connection-cursor", assignment, lease.ID(), lease.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	base := &competitionStoreStub{connections: map[string]core.Connection{connection.ID: connection}}
	store := &nonAdvancingConnectionStore{competitionStoreStub: base, page: make([]core.Connection, 1000)}
	for i := range store.page {
		store.page[i] = connection
	}
	service := &Service{Store: store, Profiles: &profileStoreStub{values: map[string]string{}}, Ingress: &ingressStub{leases: map[string]core.AccessLease{lease.ID(): lease}}}

	_, err = service.Reconcile(context.Background())

	require.ErrorContains(t, err, "cursor did not advance")
}

func TestReconcileCompensatesStalePendingConnectionAtomically(t *testing.T) {
	now := time.Now().UTC()
	for _, state := range []core.ConnectionState{core.ConnectionConfiguring, core.ConnectionRotating} {
		t.Run(string(state), func(t *testing.T) {
			assignment := core.Assignment{ID: "assignment-" + string(state), SandboxID: "sandbox-a"}
			pending := accessLease(t, "pending-"+string(state), "public-pending-"+string(state), core.AccessConfiguring)
			connection, current := connectionAwaitingPending(t, assignment, pending, state)
			connection.UpdatedAt = now.Add(-10 * time.Minute)
			store := &competitionStoreStub{connections: map[string]core.Connection{connection.ID: connection}}
			ingress := &ingressStub{leases: map[string]core.AccessLease{pending.ID(): pending}}
			if current.ID() != "" {
				ingress.leases[current.ID()] = current
			}
			profiles := &profileStoreStub{values: map[string]string{}}
			service := &Service{Store: store, Profiles: profiles, Ingress: ingress, PendingTimeout: time.Minute, Now: func() time.Time { return now }}

			count, err := service.Reconcile(context.Background())

			require.NoError(t, err)
			require.Equal(t, 1, count)
			require.Equal(t, []string{pending.ID()}, store.compensatedLeases)
			got := store.connections[connection.ID]
			if state == core.ConnectionConfiguring {
				require.Equal(t, core.ConnectionFailed, got.State)
				require.Equal(t, pending.ID(), got.PendingLeaseID)
			} else {
				require.Equal(t, core.ConnectionActive, got.State)
				require.Equal(t, current.ID(), got.CurrentLeaseID)
				require.Empty(t, got.PendingLeaseID)
				require.Equal(t, current.ExpiresAt(), got.ExpiresAt)
			}
			require.Equal(t, []string{pending.ID()}, profiles.discarded)
		})
	}
}

func TestRecoverResultRejectsHistoricalLeaseDetachedFromLatestConnection(t *testing.T) {
	assignment := core.Assignment{ID: "assignment-replay", SandboxID: "sandbox-a"}
	historical := accessLease(t, "lease-historical", "public-historical", core.AccessActive)
	latest := accessLease(t, "lease-latest", "public-latest", core.AccessActive)
	connection, err := core.NewConnection("connection-replay", assignment, latest.ID(), latest.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	profiles := &profileStoreStub{staged: map[string]string{historical.ID(): "historical-token"}}
	service := &Service{}

	_, err = service.recoverResult(context.Background(), profiles, core.ConnectionAccessResult{
		Connection: connection, Lease: historical, SecretRef: "secret-historical", ProfileAvailable: true,
	})

	require.ErrorIs(t, err, core.ErrConflict)
}

func TestRecoverResultRejectsCurrentLeaseTokenWhileNewerRotationIsPending(t *testing.T) {
	assignment := core.Assignment{ID: "assignment-replay-rotating", SandboxID: "sandbox-a"}
	current := accessLease(t, "lease-current-replay", "public-current-replay", core.AccessActive)
	pending := accessLease(t, "lease-pending-replay", "public-pending-replay", core.AccessConfiguring)
	connection, err := core.NewConnection("connection-replay-rotating", assignment, current.ID(), current.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	require.NoError(t, connection.BeginRotation(pending.ID(), pending.ExpiresAt()))
	profiles := &profileStoreStub{staged: map[string]string{current.ID(): "old-token"}}

	_, err = (&Service{}).recoverResult(context.Background(), profiles, core.ConnectionAccessResult{
		Connection: connection, Lease: current, SecretRef: "secret-current", ProfileAvailable: true,
	})

	require.ErrorIs(t, err, core.ErrConflict)
}

func accessLease(t *testing.T, id, publicKey string, state core.AccessLeaseState) core.AccessLease {
	t.Helper()
	lease, err := core.NewAccessLease(id, "sandbox-a", publicKey, id+"-fingerprint", 1, netip.MustParseAddr("10.250.0.42"), netip.MustParsePrefix("10.42.0.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	if state == core.AccessConfiguring || state == core.AccessActive {
		require.NoError(t, lease.BeginConfigure())
	}
	if state == core.AccessActive {
		require.NoError(t, lease.Activate("helper-"+id))
	}
	return lease
}

func connectionAwaitingPending(t *testing.T, assignment core.Assignment, pending core.AccessLease, state core.ConnectionState) (core.Connection, core.AccessLease) {
	t.Helper()
	connection, err := core.NewConnection("connection-"+string(state)+"-"+assignment.ID, assignment, pending.ID(), pending.ExpiresAt())
	require.NoError(t, err)
	if state == core.ConnectionConfiguring {
		return connection, core.AccessLease{}
	}
	oldLease := accessLease(t, "lease-current-"+assignment.ID, "public-current", core.AccessActive)
	connection, err = core.NewConnection(connection.ID, assignment, oldLease.ID(), oldLease.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	require.NoError(t, connection.BeginRotation(pending.ID(), pending.ExpiresAt()))
	return connection, oldLease
}

var _ core.CompetitionRepository = (*competitionStoreStub)(nil)
var _ core.AccessProfileStore = (*profileStoreStub)(nil)
var _ Ingress = (*ingressStub)(nil)
