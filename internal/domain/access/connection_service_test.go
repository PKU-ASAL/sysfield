package access

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/stretchr/testify/require"
)

type competitionStoreStub struct {
	assignments        map[string]competition.Assignment
	connections        map[string]Connection
	updateErr          error
	atomicPromotions   int
	promotionOldLease  string
	atomicCreates      int
	atomicUpdates      int
	operations         map[string]ConnectionAccessResult
	createCommitErr    error
	updateCommitErr    error
	operationLookupErr error
	operationLookups   int
	lookupErrAfter     int
	connectionCursors  []string
	compensatedLeases  []string
}

func (s *competitionStoreStub) GetAssignment(_ context.Context, id string) (competition.Assignment, error) {
	value, ok := s.assignments[id]
	if !ok {
		return competition.Assignment{}, sandbox.ErrNotFound
	}
	return value, nil
}

func (s *competitionStoreStub) GetAssignmentTarget(ctx context.Context, id string) (AssignmentTarget, error) {
	assignment, err := s.GetAssignment(ctx, id)
	return AssignmentTarget{ID: assignment.ID, SandboxID: assignment.SandboxID}, err
}
func (s *competitionStoreStub) GetConnection(_ context.Context, id string) (Connection, error) {
	value, ok := s.connections[id]
	if !ok {
		return Connection{}, sandbox.ErrNotFound
	}
	return value, nil
}
func (s *competitionStoreStub) GetConnectionByAssignment(_ context.Context, id string) (Connection, error) {
	for _, value := range s.connections {
		if value.AssignmentID == id {
			return value, nil
		}
	}
	return Connection{}, sandbox.ErrNotFound
}
func (s *competitionStoreStub) CreateConnection(_ context.Context, value Connection) error {
	s.connections[value.ID] = value
	return nil
}
func (s *competitionStoreStub) UpdateConnection(_ context.Context, value Connection, expected int64) error {
	if s.updateErr != nil {
		return s.updateErr
	}
	current := s.connections[value.ID]
	if current.Version != expected {
		return sandbox.ErrConflict
	}
	s.connections[value.ID] = value
	return nil
}
func (s *competitionStoreStub) PromoteConnectionWithLeaseRevoke(_ context.Context, value Connection, expected int64, oldLeaseID string) error {
	s.atomicPromotions++
	s.promotionOldLease = oldLeaseID
	return s.UpdateConnection(context.Background(), value, expected)
}
func (s *competitionStoreStub) CreateConnectionAccess(_ context.Context, request ConnectionAccessRequest) error {
	s.atomicCreates++
	if s.updateErr != nil {
		return s.updateErr
	}
	s.connections[request.Connection.ID] = request.Connection
	s.putOperation(request)
	return s.createCommitErr
}
func (s *competitionStoreStub) UpdateConnectionAccess(_ context.Context, request ConnectionAccessRequest, expected int64, _ string) error {
	s.atomicUpdates++
	if err := s.UpdateConnection(context.Background(), request.Connection, expected); err != nil {
		return err
	}
	s.putOperation(request)
	return s.updateCommitErr
}
func (s *competitionStoreStub) GetConnectionAccessOperation(_ context.Context, operation ConnectionOperationType, scope, key string, _ time.Time) (ConnectionAccessResult, error) {
	s.operationLookups++
	if s.operationLookupErr != nil && s.operationLookups > s.lookupErrAfter {
		return ConnectionAccessResult{}, s.operationLookupErr
	}
	result, ok := s.operations[string(operation)+":"+scope+":"+key]
	if !ok {
		return ConnectionAccessResult{}, sandbox.ErrNotFound
	}
	return result, nil
}
func (s *competitionStoreStub) putOperation(request ConnectionAccessRequest) {
	if request.Operation.Type == "" {
		return
	}
	if s.operations == nil {
		s.operations = map[string]ConnectionAccessResult{}
	}
	scope := request.Operation.ConnectionID
	if request.Operation.Type == ConnectionOperationCreate {
		scope = request.Operation.AssignmentID
	}
	s.operations[string(request.Operation.Type)+":"+scope+":"+request.Operation.IdempotencyKeyHash] = ConnectionAccessResult{Connection: request.Connection, Lease: request.Lease, SecretRef: request.Profile.SecretRef, ProfileAvailable: true}
}
func (s *competitionStoreStub) ListConnections(context.Context) ([]Connection, error) {
	values := make([]Connection, 0, len(s.connections))
	for _, value := range s.connections {
		values = append(values, value)
	}
	return values, nil
}
func (s *competitionStoreStub) ListConnectionsPage(_ context.Context, afterID string, limit int) ([]Connection, error) {
	s.connectionCursors = append(s.connectionCursors, afterID)
	values, _ := s.ListConnections(context.Background())
	sort.Slice(values, func(i, j int) bool { return values[i].ID < values[j].ID })
	out := make([]Connection, 0, limit)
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
func (s *competitionStoreStub) CompensateConnectionTimeout(_ context.Context, value Connection, expected int64, pendingLeaseID string) error {
	s.compensatedLeases = append(s.compensatedLeases, pendingLeaseID)
	return s.UpdateConnection(context.Background(), value, expected)
}
func (*competitionStoreStub) CreateTeam(context.Context, competition.Team) error { return nil }
func (*competitionStoreStub) GetTeamByTokenHash(context.Context, []byte) (competition.Team, error) {
	return competition.Team{}, sandbox.ErrNotFound
}
func (*competitionStoreStub) CreateChallenge(context.Context, competition.Challenge) error {
	return nil
}
func (*competitionStoreStub) CreateAssignment(context.Context, competition.Assignment) error {
	return nil
}
func (*competitionStoreStub) ListAssignments(context.Context) ([]competition.Assignment, error) {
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
	return "", sandbox.ErrNotFound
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
		return "", sandbox.ErrNotFound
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
	created AccessLease
	leases  map[string]AccessLease
	revoked []string
	gets    []string
	getErrs map[string]error
}

func (s *ingressStub) PrepareAsync(context.Context, string) (AccessLease, string, error) {
	return s.created, "wireguard-profile", nil
}

func (s *ingressStub) CreateAsync(context.Context, string) (AccessLease, string, error) {
	s.leases[s.created.ID()] = s.created
	return s.created, "wireguard-profile", nil
}
func (s *ingressStub) RevokeAsync(_ context.Context, id string) (AccessLease, error) {
	s.revoked = append(s.revoked, id)
	lease := s.leases[id]
	if lease.State() != AccessRevoked && lease.State() != AccessRevoking {
		if err := lease.BeginRevoke(); err != nil {
			return lease, err
		}
		s.leases[id] = lease
	}
	return lease, nil
}
func (s *ingressStub) GetAccessLease(_ context.Context, id string) (AccessLease, error) {
	s.gets = append(s.gets, id)
	if err := s.getErrs[id]; err != nil {
		return AccessLease{}, err
	}
	lease, ok := s.leases[id]
	if !ok {
		return AccessLease{}, sandbox.ErrNotFound
	}
	return lease, nil
}

func TestCreateAtomicallyOwnsPreparedLeaseBeforeApplyIntent(t *testing.T) {
	assignment := competition.Assignment{ID: "assignment-create", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
	lease := accessLease(t, "lease-create", "public-create", AccessConfiguring)
	store := &competitionStoreStub{assignments: map[string]competition.Assignment{assignment.ID: assignment}, connections: map[string]Connection{}}
	profiles := &profileStoreStub{values: map[string]string{}}
	ingress := &ingressStub{created: lease, leases: map[string]AccessLease{}}
	service := &ConnectionService{Store: store, Profiles: profiles, Ingress: ingress}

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
	operationKey := string(ConnectionOperationCreate) + ":" + assignment.ID + ":" + keyHash
	consumed := store.operations[operationKey]
	consumed.ProfileAvailable = false
	store.operations[operationKey] = consumed
	_, err = service.Create(context.Background(), assignment.ID, "create-request-a")
	require.ErrorIs(t, err, sandbox.ErrConflict, "idempotent recovery must not reissue a consumed profile token")
}

func TestCreateRecoversAmbiguousCommitWithoutDeletingCommittedProfileSecret(t *testing.T) {
	assignment := competition.Assignment{ID: "assignment-ambiguous-create", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
	lease := accessLease(t, "lease-ambiguous-create", "public-ambiguous-create", AccessConfiguring)
	store := &competitionStoreStub{
		assignments:     map[string]competition.Assignment{assignment.ID: assignment},
		connections:     map[string]Connection{},
		createCommitErr: context.DeadlineExceeded,
	}
	profiles := &profileStoreStub{values: map[string]string{}}
	service := &ConnectionService{Store: store, Profiles: profiles, Ingress: &ingressStub{created: lease, leases: map[string]AccessLease{}}}

	result, err := service.Create(context.Background(), assignment.ID, "ambiguous-create")
	require.NoError(t, err)
	require.Equal(t, lease.ID(), result.Lease.ID())
	require.NotEmpty(t, result.Token)
	require.Empty(t, profiles.deleted, "the operation references this staged secret, so an ambiguous commit must preserve it")
}

func TestCreatePreservesStagedSecretWhenAmbiguousCommitLookupFails(t *testing.T) {
	assignment := competition.Assignment{ID: "assignment-lookup-failure", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
	lease := accessLease(t, "lease-lookup-failure", "public-lookup-failure", AccessConfiguring)
	lookupErr := errors.New("operation lookup unavailable")
	store := &competitionStoreStub{
		assignments:        map[string]competition.Assignment{assignment.ID: assignment},
		connections:        map[string]Connection{},
		createCommitErr:    context.DeadlineExceeded,
		operationLookupErr: lookupErr,
		lookupErrAfter:     1,
	}
	profiles := &profileStoreStub{values: map[string]string{}}
	service := &ConnectionService{Store: store, Profiles: profiles, Ingress: &ingressStub{created: lease, leases: map[string]AccessLease{}}}

	_, err := service.Create(context.Background(), assignment.ID, "lookup-failure")
	require.ErrorIs(t, err, lookupErr)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Empty(t, profiles.deleted, "unknown commit status must preserve the encrypted staged secret")
}

func TestRotatePromotesActiveReplacementBeforeRevokingOldLease(t *testing.T) {
	assignment := competition.Assignment{ID: "assignment-a", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
	oldLease := accessLease(t, "lease-old", "public-old", AccessActive)
	newLease := accessLease(t, "lease-new", "public-new", AccessConfiguring)
	connection, err := NewConnection("connection-a", assignment.ID, assignment.SandboxID, oldLease.ID(), oldLease.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	store := &competitionStoreStub{assignments: map[string]competition.Assignment{assignment.ID: assignment}, connections: map[string]Connection{connection.ID: connection}}
	ingress := &ingressStub{created: newLease, leases: map[string]AccessLease{oldLease.ID(): oldLease}}
	service := &ConnectionService{Store: store, Profiles: &profileStoreStub{values: map[string]string{}}, Ingress: ingress}

	result, err := service.Rotate(context.Background(), connection.ID, "rotate-a")
	require.NoError(t, err)
	require.Equal(t, ConnectionRotating, result.Connection.State)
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
	require.Equal(t, ConnectionActive, current.State)
	require.Equal(t, newLease.ID(), current.CurrentLeaseID)
	require.Equal(t, assignment.SandboxID, current.SandboxID)
	require.Equal(t, oldLease.ID(), store.promotionOldLease)
	require.Empty(t, ingress.revoked)
}

func TestRotateRecoversAmbiguousCommitWithoutDeletingCommittedProfileSecret(t *testing.T) {
	assignment := competition.Assignment{ID: "assignment-ambiguous-rotate", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
	oldLease := accessLease(t, "lease-ambiguous-old", "public-ambiguous-old", AccessActive)
	newLease := accessLease(t, "lease-ambiguous-new", "public-ambiguous-new", AccessConfiguring)
	connection, err := NewConnection("connection-ambiguous-rotate", assignment.ID, assignment.SandboxID, oldLease.ID(), oldLease.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	store := &competitionStoreStub{
		assignments:     map[string]competition.Assignment{assignment.ID: assignment},
		connections:     map[string]Connection{connection.ID: connection},
		updateCommitErr: context.DeadlineExceeded,
	}
	profiles := &profileStoreStub{values: map[string]string{}}
	service := &ConnectionService{Store: store, Profiles: profiles, Ingress: &ingressStub{created: newLease, leases: map[string]AccessLease{oldLease.ID(): oldLease}}}

	result, err := service.Rotate(context.Background(), connection.ID, "ambiguous-rotate")
	require.NoError(t, err)
	require.Equal(t, newLease.ID(), result.Lease.ID())
	require.NotEmpty(t, result.Token)
	require.Empty(t, profiles.deleted, "the operation references this staged secret, so an ambiguous commit must preserve it")
}

func TestReconcileAtomicallyPromotesReplacementAndRequestsOldLeaseRevoke(t *testing.T) {
	assignment := competition.Assignment{ID: "assignment-a", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
	oldLease := accessLease(t, "lease-old-atomic", "public-old-atomic", AccessActive)
	newLease := accessLease(t, "lease-new-atomic", "public-new-atomic", AccessActive)
	connection, err := NewConnection("connection-atomic", assignment.ID, assignment.SandboxID, oldLease.ID(), oldLease.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	require.NoError(t, connection.BeginRotation(newLease.ID(), newLease.ExpiresAt()))
	store := &competitionStoreStub{
		assignments: map[string]competition.Assignment{assignment.ID: assignment},
		connections: map[string]Connection{connection.ID: connection},
	}
	ingress := &ingressStub{leases: map[string]AccessLease{oldLease.ID(): oldLease, newLease.ID(): newLease}}
	service := &ConnectionService{Store: store, Profiles: &profileStoreStub{values: map[string]string{}}, Ingress: ingress}

	count, err := service.Reconcile(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, count)
	require.Equal(t, 1, store.atomicPromotions)
	require.Equal(t, oldLease.ID(), store.promotionOldLease)
	require.Empty(t, ingress.revoked, "the old lease revoke must be durable before the connection forgets its ID")
}

func TestRotateConflictDurablyRevokesLosingReplacement(t *testing.T) {
	assignment := competition.Assignment{ID: "assignment-a", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
	oldLease := accessLease(t, "lease-old", "public-old", AccessActive)
	newLease := accessLease(t, "lease-loser", "public-loser", AccessConfiguring)
	connection, err := NewConnection("connection-a", assignment.ID, assignment.SandboxID, oldLease.ID(), oldLease.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	store := &competitionStoreStub{assignments: map[string]competition.Assignment{assignment.ID: assignment}, connections: map[string]Connection{connection.ID: connection}, updateErr: sandbox.ErrConflict}
	ingress := &ingressStub{created: newLease, leases: map[string]AccessLease{oldLease.ID(): oldLease}}
	profiles := &profileStoreStub{values: map[string]string{}}
	service := &ConnectionService{Store: store, Profiles: profiles, Ingress: ingress}

	_, err = service.Rotate(context.Background(), connection.ID, "rotate-conflict")
	require.ErrorIs(t, err, sandbox.ErrConflict)
	require.Empty(t, ingress.revoked, "a rolled-back prepared lease was never persisted or made applicable")
	require.Empty(t, profiles.discarded, "profile metadata was part of the rolled-back transaction")
}

func TestRetryReplacesFailedPendingLeaseWithoutChangingSandbox(t *testing.T) {
	assignment := competition.Assignment{ID: "assignment-a", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
	failedLease := accessLease(t, "lease-failed", "public-failed", AccessConfiguring)
	require.NoError(t, failedLease.Fail())
	replacement := accessLease(t, "lease-replacement", "public-replacement", AccessConfiguring)
	now := time.Now().UTC()
	connection, err := RehydrateConnection(Connection{ID: "connection-a", AssignmentID: assignment.ID, SandboxID: assignment.SandboxID, PendingLeaseID: failedLease.ID(), State: ConnectionFailed, ExpiresAt: now.Add(time.Hour), Version: 3, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	store := &competitionStoreStub{assignments: map[string]competition.Assignment{assignment.ID: assignment}, connections: map[string]Connection{connection.ID: connection}}
	ingress := &ingressStub{created: replacement, leases: map[string]AccessLease{failedLease.ID(): failedLease}}
	service := &ConnectionService{Store: store, Profiles: &profileStoreStub{values: map[string]string{}}, Ingress: ingress}

	result, err := service.Retry(context.Background(), connection.ID, "retry-a")
	require.NoError(t, err)
	require.Equal(t, ConnectionConfiguring, result.Connection.State)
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
	operationKey := string(ConnectionOperationRetry) + ":" + connection.ID + ":" + keyHash
	consumed := store.operations[operationKey]
	consumed.ProfileAvailable = false
	store.operations[operationKey] = consumed
	_, err = service.Retry(context.Background(), connection.ID, "retry-a")
	require.ErrorIs(t, err, sandbox.ErrConflict)
}

func TestRetryRecoversAmbiguousCommitWithoutDeletingCommittedProfileSecret(t *testing.T) {
	assignment := competition.Assignment{ID: "assignment-ambiguous-retry", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
	failedLease := accessLease(t, "lease-ambiguous-failed", "public-ambiguous-failed", AccessConfiguring)
	require.NoError(t, failedLease.Fail())
	replacement := accessLease(t, "lease-ambiguous-retry", "public-ambiguous-retry", AccessConfiguring)
	now := time.Now().UTC()
	connection, err := RehydrateConnection(Connection{ID: "connection-ambiguous-retry", AssignmentID: assignment.ID, SandboxID: assignment.SandboxID, PendingLeaseID: failedLease.ID(), State: ConnectionFailed, ExpiresAt: now.Add(time.Hour), Version: 3, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	store := &competitionStoreStub{
		assignments:     map[string]competition.Assignment{assignment.ID: assignment},
		connections:     map[string]Connection{connection.ID: connection},
		updateCommitErr: context.DeadlineExceeded,
	}
	profiles := &profileStoreStub{values: map[string]string{}}
	service := &ConnectionService{Store: store, Profiles: profiles, Ingress: &ingressStub{created: replacement, leases: map[string]AccessLease{failedLease.ID(): failedLease}}}

	result, err := service.Retry(context.Background(), connection.ID, "ambiguous-retry")
	require.NoError(t, err)
	require.Equal(t, replacement.ID(), result.Lease.ID())
	require.NotEmpty(t, result.Token)
	require.Empty(t, profiles.deleted)
}

func TestReconcileMarksConnectionFailedWhenCurrentLeaseIsNotActive(t *testing.T) {
	assignment := competition.Assignment{ID: "assignment-a", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
	lease := accessLease(t, "lease-current", "public-current", AccessActive)
	require.NoError(t, lease.BeginRevoke())
	require.NoError(t, lease.Revoke())
	connection, err := NewConnection("connection-a", assignment.ID, assignment.SandboxID, lease.ID(), lease.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	store := &competitionStoreStub{assignments: map[string]competition.Assignment{assignment.ID: assignment}, connections: map[string]Connection{connection.ID: connection}}
	ingress := &ingressStub{leases: map[string]AccessLease{lease.ID(): lease}}
	service := &ConnectionService{Store: store, Profiles: &profileStoreStub{values: map[string]string{}}, Ingress: ingress}

	count, err := service.Reconcile(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, count)
	require.Equal(t, ConnectionFailed, store.connections[connection.ID].State)
}

func TestReconcileMarksConfiguringAndRotatingConnectionsFailedAfterPendingCleanup(t *testing.T) {
	for _, state := range []ConnectionState{ConnectionConfiguring, ConnectionRotating} {
		t.Run(string(state), func(t *testing.T) {
			assignment := competition.Assignment{ID: "assignment-" + string(state), TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
			pending := accessLease(t, "lease-pending-"+string(state), "public-pending", AccessConfiguring)
			require.NoError(t, pending.BeginRevoke())
			require.NoError(t, pending.Revoke())
			connection, oldLease := connectionAwaitingPending(t, assignment, pending, state)
			store := &competitionStoreStub{assignments: map[string]competition.Assignment{assignment.ID: assignment}, connections: map[string]Connection{connection.ID: connection}}
			ingress := &ingressStub{leases: map[string]AccessLease{pending.ID(): pending}}
			if oldLease.ID() != "" {
				ingress.leases[oldLease.ID()] = oldLease
			}
			profiles := &profileStoreStub{values: map[string]string{}}
			service := &ConnectionService{Store: store, Profiles: profiles, Ingress: ingress}

			count, err := service.Reconcile(context.Background())
			require.NoError(t, err)
			require.Equal(t, 1, count)
			got := store.connections[connection.ID]
			wantState := ConnectionFailed
			wantPending := pending.ID()
			if state == ConnectionRotating {
				wantState = ConnectionActive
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
	for _, state := range []ConnectionState{ConnectionConfiguring, ConnectionRotating} {
		t.Run(string(state), func(t *testing.T) {
			assignment := competition.Assignment{ID: "assignment-wait-" + string(state), TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
			pending := accessLease(t, "lease-revoking-"+string(state), "public-pending", AccessConfiguring)
			require.NoError(t, pending.BeginRevoke())
			connection, oldLease := connectionAwaitingPending(t, assignment, pending, state)
			store := &competitionStoreStub{assignments: map[string]competition.Assignment{assignment.ID: assignment}, connections: map[string]Connection{connection.ID: connection}}
			ingress := &ingressStub{leases: map[string]AccessLease{pending.ID(): pending}}
			if oldLease.ID() != "" {
				ingress.leases[oldLease.ID()] = oldLease
			}
			profiles := &profileStoreStub{values: map[string]string{}}
			service := &ConnectionService{Store: store, Profiles: profiles, Ingress: ingress}

			count, err := service.Reconcile(context.Background())
			require.NoError(t, err)
			require.Zero(t, count)
			require.Equal(t, state, store.connections[connection.ID].State)
			require.Empty(t, profiles.discarded)
		})
	}
}

func TestRotateAfterFailedRotationCleanupPreservesSandboxAndCurrentLease(t *testing.T) {
	assignment := competition.Assignment{ID: "assignment-retry-cleanup", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
	pending := accessLease(t, "lease-cleaned", "public-cleaned", AccessConfiguring)
	require.NoError(t, pending.BeginRevoke())
	require.NoError(t, pending.Revoke())
	connection, oldLease := connectionAwaitingPending(t, assignment, pending, ConnectionRotating)
	store := &competitionStoreStub{assignments: map[string]competition.Assignment{assignment.ID: assignment}, connections: map[string]Connection{connection.ID: connection}}
	ingress := &ingressStub{leases: map[string]AccessLease{pending.ID(): pending, oldLease.ID(): oldLease}}
	service := &ConnectionService{Store: store, Profiles: &profileStoreStub{values: map[string]string{}}, Ingress: ingress}

	_, err := service.Reconcile(context.Background())
	require.NoError(t, err)
	replacement := accessLease(t, "lease-retry-cleanup", "public-retry", AccessConfiguring)
	ingress.created = replacement

	result, err := service.Rotate(context.Background(), connection.ID, "rotate-after-cleanup")
	require.NoError(t, err)
	require.Equal(t, ConnectionRotating, result.Connection.State)
	require.Equal(t, assignment.SandboxID, result.Connection.SandboxID)
	require.Equal(t, oldLease.ID(), result.Connection.CurrentLeaseID)
	require.Equal(t, replacement.ID(), result.Connection.PendingLeaseID)
}

func TestReconcileRepairsMissingLeaseRevokeForRevokingConnection(t *testing.T) {
	assignment := competition.Assignment{ID: "assignment-a", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"}
	lease := accessLease(t, "lease-revoke-repair", "public-revoke-repair", AccessActive)
	connection, err := NewConnection("connection-revoke-repair", assignment.ID, assignment.SandboxID, lease.ID(), lease.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	require.NoError(t, connection.BeginRevoke())
	store := &competitionStoreStub{assignments: map[string]competition.Assignment{assignment.ID: assignment}, connections: map[string]Connection{connection.ID: connection}}
	ingress := &ingressStub{leases: map[string]AccessLease{lease.ID(): lease}}
	service := &ConnectionService{Store: store, Profiles: &profileStoreStub{values: map[string]string{}}, Ingress: ingress}

	count, err := service.Reconcile(context.Background())
	require.NoError(t, err)
	require.Zero(t, count)
	require.Equal(t, []string{lease.ID()}, ingress.revoked)
	require.Equal(t, ConnectionRevoking, store.connections[connection.ID].State)
}

func TestReconcileContinuesAfterBadFirstConnectionAndTraversesEveryPage(t *testing.T) {
	now := time.Now().UTC()
	store := &competitionStoreStub{connections: map[string]Connection{}}
	ingress := &ingressStub{leases: map[string]AccessLease{}}
	for i := 0; i < 1001; i++ {
		assignment := competition.Assignment{ID: fmt.Sprintf("assignment-%04d", i), SandboxID: "sandbox-a"}
		lease := accessLease(t, fmt.Sprintf("lease-%04d", i), fmt.Sprintf("public-%04d", i), AccessActive)
		connection, err := NewConnection(fmt.Sprintf("connection-%04d", i), assignment.ID, assignment.SandboxID, lease.ID(), lease.ExpiresAt())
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
	service := &ConnectionService{Store: store, Profiles: &profileStoreStub{values: map[string]string{}}, Ingress: ingress, Now: func() time.Time { return now }}

	count, err := service.Reconcile(context.Background())

	require.ErrorIs(t, err, readErr)
	require.Equal(t, 1, count)
	require.Len(t, ingress.gets, 1001)
	require.Equal(t, []string{"", "connection-0999"}, store.connectionCursors)
	require.Equal(t, ConnectionFailed, store.connections["connection-1000"].State)
}

type nonAdvancingConnectionStore struct {
	*competitionStoreStub
	page []Connection
}

func (s *nonAdvancingConnectionStore) ListConnectionsPage(context.Context, string, int) ([]Connection, error) {
	return s.page, nil
}

func TestReconcileRejectsNonAdvancingConnectionCursor(t *testing.T) {
	assignment := competition.Assignment{ID: "assignment-cursor", SandboxID: "sandbox-a"}
	lease := accessLease(t, "lease-cursor", "public-cursor", AccessActive)
	connection, err := NewConnection("connection-cursor", assignment.ID, assignment.SandboxID, lease.ID(), lease.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	base := &competitionStoreStub{connections: map[string]Connection{connection.ID: connection}}
	store := &nonAdvancingConnectionStore{competitionStoreStub: base, page: make([]Connection, 1000)}
	for i := range store.page {
		store.page[i] = connection
	}
	service := &ConnectionService{Store: store, Profiles: &profileStoreStub{values: map[string]string{}}, Ingress: &ingressStub{leases: map[string]AccessLease{lease.ID(): lease}}}

	_, err = service.Reconcile(context.Background())

	require.ErrorContains(t, err, "cursor did not advance")
}

func TestReconcileCompensatesStalePendingConnectionAtomically(t *testing.T) {
	now := time.Now().UTC()
	for _, state := range []ConnectionState{ConnectionConfiguring, ConnectionRotating} {
		t.Run(string(state), func(t *testing.T) {
			assignment := competition.Assignment{ID: "assignment-" + string(state), SandboxID: "sandbox-a"}
			pending := accessLease(t, "pending-"+string(state), "public-pending-"+string(state), AccessConfiguring)
			connection, current := connectionAwaitingPending(t, assignment, pending, state)
			connection.UpdatedAt = now.Add(-10 * time.Minute)
			store := &competitionStoreStub{connections: map[string]Connection{connection.ID: connection}}
			ingress := &ingressStub{leases: map[string]AccessLease{pending.ID(): pending}}
			if current.ID() != "" {
				ingress.leases[current.ID()] = current
			}
			profiles := &profileStoreStub{values: map[string]string{}}
			service := &ConnectionService{Store: store, Profiles: profiles, Ingress: ingress, PendingTimeout: time.Minute, Now: func() time.Time { return now }}

			count, err := service.Reconcile(context.Background())

			require.NoError(t, err)
			require.Equal(t, 1, count)
			require.Equal(t, []string{pending.ID()}, store.compensatedLeases)
			got := store.connections[connection.ID]
			if state == ConnectionConfiguring {
				require.Equal(t, ConnectionFailed, got.State)
				require.Equal(t, pending.ID(), got.PendingLeaseID)
			} else {
				require.Equal(t, ConnectionActive, got.State)
				require.Equal(t, current.ID(), got.CurrentLeaseID)
				require.Empty(t, got.PendingLeaseID)
				require.Equal(t, current.ExpiresAt(), got.ExpiresAt)
			}
			require.Equal(t, []string{pending.ID()}, profiles.discarded)
		})
	}
}

func TestRecoverResultRejectsHistoricalLeaseDetachedFromLatestConnection(t *testing.T) {
	assignment := competition.Assignment{ID: "assignment-replay", SandboxID: "sandbox-a"}
	historical := accessLease(t, "lease-historical", "public-historical", AccessActive)
	latest := accessLease(t, "lease-latest", "public-latest", AccessActive)
	connection, err := NewConnection("connection-replay", assignment.ID, assignment.SandboxID, latest.ID(), latest.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	profiles := &profileStoreStub{staged: map[string]string{historical.ID(): "historical-token"}}
	service := &ConnectionService{}

	_, err = service.recoverResult(context.Background(), profiles, ConnectionAccessResult{
		Connection: connection, Lease: historical, SecretRef: "secret-historical", ProfileAvailable: true,
	})

	require.ErrorIs(t, err, sandbox.ErrConflict)
}

func TestRecoverResultRejectsCurrentLeaseTokenWhileNewerRotationIsPending(t *testing.T) {
	assignment := competition.Assignment{ID: "assignment-replay-rotating", SandboxID: "sandbox-a"}
	current := accessLease(t, "lease-current-replay", "public-current-replay", AccessActive)
	pending := accessLease(t, "lease-pending-replay", "public-pending-replay", AccessConfiguring)
	connection, err := NewConnection("connection-replay-rotating", assignment.ID, assignment.SandboxID, current.ID(), current.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	require.NoError(t, connection.BeginRotation(pending.ID(), pending.ExpiresAt()))
	profiles := &profileStoreStub{staged: map[string]string{current.ID(): "old-token"}}

	_, err = (&ConnectionService{}).recoverResult(context.Background(), profiles, ConnectionAccessResult{
		Connection: connection, Lease: current, SecretRef: "secret-current", ProfileAvailable: true,
	})

	require.ErrorIs(t, err, sandbox.ErrConflict)
}

func accessLease(t *testing.T, id, publicKey string, state AccessLeaseState) AccessLease {
	t.Helper()
	lease, err := NewAccessLease(id, "sandbox-a", publicKey, id+"-fingerprint", 1, netip.MustParseAddr("10.250.0.42"), netip.MustParsePrefix("10.42.0.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	if state == AccessConfiguring || state == AccessActive {
		require.NoError(t, lease.BeginConfigure())
	}
	if state == AccessActive {
		require.NoError(t, lease.Activate("helper-"+id))
	}
	return lease
}

func connectionAwaitingPending(t *testing.T, assignment competition.Assignment, pending AccessLease, state ConnectionState) (Connection, AccessLease) {
	t.Helper()
	connection, err := NewConnection("connection-"+string(state)+"-"+assignment.ID, assignment.ID, assignment.SandboxID, pending.ID(), pending.ExpiresAt())
	require.NoError(t, err)
	if state == ConnectionConfiguring {
		return connection, AccessLease{}
	}
	oldLease := accessLease(t, "lease-current-"+assignment.ID, "public-current", AccessActive)
	connection, err = NewConnection(connection.ID, assignment.ID, assignment.SandboxID, oldLease.ID(), oldLease.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	require.NoError(t, connection.BeginRotation(pending.ID(), pending.ExpiresAt()))
	return connection, oldLease
}

var _ ConnectionRepository = (*competitionStoreStub)(nil)
var _ AccessProfileStore = (*profileStoreStub)(nil)
var _ Ingress = (*ingressStub)(nil)
