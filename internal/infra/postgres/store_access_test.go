package postgres

import (
	"bytes"
	"context"
	"crypto/sha256"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/access"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/infra/secret"
	"github.com/stretchr/testify/require"
)

func TestAccessLeaseRoundTripReadsInetAsAddress(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("access-round-trip", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("access-round-trip-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))

	lease, err := access.NewAccessLease(
		"al-round-trip",
		box.ID(),
		"client-public-key",
		"client-key-fingerprint",
		box.Generation(),
		netip.MustParseAddr("10.250.0.109"),
		netip.MustParsePrefix("10.23.41.0/24"),
		time.Now().UTC().Add(time.Hour),
	)
	require.NoError(t, err)
	require.NoError(t, store.CreateAccessLease(ctx, lease))

	got, err := store.GetAccessLease(ctx, lease.ID())
	require.NoError(t, err)
	require.Equal(t, netip.MustParseAddr("10.250.0.109"), got.ClientAddress())
}

func TestAccessLeasesRejectDuplicateLiveClientAddress(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("access-address", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("access-address-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))

	newLease := func(id, publicKey string) access.AccessLease {
		lease, leaseErr := access.NewAccessLease(id, box.ID(), publicKey, id+"-fingerprint", box.Generation(), netip.MustParseAddr("10.250.0.42"), netip.MustParsePrefix("10.23.41.0/24"), time.Now().UTC().Add(time.Hour))
		require.NoError(t, leaseErr)
		require.NoError(t, lease.BeginConfigure())
		return lease
	}
	first := newLease("al-address-a", "public-key-a")
	require.NoError(t, store.CreateAccessLease(ctx, first))
	require.ErrorIs(t, store.CreateAccessLease(ctx, newLease("al-address-b", "public-key-b")), sandbox.ErrAlreadyExists)

	require.NoError(t, first.BeginRevoke())
	require.NoError(t, store.UpdateAccessLease(ctx, first, first.Version()-1))
	require.NoError(t, first.Revoke())
	require.NoError(t, store.UpdateAccessLease(ctx, first, first.Version()-1))
	require.NoError(t, store.CreateAccessLease(ctx, newLease("al-address-c", "public-key-c")))
}

func TestCreateAccessLeaseWithIntentIsAtomic(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("access-intent", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("access-intent-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))
	lease, err := access.NewAccessLease("al-intent", box.ID(), "public-key-intent", "fingerprint-intent", box.Generation(), netip.MustParseAddr("10.250.0.43"), netip.MustParsePrefix("10.23.42.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, lease.BeginConfigure())
	job := access.AccessJob{LeaseID: lease.ID(), SandboxID: box.ID(), Generation: box.Generation()}

	require.NoError(t, store.CreateAccessLeaseWithIntent(ctx, lease, job))
	count, err := store.CountJobIntentsForTest(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, count)

	duplicate := lease
	duplicateSnapshot := duplicate.Snapshot()
	duplicateSnapshot.ID = "al-intent-duplicate"
	duplicateSnapshot.ClientPublicKey = "public-key-intent-duplicate"
	duplicateSnapshot.KeyFingerprint = "fingerprint-intent-duplicate"
	duplicate, err = access.RehydrateAccessLease(duplicateSnapshot)
	require.NoError(t, err)
	require.ErrorIs(t, store.CreateAccessLeaseWithIntent(ctx, duplicate, job), sandbox.ErrAlreadyExists)
	_, err = store.GetAccessLease(ctx, duplicate.ID())
	require.ErrorIs(t, err, sandbox.ErrNotFound)
}

func TestCreateAccessLeaseProfileWithIntentCommitsAllThreeRecordsAtomically(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("access-profile-intent", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("access-profile-intent-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))
	newRequest := func(id, address string) access.AccessLeaseProfileRequest {
		lease, leaseErr := access.NewAccessLease(id, box.ID(), "public-"+id, "fingerprint-"+id, box.Generation(), netip.MustParseAddr(address), netip.MustParsePrefix("10.23.45.0/24"), time.Now().UTC().Add(time.Hour))
		require.NoError(t, leaseErr)
		require.NoError(t, lease.BeginConfigure())
		return access.AccessLeaseProfileRequest{
			Lease:   lease,
			Job:     access.AccessJob{LeaseID: lease.ID(), SandboxID: lease.SandboxID(), Generation: lease.SandboxGeneration()},
			Profile: access.AccessProfileMetadata{TokenHash: strings.Repeat("d", 64), SecretRef: id + ".secret", ExpiresAt: lease.ExpiresAt()},
		}
	}

	first := newRequest("al-profile-atomic", "10.250.0.47")
	require.NoError(t, store.CreateAccessLeaseProfileWithIntent(ctx, first))
	recovered, profile, available, err := store.GetAccessLeaseProfile(ctx, first.Lease.ID())
	require.NoError(t, err)
	require.True(t, available)
	require.Equal(t, first.Lease.ID(), recovered.ID())
	require.Equal(t, first.Profile.TokenHash, profile.TokenHash)
	require.Equal(t, first.Profile.SecretRef, profile.SecretRef)
	var intents int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, "access_apply:"+first.Lease.ID()).Scan(&intents))
	require.Equal(t, 1, intents)

	second := newRequest("al-profile-rollback", "10.250.0.48")
	require.ErrorIs(t, store.CreateAccessLeaseProfileWithIntent(ctx, second), sandbox.ErrAlreadyExists)
	_, err = store.GetAccessLease(ctx, second.Lease.ID())
	require.ErrorIs(t, err, sandbox.ErrNotFound)
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, "access_apply:"+second.Lease.ID()).Scan(&intents))
	require.Zero(t, intents)
}

func TestRequestAccessLeaseRevokeTransitionsAndRepairsIntentAtomically(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("access-revoke-intent", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("access-revoke-intent-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))
	lease, err := access.NewAccessLease("al-revoke-intent", box.ID(), "public-key-revoke", "fingerprint-revoke", box.Generation(), netip.MustParseAddr("10.250.0.46"), netip.MustParsePrefix("10.23.44.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, lease.BeginConfigure())
	require.NoError(t, lease.Activate("operation-revoke"))
	require.NoError(t, store.CreateAccessLease(ctx, lease))

	revoking, err := store.RequestAccessLeaseRevoke(ctx, lease.ID())
	require.NoError(t, err)
	require.Equal(t, access.AccessRevoking, revoking.State())
	var intents int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, "access_revoke:"+lease.ID()).Scan(&intents))
	require.Equal(t, 1, intents)

	_, err = store.Pool().Exec(ctx, `DELETE FROM job_intents WHERE job_key=$1`, "access_revoke:"+lease.ID())
	require.NoError(t, err)
	repaired, err := store.RequestAccessLeaseRevoke(ctx, lease.ID())
	require.NoError(t, err)
	require.Equal(t, access.AccessRevoking, repaired.State())
	require.Equal(t, revoking.Version(), repaired.Version())
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, "access_revoke:"+lease.ID()).Scan(&intents))
	require.Equal(t, 1, intents)

	require.NoError(t, repaired.Revoke())
	require.NoError(t, store.UpdateAccessLease(ctx, repaired, repaired.Version()-1))
	_, err = store.Pool().Exec(ctx, `DELETE FROM job_intents WHERE job_key=$1`, "access_revoke:"+lease.ID())
	require.NoError(t, err)
	revoked, err := store.RequestAccessLeaseRevoke(ctx, lease.ID())
	require.NoError(t, err)
	require.Equal(t, access.AccessRevoked, revoked.State())
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, "access_revoke:"+lease.ID()).Scan(&intents))
	require.Equal(t, 1, intents)
}

func TestRequestAccessLeaseRevokeRedispatchesFailedAttempt(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("access-revoke-retry", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("access-revoke-retry-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))
	lease, err := access.NewAccessLease("al-revoke-retry", box.ID(), "public-key-retry", "fingerprint-retry", box.Generation(), netip.MustParseAddr("10.250.0.49"), netip.MustParsePrefix("10.23.46.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, lease.BeginConfigure())
	require.NoError(t, lease.Activate("operation-retry"))
	require.NoError(t, store.CreateAccessLease(ctx, lease))

	revoking, err := store.RequestAccessLeaseRevoke(ctx, lease.ID())
	require.NoError(t, err)
	_, err = store.Pool().Exec(ctx, `UPDATE job_intents SET dispatched_at=now() WHERE job_key=$1`, "access_revoke:"+lease.ID())
	require.NoError(t, err)
	require.NoError(t, revoking.Fail())
	require.NoError(t, store.UpdateAccessLease(ctx, revoking, revoking.Version()-1))

	retried, err := store.RequestAccessLeaseRevoke(ctx, lease.ID())
	require.NoError(t, err)
	require.Equal(t, access.AccessRevoking, retried.State())
	var dispatchedAt *time.Time
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT dispatched_at FROM job_intents WHERE job_key=$1`, "access_revoke:"+lease.ID()).Scan(&dispatchedAt))
	require.Nil(t, dispatchedAt, "retry must make the durable intent dispatchable again")
}

func TestPutAccessRevokeIntentRedispatchesCompletedIntent(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	const leaseID = "lease-stale-compensation"
	require.NoError(t, store.PutAccessRevokeIntent(ctx, leaseID))
	_, err := store.Pool().Exec(ctx, `UPDATE job_intents SET dispatched_at=now() WHERE job_key=$1`, "access_revoke:"+leaseID)
	require.NoError(t, err)

	require.NoError(t, store.PutAccessRevokeIntent(ctx, leaseID))

	var dispatchedAt *time.Time
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT dispatched_at FROM job_intents WHERE job_key=$1`, "access_revoke:"+leaseID).Scan(&dispatchedAt))
	require.Nil(t, dispatchedAt)
}

func TestPromoteConnectionWithLeaseRevokeIsAtomic(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("connection-promotion", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("connection-promotion-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))
	hash := sha256.Sum256([]byte("promotion-team-token"))
	require.NoError(t, store.CreateTeam(ctx, competition.Team{ID: "promotion-team", Name: "Promotion Team", TokenHash: hash[:]}))
	require.NoError(t, store.CreateChallenge(ctx, competition.Challenge{ID: "promotion-challenge", Name: "Promotion Challenge", RevisionID: revision.ID}))
	require.NoError(t, store.CreateAssignment(ctx, competition.Assignment{ID: "promotion-assignment", TeamID: "promotion-team", ChallengeID: "promotion-challenge", SandboxID: box.ID()}))
	assignment, err := store.GetAssignment(ctx, "promotion-assignment")
	require.NoError(t, err)
	newActiveLease := func(id, publicKey string, address netip.Addr) access.AccessLease {
		created, createErr := access.NewAccessLease(id, box.ID(), publicKey, id+"-fingerprint", box.Generation(), address, netip.MustParsePrefix("10.23.45.0/24"), time.Now().UTC().Add(time.Hour))
		require.NoError(t, createErr)
		require.NoError(t, created.BeginConfigure())
		require.NoError(t, created.Activate("operation-"+id))
		require.NoError(t, store.CreateAccessLease(ctx, created))
		return created
	}
	oldLease := newActiveLease("al-promotion-old", "public-promotion-old", netip.MustParseAddr("10.250.0.47"))
	newLease := newActiveLease("al-promotion-new", "public-promotion-new", netip.MustParseAddr("10.250.0.48"))
	connection, err := access.NewConnection("conn-promotion", assignment.ID, assignment.SandboxID, oldLease.ID(), oldLease.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	require.NoError(t, connection.BeginRotation(newLease.ID(), newLease.ExpiresAt()))
	require.NoError(t, store.CreateConnection(ctx, connection))
	expected := connection.Version
	oldID, err := connection.PromotePending()
	require.NoError(t, err)
	require.Equal(t, oldLease.ID(), oldID)

	require.ErrorIs(t, store.PromoteConnectionWithLeaseRevoke(ctx, connection, expected-1, oldID), sandbox.ErrConflict)
	unchanged, err := store.GetConnection(ctx, connection.ID)
	require.NoError(t, err)
	require.Equal(t, access.ConnectionRotating, unchanged.State)
	oldUnchanged, err := store.GetAccessLease(ctx, oldID)
	require.NoError(t, err)
	require.Equal(t, access.AccessActive, oldUnchanged.State())
	var intents int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, "access_revoke:"+oldID).Scan(&intents))
	require.Zero(t, intents)

	require.NoError(t, store.PromoteConnectionWithLeaseRevoke(ctx, connection, expected, oldID))
	got, err := store.GetConnection(ctx, connection.ID)
	require.NoError(t, err)
	require.Equal(t, access.ConnectionActive, got.State)
	require.Equal(t, newLease.ID(), got.CurrentLeaseID)
	oldGot, err := store.GetAccessLease(ctx, oldID)
	require.NoError(t, err)
	require.Equal(t, access.AccessRevoking, oldGot.State())
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, "access_revoke:"+oldID).Scan(&intents))
	require.Equal(t, 1, intents)
}

func TestCreateConnectionAccessOwnsLeaseProfileAndIntentAtomically(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	assignment, box := competitionAssignmentFixture(t, store, "atomic-create")
	lease := configuringAccessLease(t, "al-atomic-create", box, "10.250.0.61")
	connection, err := access.NewConnection("conn-atomic-create", assignment.ID, assignment.SandboxID, lease.ID(), lease.ExpiresAt())
	require.NoError(t, err)
	request := connectionAccessRequestFixture(connection, lease, access.ConnectionOperation{Type: access.ConnectionOperationCreate, AssignmentID: assignment.ID, ConnectionID: connection.ID, LeaseID: lease.ID(), IdempotencyKeyHash: strings.Repeat("a", 64)})

	require.NoError(t, store.CreateConnectionAccess(ctx, request))
	got, err := store.GetConnection(ctx, connection.ID)
	require.NoError(t, err)
	require.Equal(t, lease.ID(), got.PendingLeaseID)
	_, err = store.GetAccessLease(ctx, lease.ID())
	require.NoError(t, err)
	var intents, profiles int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, "access_apply:"+lease.ID()).Scan(&intents))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM access_profiles WHERE lease_id=$1`, lease.ID()).Scan(&profiles))
	require.Equal(t, 1, intents)
	require.Equal(t, 1, profiles)
	_, err = store.Pool().Exec(ctx, `INSERT INTO access_profiles(token_hash,lease_id,legacy_profile,secret_ref,expires_at,created_at) VALUES($1,$2,'',$3,$4,now()+interval '1 second')`, strings.Repeat("d", 64), lease.ID(), "unrelated.secret", time.Now().UTC().Add(time.Minute))
	require.NoError(t, err)

	recovered, err := store.GetConnectionAccessOperation(ctx, access.ConnectionOperationCreate, assignment.ID, strings.Repeat("a", 64), time.Now().UTC())
	require.NoError(t, err)
	require.Equal(t, connection.ID, recovered.Connection.ID)
	require.Equal(t, lease.ID(), recovered.Lease.ID())
	require.True(t, recovered.ProfileAvailable)
	require.Equal(t, "atomic.secret", recovered.SecretRef)
}

func TestConnectionOperationSurvivesProfileDiscard(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	assignment, box := competitionAssignmentFixture(t, store, "operation-profile-lifecycle")
	lease := configuringAccessLease(t, "al-operation-profile-lifecycle", box, "10.250.0.66")
	connection, err := access.NewConnection("conn-operation-profile-lifecycle", assignment.ID, assignment.SandboxID, lease.ID(), lease.ExpiresAt())
	require.NoError(t, err)
	keyHash := strings.Repeat("e", 64)
	request := connectionAccessRequestFixture(connection, lease, access.ConnectionOperation{
		Type: access.ConnectionOperationCreate, AssignmentID: assignment.ID, ConnectionID: connection.ID,
		LeaseID: lease.ID(), IdempotencyKeyHash: keyHash,
	})
	require.NoError(t, store.CreateConnectionAccess(ctx, request))

	require.NoError(t, store.QueueAccessProfileCleanupsForLease(ctx, lease.ID()))
	cleanups, err := store.ListAccessProfileCleanups(ctx, "", 100)
	require.NoError(t, err)
	require.Equal(t, []access.AccessProfileCleanup{{LeaseID: lease.ID(), SecretRef: "atomic.secret"}}, cleanups)
	require.NoError(t, store.CompleteAccessProfileCleanup(ctx, cleanups[0]))
	var profiles, operations int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM access_profiles WHERE lease_id=$1`, lease.ID()).Scan(&profiles))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM connection_operations WHERE lease_id=$1`, lease.ID()).Scan(&operations))
	require.Zero(t, profiles)
	require.Equal(t, 1, operations, "idempotency history must outlive the one-time profile")

	recovered, err := store.GetConnectionAccessOperation(ctx, access.ConnectionOperationCreate, assignment.ID, keyHash, time.Now().UTC())
	require.NoError(t, err)
	require.False(t, recovered.ProfileAvailable)
}

func TestConnectionOperationRejectsReplayAfterHistoricalLeaseIsReplaced(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	assignment, box := competitionAssignmentFixture(t, store, "historical-replay")
	historical := configuringAccessLease(t, "al-historical-replay", box, "10.250.0.69")
	connection, err := access.NewConnection("conn-historical-replay", assignment.ID, assignment.SandboxID, historical.ID(), historical.ExpiresAt())
	require.NoError(t, err)
	keyHash := strings.Repeat("9", 64)
	request := connectionAccessRequestFixture(connection, historical, access.ConnectionOperation{
		Type: access.ConnectionOperationCreate, AssignmentID: assignment.ID, ConnectionID: connection.ID,
		LeaseID: historical.ID(), IdempotencyKeyHash: keyHash,
	})
	require.NoError(t, store.CreateConnectionAccess(ctx, request))

	historicalExpected := historical.Version()
	require.NoError(t, historical.Activate("historical-operation"))
	require.NoError(t, store.UpdateAccessLease(ctx, historical, historicalExpected))
	connectionExpected := connection.Version
	_, err = connection.PromotePending()
	require.NoError(t, err)
	require.NoError(t, store.UpdateConnection(ctx, connection, connectionExpected))
	replacement := configuringAccessLease(t, "al-replay-replacement", box, "10.250.0.70")
	require.NoError(t, replacement.Activate("replacement-operation"))
	require.NoError(t, store.CreateAccessLease(ctx, replacement))
	connectionExpected = connection.Version
	require.NoError(t, connection.BeginRotation(replacement.ID(), replacement.ExpiresAt()))
	require.NoError(t, store.UpdateConnection(ctx, connection, connectionExpected))
	connectionExpected = connection.Version
	oldID, err := connection.PromotePending()
	require.NoError(t, err)
	require.NoError(t, store.PromoteConnectionWithLeaseRevoke(ctx, connection, connectionExpected, oldID))

	_, err = store.GetConnectionAccessOperation(ctx, access.ConnectionOperationCreate, assignment.ID, keyHash, time.Now().UTC())
	require.ErrorIs(t, err, sandbox.ErrConflict)
}

func TestUpdateConnectionAccessRollsBackPreparedAccessOnConflict(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	assignment, box := competitionAssignmentFixture(t, store, "atomic-rotate")
	oldLease := configuringAccessLease(t, "al-atomic-old", box, "10.250.0.62")
	require.NoError(t, oldLease.Activate("old-operation"))
	require.NoError(t, store.CreateAccessLease(ctx, oldLease))
	connection, err := access.NewConnection("conn-atomic-rotate", assignment.ID, assignment.SandboxID, oldLease.ID(), oldLease.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	require.NoError(t, store.CreateConnection(ctx, connection))
	newLease := configuringAccessLease(t, "al-atomic-new", box, "10.250.0.63")
	expected := connection.Version
	require.NoError(t, connection.BeginRotation(newLease.ID(), newLease.ExpiresAt()))
	request := connectionAccessRequestFixture(connection, newLease, access.ConnectionOperation{Type: access.ConnectionOperationRotate, AssignmentID: assignment.ID, ConnectionID: connection.ID, LeaseID: newLease.ID(), IdempotencyKeyHash: strings.Repeat("b", 64)})

	require.ErrorIs(t, store.UpdateConnectionAccess(ctx, request, expected+99, ""), sandbox.ErrConflict)
	_, err = store.GetAccessLease(ctx, newLease.ID())
	require.ErrorIs(t, err, sandbox.ErrNotFound)
	var intents, profiles, operations int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, "access_apply:"+newLease.ID()).Scan(&intents))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM access_profiles WHERE lease_id=$1`, newLease.ID()).Scan(&profiles))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM connection_operations WHERE lease_id=$1`, newLease.ID()).Scan(&operations))
	require.Zero(t, intents)
	require.Zero(t, profiles)
	require.Zero(t, operations)

	require.NoError(t, store.UpdateConnectionAccess(ctx, request, expected, ""))
	owned, err := store.GetConnection(ctx, connection.ID)
	require.NoError(t, err)
	require.Equal(t, newLease.ID(), owned.PendingLeaseID)
	_, err = store.GetAccessLease(ctx, newLease.ID())
	require.NoError(t, err)
	recovered, err := store.GetConnectionAccessOperation(ctx, access.ConnectionOperationRotate, connection.ID, strings.Repeat("b", 64), time.Now().UTC())
	require.NoError(t, err)
	require.Equal(t, newLease.ID(), recovered.Lease.ID())
	require.True(t, recovered.ProfileAvailable)
}

func TestRetryConnectionAccessAtomicallyOwnsReplacementAndRevokesOldPending(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	assignment, box := competitionAssignmentFixture(t, store, "atomic-retry")
	oldLease := configuringAccessLease(t, "al-retry-old", box, "10.250.0.64")
	require.NoError(t, oldLease.Fail())
	require.NoError(t, store.CreateAccessLease(ctx, oldLease))
	connection, err := access.NewConnection("conn-atomic-retry", assignment.ID, assignment.SandboxID, oldLease.ID(), oldLease.ExpiresAt())
	require.NoError(t, err)
	connection.MarkFailed()
	require.NoError(t, store.CreateConnection(ctx, connection))
	newLease := configuringAccessLease(t, "al-retry-new", box, "10.250.0.65")
	expected := connection.Version
	oldPending, err := connection.Retry(newLease.ID(), newLease.ExpiresAt())
	require.NoError(t, err)
	keyHash := strings.Repeat("f", 64)
	request := connectionAccessRequestFixture(connection, newLease, access.ConnectionOperation{
		Type: access.ConnectionOperationRetry, AssignmentID: assignment.ID, ConnectionID: connection.ID,
		LeaseID: newLease.ID(), IdempotencyKeyHash: keyHash,
	})

	require.NoError(t, store.UpdateConnectionAccess(ctx, request, expected, oldPending))
	owned, err := store.GetConnection(ctx, connection.ID)
	require.NoError(t, err)
	require.Equal(t, newLease.ID(), owned.PendingLeaseID)
	oldGot, err := store.GetAccessLease(ctx, oldLease.ID())
	require.NoError(t, err)
	require.Equal(t, access.AccessRevoking, oldGot.State())
	var applyIntents, revokeIntents int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, "access_apply:"+newLease.ID()).Scan(&applyIntents))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, "access_revoke:"+oldLease.ID()).Scan(&revokeIntents))
	require.Equal(t, 1, applyIntents)
	require.Equal(t, 1, revokeIntents)
	recovered, err := store.GetConnectionAccessOperation(ctx, access.ConnectionOperationRetry, connection.ID, keyHash, time.Now().UTC())
	require.NoError(t, err)
	require.Equal(t, newLease.ID(), recovered.Lease.ID())
	require.True(t, recovered.ProfileAvailable)
}

func TestCompensateConnectionTimeoutAtomicallyPreservesCurrentAndRevokesPending(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	assignment, box := competitionAssignmentFixture(t, store, "timeout-rotation")
	current := configuringAccessLease(t, "al-timeout-current", box, "10.250.0.67")
	require.NoError(t, current.Activate("current-operation"))
	require.NoError(t, store.CreateAccessLease(ctx, current))
	pending := configuringAccessLease(t, "al-timeout-pending", box, "10.250.0.68")
	require.NoError(t, store.CreateAccessLease(ctx, pending))
	require.NoError(t, store.PutAccessProfileRecord(ctx, "timeout-token", pending.ID(), "timeout.secret", time.Now().UTC().Add(time.Hour)))
	connection, err := access.NewConnection("conn-timeout-rotation", assignment.ID, assignment.SandboxID, current.ID(), current.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	require.NoError(t, connection.BeginRotation(pending.ID(), pending.ExpiresAt()))
	require.NoError(t, store.CreateConnection(ctx, connection))
	expected := connection.Version
	revokedID, err := connection.CompensatePendingTimeout(current.ExpiresAt())
	require.NoError(t, err)
	require.Equal(t, pending.ID(), revokedID)

	require.ErrorIs(t, store.CompensateConnectionTimeout(ctx, connection, expected+1, pending.ID()), sandbox.ErrConflict)
	unchanged, err := store.GetConnection(ctx, connection.ID)
	require.NoError(t, err)
	require.Equal(t, access.ConnectionRotating, unchanged.State)
	pendingUnchanged, err := store.GetAccessLease(ctx, pending.ID())
	require.NoError(t, err)
	require.Equal(t, access.AccessConfiguring, pendingUnchanged.State())

	require.NoError(t, store.CompensateConnectionTimeout(ctx, connection, expected, pending.ID()))
	got, err := store.GetConnection(ctx, connection.ID)
	require.NoError(t, err)
	require.Equal(t, access.ConnectionActive, got.State)
	require.Equal(t, current.ID(), got.CurrentLeaseID)
	require.Empty(t, got.PendingLeaseID)
	require.WithinDuration(t, current.ExpiresAt(), got.ExpiresAt, time.Microsecond)
	pendingGot, err := store.GetAccessLease(ctx, pending.ID())
	require.NoError(t, err)
	require.Equal(t, access.AccessRevoking, pendingGot.State())
	var intents int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, "access_revoke:"+pending.ID()).Scan(&intents))
	require.Equal(t, 1, intents)
	var cleanups int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM access_profile_cleanups WHERE lease_id=$1`, pending.ID()).Scan(&cleanups))
	require.Equal(t, 1, cleanups)
}

func competitionAssignmentFixture(t *testing.T, store *Store, prefix string) (competition.Assignment, sandbox.Sandbox) {
	t.Helper()
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision(prefix, "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox(prefix+"-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))
	hash := sha256.Sum256([]byte(prefix + "-token"))
	require.NoError(t, store.CreateTeam(ctx, competition.Team{ID: prefix + "-team", Name: prefix + " Team", TokenHash: hash[:]}))
	require.NoError(t, store.CreateChallenge(ctx, competition.Challenge{ID: prefix + "-challenge", Name: prefix + " Challenge", RevisionID: revision.ID}))
	require.NoError(t, store.CreateAssignment(ctx, competition.Assignment{ID: prefix + "-assignment", TeamID: prefix + "-team", ChallengeID: prefix + "-challenge", SandboxID: box.ID()}))
	assignment, err := store.GetAssignment(ctx, prefix+"-assignment")
	require.NoError(t, err)
	return assignment, box
}

func configuringAccessLease(t *testing.T, id string, box sandbox.Sandbox, address string) access.AccessLease {
	t.Helper()
	lease, err := access.NewAccessLease(id, box.ID(), "public-"+id, "fingerprint-"+id, box.Generation(), netip.MustParseAddr(address), netip.MustParsePrefix("10.24.0.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, lease.BeginConfigure())
	return lease
}

func connectionAccessRequestFixture(connection access.Connection, lease access.AccessLease, operation access.ConnectionOperation) access.ConnectionAccessRequest {
	return access.ConnectionAccessRequest{
		Connection: connection,
		Lease:      lease,
		Job:        access.AccessJob{LeaseID: lease.ID(), SandboxID: lease.SandboxID(), Generation: lease.SandboxGeneration()},
		Profile:    access.AccessProfileMetadata{TokenHash: strings.Repeat("c", 64), SecretRef: "atomic.secret", ExpiresAt: time.Now().UTC().Add(time.Minute)},
		Operation:  operation,
	}
}

func TestEncryptedAccessProfileIsConsumedOnceWithoutPlaintextInDatabase(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("profile-encrypted", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("profile-encrypted-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))
	lease, err := access.NewAccessLease("al-profile-encrypted", box.ID(), "public-key-profile", "fingerprint-profile", box.Generation(), netip.MustParseAddr("10.250.0.44"), netip.MustParsePrefix("10.23.43.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, store.CreateAccessLease(ctx, lease))
	secrets, err := secret.NewLocalStore(t.TempDir(), bytes.Repeat([]byte{7}, 32))
	require.NoError(t, err)
	profiles := &access.ProfileService{Records: store, Secrets: secrets}
	const profile = "[Interface]\nPrivateKey = plaintext-must-not-enter-postgres\n"
	require.NoError(t, profiles.PutAccessProfile(ctx, "one-time-token", lease.ID(), profile, time.Now().UTC().Add(time.Minute)))

	var legacy, ref string
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT legacy_profile,secret_ref FROM access_profiles WHERE lease_id=$1`, lease.ID()).Scan(&legacy, &ref))
	require.Empty(t, legacy)
	require.NotEmpty(t, ref)
	got, err := profiles.ConsumeAccessProfile(ctx, lease.ID(), "one-time-token", time.Now().UTC())
	require.NoError(t, err)
	require.Equal(t, profile, got)
	var cleanups int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM access_profile_cleanups WHERE lease_id=$1 AND secret_ref=$2`, lease.ID(), ref).Scan(&cleanups))
	require.Equal(t, 1, cleanups, "consumption claim and cleanup enqueue must commit together")
	_, err = profiles.ConsumeAccessProfile(ctx, lease.ID(), "one-time-token", time.Now().UTC())
	require.ErrorIs(t, err, sandbox.ErrNotFound)

	count, err := profiles.ReconcileAccessProfileCleanups(ctx, 100)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	var records int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM access_profiles WHERE lease_id=$1`, lease.ID()).Scan(&records))
	require.Zero(t, records)
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM access_profile_cleanups WHERE lease_id=$1`, lease.ID()).Scan(&cleanups))
	require.Zero(t, cleanups)
}

func TestAccessProfileDiscardSnapshotDoesNotDeleteProfileCreatedLater(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("profile-discard-snapshot", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("profile-discard-snapshot-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))
	lease, err := access.NewAccessLease("al-profile-discard-snapshot", box.ID(), "public-key-profile-discard", "fingerprint-profile-discard", box.Generation(), netip.MustParseAddr("10.250.0.47"), netip.MustParsePrefix("10.23.47.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, store.CreateAccessLease(ctx, lease))
	secrets, err := secret.NewLocalStore(t.TempDir(), bytes.Repeat([]byte{8}, 32))
	require.NoError(t, err)
	profiles := &access.ProfileService{Records: store, Secrets: secrets}
	require.NoError(t, profiles.PutAccessProfile(ctx, "snapshot-token", lease.ID(), "snapshot-profile", time.Now().UTC().Add(time.Hour)))
	require.NoError(t, profiles.DiscardAccessProfile(ctx, lease.ID()))
	require.NoError(t, profiles.PutAccessProfile(ctx, "later-token", lease.ID(), "later-profile", time.Now().UTC().Add(time.Hour)))

	count, err := profiles.ReconcileAccessProfileCleanups(ctx, 100)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	got, err := profiles.ConsumeAccessProfile(ctx, lease.ID(), "later-token", time.Now().UTC())
	require.NoError(t, err)
	require.Equal(t, "later-profile", got)
}

func TestAccessProfileConcurrentConsumeReturnsProfileOnce(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("profile-concurrent", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("profile-concurrent-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))
	lease, err := access.NewAccessLease("al-profile-concurrent", box.ID(), "public-key-profile-concurrent", "fingerprint-profile-concurrent", box.Generation(), netip.MustParseAddr("10.250.0.48"), netip.MustParsePrefix("10.23.48.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, store.CreateAccessLease(ctx, lease))
	secrets, err := secret.NewLocalStore(t.TempDir(), bytes.Repeat([]byte{9}, 32))
	require.NoError(t, err)
	profiles := &access.ProfileService{Records: store, Secrets: secrets}
	require.NoError(t, profiles.PutAccessProfile(ctx, "concurrent-token", lease.ID(), "concurrent-profile", time.Now().UTC().Add(time.Hour)))

	errs := make(chan error, 2)
	for range 2 {
		go func() {
			_, consumeErr := profiles.ConsumeAccessProfile(ctx, lease.ID(), "concurrent-token", time.Now().UTC())
			errs <- consumeErr
		}()
	}
	first, second := <-errs, <-errs
	require.True(t, (first == nil) != (second == nil), "exactly one concurrent request must consume the profile: %v / %v", first, second)
}

func TestDueProfileCleanupDiscoveryRecoversMissedDiscard(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("profile-due-cleanup", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("profile-due-cleanup-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))
	lease, err := access.NewAccessLease("al-profile-due-cleanup", box.ID(), "public-key-profile-due", "fingerprint-profile-due", box.Generation(), netip.MustParseAddr("10.250.0.49"), netip.MustParsePrefix("10.23.49.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, store.CreateAccessLease(ctx, lease))
	secrets, err := secret.NewLocalStore(t.TempDir(), bytes.Repeat([]byte{10}, 32))
	require.NoError(t, err)
	profiles := &access.ProfileService{Records: store, Secrets: secrets}
	require.NoError(t, profiles.PutAccessProfile(ctx, "due-token", lease.ID(), "due-profile", time.Now().UTC().Add(time.Hour)))
	_, err = store.Pool().Exec(ctx, `UPDATE access_leases SET state='failed' WHERE id=$1`, lease.ID())
	require.NoError(t, err)

	count, err := profiles.ReconcileAccessProfileCleanups(ctx, 100)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	var records int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM access_profiles WHERE lease_id=$1`, lease.ID()).Scan(&records))
	require.Zero(t, records)
}
