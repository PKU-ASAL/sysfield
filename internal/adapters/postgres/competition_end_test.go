package postgres

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/access"
	"github.com/pku-asal/cyberfield/internal/adapters/postgres/migrations"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/stretchr/testify/require"
)

func TestCompetitionEndRetentionMigrationIsBoundedAndStateScoped(t *testing.T) {
	sql := migrations.CompetitionEndRetention
	require.Contains(t, sql, "ended_at + interval '90 days'")
	require.Contains(t, sql, "state = 'ended'")
	require.Contains(t, sql, "retain_until IS NULL")
	require.NotContains(t, strings.ToUpper(sql), "DELETE")
}

func TestEndCompetitionPersistsBoundedMetadataRetention(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	createdAt := time.Date(2026, 8, 21, 3, 0, 0, 0, time.UTC)
	c, err := competition.NewCompetition("end-retention", "End Retention", createdAt)
	require.NoError(t, err)
	c.State = competition.CompetitionRunning
	c.Version = 5
	c.UpdatedAt = createdAt.Add(time.Hour)
	require.NoError(t, store.CreateCompetition(ctx, c))

	ended, err := store.EndCompetitionWithAccessRevokes(ctx, c.ID, c.Version)
	require.NoError(t, err)
	require.NotNil(t, ended.RetainUntil)
	require.Equal(t, ended.EndedAt.Add(competition.DefaultMetadataRetention), *ended.RetainUntil)

	persisted, err := store.GetCompetition(ctx, c.ID)
	require.NoError(t, err)
	require.NotNil(t, persisted.RetainUntil)
	require.WithinDuration(t, *ended.RetainUntil, persisted.RetainUntil.UTC(), time.Microsecond)
}

func TestEndCompetitionAtomicallyQueuesActiveLeaseRevocation(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	revision, err := scenario.NewScenarioRevision("end-access", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("end-access-sandbox", revision.ID, "sysbox")
	require.NoError(t, err)
	require.NoError(t, store.PrepareSandboxes(ctx, []sandbox.Sandbox{box}))
	team := competition.Team{ID: "end-access-team", Name: "Team", TokenHash: append([]byte{1}, make([]byte, 31)...)}
	challenge := competition.Challenge{ID: "end-access-challenge", Name: "Challenge", RevisionID: revision.ID}
	require.NoError(t, store.CreateTeam(ctx, team))
	require.NoError(t, store.CreateChallenge(ctx, challenge))
	c, err := competition.NewCompetition("end-access-competition", "End Access", now)
	require.NoError(t, err)
	c.State = competition.CompetitionRunning
	c.Version = 5
	require.NoError(t, store.CreateCompetition(ctx, c))
	_, err = store.Pool().Exec(ctx, `INSERT INTO assignments(id,team_id,challenge_id,sandbox_id,competition_id,sandbox_generation) VALUES('end-access-assignment',$1,$2,$3,$4,1)`, team.ID, challenge.ID, box.ID(), c.ID)
	require.NoError(t, err)
	_, err = store.Pool().Exec(ctx, `INSERT INTO access_leases(id,sandbox_id,sandbox_generation,client_public_key,key_fingerprint,client_address,sandbox_cidr,state,expires_at,version,created_at,updated_at)
		VALUES('end-access-lease',$1,1,$2,$3,'10.250.0.2','10.0.0.0/24','active',$4,2,$5,$5)`, box.ID(), strings.Repeat("A", 43)+"=", strings.Repeat("a", 64), now.Add(time.Hour), now)
	require.NoError(t, err)
	connection, err := access.NewConnection("end-access-connection", "end-access-assignment", box.ID(), "end-access-lease", now.Add(time.Hour))
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	require.NoError(t, store.CreateConnection(ctx, connection))

	ended, err := store.EndCompetitionWithAccessRevokes(ctx, c.ID, c.Version)
	require.NoError(t, err)
	require.Equal(t, competition.CompetitionEnded, ended.State)
	var leaseState string
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT state FROM access_leases WHERE id='end-access-lease'`).Scan(&leaseState))
	require.Equal(t, "revoking", leaseState)
	var intents int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key='access_revoke:end-access-lease' AND job_type='access_revoke'`).Scan(&intents))
	require.Equal(t, 1, intents)
	persistedConnection, err := store.GetConnection(ctx, connection.ID)
	require.NoError(t, err)
	require.Equal(t, access.ConnectionRevoking, persistedConnection.State)
	require.Equal(t, connection.Version+1, persistedConnection.Version)
}
