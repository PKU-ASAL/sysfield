package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/netip"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/access"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/stretchr/testify/require"
)

func TestPrometheusMetricsRemainAvailableBeforeRiverMigration(t *testing.T) {
	store := testStore(t)
	body, err := store.PrometheusMetrics(context.Background())
	require.NoError(t, err)
	require.Contains(t, body, "# HELP cyberfield_sandboxes")
	require.Contains(t, body, "# HELP cyberfield_river_jobs")
	require.Contains(t, body, "cyberfield_river_oldest_snooze_age_seconds")
}

func TestCompetitionConnectionRoundTripEnforcesOneConnectionPerAssignment(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("competition", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("competition-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))
	hash := sha256.Sum256([]byte("team-token"))
	require.NoError(t, store.CreateTeam(ctx, competition.Team{ID: "team-a", Name: "Team A", TokenHash: hash[:]}))
	require.NoError(t, store.CreateChallenge(ctx, competition.Challenge{ID: "challenge-a", Name: "Challenge A", RevisionID: revision.ID}))
	require.NoError(t, store.CreateAssignment(ctx, competition.Assignment{ID: "assignment-a", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: box.ID()}))
	assignment, err := store.GetAssignment(ctx, "assignment-a")
	require.NoError(t, err)

	lease, err := access.NewAccessLease("al-competition", box.ID(), "public-key", "fingerprint", 1, netip.MustParseAddr("10.250.0.50"), netip.MustParsePrefix("10.10.0.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, store.CreateAccessLease(ctx, lease))
	connection, err := access.NewConnection("conn-a", assignment.ID, assignment.SandboxID, lease.ID(), lease.ExpiresAt())
	require.NoError(t, err)
	require.NoError(t, store.CreateConnection(ctx, connection))
	got, err := store.GetConnectionByAssignment(ctx, assignment.ID)
	require.NoError(t, err)
	require.Equal(t, connection.ID, got.ID)
	require.Equal(t, connection.PendingLeaseID, got.PendingLeaseID)
	require.Equal(t, connection.State, got.State)
	require.WithinDuration(t, connection.ExpiresAt, got.ExpiresAt, time.Microsecond)

	duplicate := connection
	duplicate.ID = "conn-b"
	require.Error(t, store.CreateConnection(ctx, duplicate))
	team, err := store.GetTeamByTokenHash(ctx, hash[:])
	require.NoError(t, err)
	require.Equal(t, "team-a", team.ID)
}

func TestCompetitionMutationsWriteAuditEventsTransactionally(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("competition-audit", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("competition-audit-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))

	hash := sha256.Sum256([]byte("audited-team-token"))
	team := competition.Team{ID: "audited-team", Name: "Audited Team", TokenHash: hash[:]}
	require.NoError(t, store.CreateTeam(competition.WithAuditMetadata(ctx, competition.AuditMetadata{
		ActorType: "admin", ActorID: "admin", Action: "team.create", ResourceType: "team", ResourceID: team.ID,
	}), team))

	challenge := competition.Challenge{ID: "audited-challenge", Name: "Audited Challenge", RevisionID: revision.ID}
	require.NoError(t, store.CreateChallenge(competition.WithAuditMetadata(ctx, competition.AuditMetadata{
		ActorType: "admin", ActorID: "admin", Action: "challenge.create", ResourceType: "challenge", ResourceID: challenge.ID,
	}), challenge))

	assignment := competition.Assignment{ID: "audited-assignment", TeamID: team.ID, ChallengeID: challenge.ID, SandboxID: box.ID()}
	require.NoError(t, store.CreateAssignment(competition.WithAuditMetadata(ctx, competition.AuditMetadata{
		ActorType: "admin", ActorID: "admin", Action: "assignment.create", ResourceType: "assignment", ResourceID: assignment.ID,
	}), assignment))

	lease, err := access.NewAccessLease("al-audited", box.ID(), "public-key-audited", "fingerprint-audited", box.Generation(), netip.MustParseAddr("10.250.0.51"), netip.MustParsePrefix("10.10.1.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, store.CreateAccessLease(ctx, lease))
	connection, err := access.NewConnection("connection-audited", assignment.ID, assignment.SandboxID, lease.ID(), lease.ExpiresAt())
	require.NoError(t, err)
	require.NoError(t, store.CreateConnection(competition.WithAuditMetadata(ctx, competition.AuditMetadata{
		ActorType: "team", ActorID: team.ID, Action: "connection.create", ResourceType: "connection",
	}), connection))

	expectedVersion := connection.Version
	_, err = connection.PromotePending()
	require.NoError(t, err)
	require.NoError(t, store.UpdateConnection(competition.WithAuditMetadata(ctx, competition.AuditMetadata{
		ActorType: "team", ActorID: team.ID, Action: "connection.activate", ResourceType: "connection", ResourceID: connection.ID,
	}), connection, expectedVersion))

	rows, err := store.Pool().Query(ctx, `SELECT actor_type,actor_id,action,resource_type,resource_id FROM audit_events ORDER BY id`)
	require.NoError(t, err)
	defer rows.Close()
	var got []competition.AuditMetadata
	for rows.Next() {
		var event competition.AuditMetadata
		require.NoError(t, rows.Scan(&event.ActorType, &event.ActorID, &event.Action, &event.ResourceType, &event.ResourceID))
		got = append(got, event)
	}
	require.NoError(t, rows.Err())
	require.Equal(t, []competition.AuditMetadata{
		{ActorType: "admin", ActorID: "admin", Action: "team.create", ResourceType: "team", ResourceID: team.ID},
		{ActorType: "admin", ActorID: "admin", Action: "challenge.create", ResourceType: "challenge", ResourceID: challenge.ID},
		{ActorType: "admin", ActorID: "admin", Action: "assignment.create", ResourceType: "assignment", ResourceID: assignment.ID},
		{ActorType: "team", ActorID: team.ID, Action: "connection.create", ResourceType: "connection", ResourceID: connection.ID},
		{ActorType: "team", ActorID: team.ID, Action: "connection.activate", ResourceType: "connection", ResourceID: connection.ID},
	}, got)
}

func TestCompetitionMutationRollsBackWhenAuditCannotBeWritten(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	tests := []struct {
		name     string
		teamID   string
		metadata competition.AuditMetadata
	}{
		{
			name:   "missing required metadata",
			teamID: "rollback-missing",
			metadata: competition.AuditMetadata{
				ActorType: "admin", ActorID: "admin", ResourceType: "team", ResourceID: "rollback-missing",
			},
		},
		{
			name:   "database rejects actor type",
			teamID: "rollback-actor",
			metadata: competition.AuditMetadata{
				ActorType: "operator", ActorID: "operator", Action: "team.create", ResourceType: "team", ResourceID: "rollback-actor",
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			hash := sha256.Sum256([]byte(test.teamID + "-token"))
			err := store.CreateTeam(competition.WithAuditMetadata(ctx, test.metadata), competition.Team{ID: test.teamID, Name: test.teamID, TokenHash: hash[:]})
			require.Error(t, err)
			var teams, events int
			require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM teams WHERE id=$1`, test.teamID).Scan(&teams))
			require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE resource_id=$1`, test.teamID).Scan(&events))
			require.Zero(t, teams)
			require.Zero(t, events)
		})
	}
}

func TestCompetitionMutationWithoutAuditMetadataRemainsValid(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	hash := sha256.Sum256([]byte("worker-team-token"))
	require.NoError(t, store.CreateTeam(ctx, competition.Team{ID: "worker-team", Name: "Worker Team", TokenHash: hash[:]}))

	var teams, events int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM teams WHERE id='worker-team'`).Scan(&teams))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE resource_id='worker-team'`).Scan(&events))
	require.Equal(t, 1, teams)
	require.Zero(t, events)
}

func sandboxWithOperation(t *testing.T, id, revisionID, provider, externalID string) sandbox.Sandbox {
	t.Helper()
	box, err := sandbox.NewSandbox(id, revisionID, provider)
	require.NoError(t, err)
	require.NoError(t, box.MarkProvisioning())
	require.NoError(t, box.MarkProviderRun(providerOperationWithInstanceKey(t, externalID, id+"-instance")))
	return box
}

func providerOperationWithInstanceKey(t *testing.T, externalID, key string) sandbox.ProviderOperation {
	t.Helper()
	handle, err := sandbox.NewProviderHandle(json.RawMessage(`{"resource":"opaque"}`))
	require.NoError(t, err)
	return sandbox.ProviderOperation{ExternalID: externalID, InstanceKey: key, Status: sandbox.OperationRunning, Handle: handle}
}

func sandboxWithInstanceKey(t *testing.T, id, revisionID, provider, key string) sandbox.Sandbox {
	t.Helper()
	box, err := sandbox.NewSandbox(id, revisionID, provider)
	require.NoError(t, err)
	require.NoError(t, box.MarkProvisioning())
	require.NoError(t, box.MarkProviderRun(providerOperationWithInstanceKey(t, id+"-run", key)))
	return box
}

func TestUpdateTeamTokenHashRotatesCredential(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()

	oldHash := sha256.Sum256([]byte("old-token"))
	require.NoError(t, store.CreateTeam(ctx, competition.Team{ID: "rotate-team", Name: "Rotate Team", TokenHash: oldHash[:]}))

	newHash := sha256.Sum256([]byte("new-token"))
	require.NoError(t, store.UpdateTeamTokenHash(ctx, "rotate-team", newHash[:]))

	// 旧 token 立即失效，新 token 可认证。
	_, err := store.GetTeamByTokenHash(ctx, oldHash[:])
	require.ErrorIs(t, err, sandbox.ErrNotFound)
	team, err := store.GetTeamByTokenHash(ctx, newHash[:])
	require.NoError(t, err)
	require.Equal(t, "rotate-team", team.ID)
}

func TestUpdateTeamTokenHashRejectsMissingTeam(t *testing.T) {
	store := testStore(t)
	hash := sha256.Sum256([]byte("token"))
	err := store.UpdateTeamTokenHash(context.Background(), "no-such-team", hash[:])
	require.ErrorIs(t, err, sandbox.ErrNotFound)
}
