package postgres

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/observation"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/stretchr/testify/require"
)

func TestArchiveCompetitionRetainsObservationAndCanaryMetadataAfterRealDestroyGeneration(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 8, 19, 9, 0, 0, 0, time.UTC)
	archivedAt := now.Add(time.Hour)
	retainedUntil := archivedAt.Add(90 * 24 * time.Hour)

	revision, err := scenario.NewScenarioRevision("archive-scenario", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	team := competition.Team{ID: "archive-team", Name: "Archive Team", TokenHash: append([]byte{1}, make([]byte, 31)...)}
	challenge := competition.Challenge{ID: "archive-challenge", Name: "Archive Challenge", RevisionID: revision.ID}
	require.NoError(t, store.CreateTeam(ctx, team))
	require.NoError(t, store.CreateChallenge(ctx, challenge))
	c, err := competition.NewCompetition("archive-competition", "Archive Competition", now)
	require.NoError(t, err)
	require.NoError(t, store.CreateCompetition(ctx, c))

	box, err := sandbox.NewSandbox("archive-sandbox", revision.ID, "sysbox")
	require.NoError(t, err)
	require.NoError(t, store.PrepareSandboxes(ctx, []sandbox.Sandbox{box}))
	box, err = store.GetSandbox(ctx, box.ID())
	require.NoError(t, err)
	expected := box.Version()
	destroyGeneration, err := box.BeginDestroy()
	require.NoError(t, err)
	require.EqualValues(t, 2, destroyGeneration)
	require.NoError(t, store.UpdateSandbox(ctx, box, expected))
	_, err = store.ReleaseNetworkLease(ctx, box.ID(), 1, box.CreatedAt().Add(30*time.Minute), 10*time.Minute)
	require.NoError(t, err)
	expected = box.Version()
	require.NoError(t, box.MarkDestroyed(destroyGeneration))
	require.NoError(t, store.UpdateSandbox(ctx, box, expected))

	_, err = store.Pool().Exec(ctx, `INSERT INTO assignments(id,team_id,challenge_id,sandbox_id,competition_id,sandbox_generation) VALUES('archive-assignment',$1,$2,$3,$4,1)`, team.ID, challenge.ID, box.ID(), c.ID)
	require.NoError(t, err)
	_, err = store.Pool().Exec(ctx, `INSERT INTO generated_value_instances(id,sandbox_id,generation,definition_key,purpose,secret_ref,digest,definition_digest,state,created_at,retired_at)
		VALUES('archive-canary',$1,1,'canary','canary','deleted-secret-ref',$2,$3,'retired',$4,$5)`, box.ID(), strings.Repeat("a", 64), strings.Repeat("b", 64), now, now.Add(40*time.Minute))
	require.NoError(t, err)
	_, err = store.Pool().Exec(ctx, `INSERT INTO canary_assignments(id,assignment_id,sandbox_id,generation,instance_id) VALUES('archive-canary-assignment','archive-assignment',$1,1,'archive-canary')`, box.ID())
	require.NoError(t, err)
	_, err = store.Pool().Exec(ctx, `INSERT INTO submissions(id,assignment_id,team_id,challenge_id,canary_id,state,idempotency_key) VALUES('archive-submission','archive-assignment',$1,$2,'archive-canary','accepted','submission-key')`, team.ID, challenge.ID)
	require.NoError(t, err)
	require.NoError(t, store.UpsertObservationSource(ctx, observation.Source{
		ID: "archive-observation", CompetitionID: c.ID, TeamID: team.ID, ChallengeID: challenge.ID, AssignmentID: "archive-assignment",
		SandboxID: box.ID(), Generation: 1, Type: observation.SourceSysArmor, Status: observation.StatusReady,
		CorrelationID: "archive-correlation", ExternalRef: "sysarmor://events/archive", UpdatedAt: now,
	}))

	c.State = competition.CompetitionEnded
	c.Version = 2
	c.UpdatedAt = now.Add(50 * time.Minute)
	c.EndedAt = &c.UpdatedAt
	c.RetainUntil = &retainedUntil
	require.NoError(t, store.UpdateCompetition(ctx, c, 1))
	clean, err := store.CompetitionSandboxesDestroyed(ctx, c.ID)
	require.NoError(t, err)
	require.True(t, clean, "destroy generation must be newer than the retained workload generation")

	archived, err := store.ArchiveCompetitionWithMetadata(ctx, c.ID, c.Version, archivedAt)
	require.NoError(t, err)
	require.Equal(t, competition.CompetitionArchived, archived.State)

	for _, table := range []string{"observation_sources", "canary_assignments", "submissions"} {
		var gotArchivedAt time.Time
		var gotRetainedUntil time.Time
		err = store.Pool().QueryRow(ctx, `SELECT archived_at,retained_until FROM `+table+` LIMIT 1`).Scan(&gotArchivedAt, &gotRetainedUntil)
		require.NoError(t, err, table)
		require.Equal(t, archivedAt, gotArchivedAt.UTC())
		require.Equal(t, retainedUntil, gotRetainedUntil.UTC())
	}
	retainedObservation, err := store.GetObservationSource(ctx, "archive-observation")
	require.NoError(t, err)
	require.Equal(t, archivedAt, retainedObservation.ArchivedAt.UTC())
	require.Equal(t, retainedUntil, retainedObservation.RetainedUntil.UTC())
	var canaryState, secretRef, digest string
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT state,secret_ref,digest FROM generated_value_instances WHERE id='archive-canary'`).Scan(&canaryState, &secretRef, &digest))
	require.Equal(t, "retired", canaryState)
	require.Equal(t, "deleted-secret-ref", secretRef, "only the opaque reference is retained")
	require.Equal(t, strings.Repeat("a", 64), digest)
}

func TestArchiveCompetitionRejectsUnboundedRetention(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	c, err := competition.NewCompetition("archive-no-retention", "Archive", now)
	require.NoError(t, err)
	c.State = competition.CompetitionEnded
	c.Version = 2
	c.UpdatedAt = now
	require.NoError(t, store.CreateCompetition(ctx, c))
	_, err = store.ArchiveCompetitionWithMetadata(ctx, c.ID, c.Version, now.Add(time.Hour))
	require.ErrorIs(t, err, competition.ErrInvalidCompetitionResource)
	current, err := store.GetCompetition(ctx, c.ID)
	require.NoError(t, err)
	require.Equal(t, competition.CompetitionEnded, current.State)
}

func TestObservationUpsertRejectsArchivedCompetition(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 8, 19, 13, 0, 0, 0, time.UTC)
	c, err := competition.NewCompetition("archive-observation-closed", "Archive", now)
	require.NoError(t, err)
	c.State = competition.CompetitionArchived
	c.Version = 2
	c.UpdatedAt = now
	require.NoError(t, store.CreateCompetition(ctx, c))
	err = store.UpsertObservationSource(ctx, observation.Source{
		ID: "closed-observation", CompetitionID: c.ID, AssignmentID: "missing-assignment", SandboxID: "missing-sandbox", Generation: 1,
		Type: observation.SourceSysArmor, Status: observation.StatusFailed, CorrelationID: "closed-correlation", UpdatedAt: now,
	})
	require.ErrorIs(t, err, sandbox.ErrConflict)
}
