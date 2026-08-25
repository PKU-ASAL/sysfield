package postgres

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapters/postgres/migrations"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/stretchr/testify/require"
)

func TestCompetitionRevisionSnapshotMigrationContract(t *testing.T) {
	sql := migrations.CompetitionRevisionSnapshot
	require.Contains(t, sql, "ADD COLUMN revision_id")
	require.Contains(t, sql, "UPDATE competition_challenges")
	require.Contains(t, sql, "ALTER COLUMN revision_id SET NOT NULL")
	require.Contains(t, sql, "FOREIGN KEY (revision_id) REFERENCES scenario_revisions(id)")
	require.Contains(t, sql, "BEFORE UPDATE OF revision_id")
	require.Equal(t, 1, strings.Count(sql, "ADD COLUMN revision_id"))
}

func TestCompetitionRevisionSnapshotMigrationUpgradesExistingMembership(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	_, err := store.Pool().Exec(ctx, `ALTER TABLE competition_challenges DROP COLUMN revision_id CASCADE`)
	require.NoError(t, err)
	_, err = store.Pool().Exec(ctx, `DROP FUNCTION reject_competition_revision_snapshot_update()`)
	require.NoError(t, err)

	now := time.Date(2026, time.August, 18, 15, 45, 0, 0, time.UTC)
	c, err := competition.NewCompetition("upgrade-snapshot", "Upgrade snapshot", now)
	require.NoError(t, err)
	require.NoError(t, store.CreateCompetition(ctx, c))
	revision, err := scenario.NewScenarioRevision("upgrade-snapshot", "sysbox", "topology.hcl", []byte("upgrade"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	challenge := competition.Challenge{ID: "upgrade-snapshot-challenge", Name: "Upgrade", RevisionID: revision.ID}
	require.NoError(t, store.CreateChallenge(ctx, challenge))
	_, err = store.Pool().Exec(ctx, `INSERT INTO competition_challenges(competition_id,challenge_id) VALUES($1,$2)`, c.ID, challenge.ID)
	require.NoError(t, err)

	_, err = store.Pool().Exec(ctx, migrations.CompetitionRevisionSnapshot)
	require.NoError(t, err)
	var snapshot string
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT revision_id FROM competition_challenges WHERE competition_id=$1 AND challenge_id=$2`, c.ID, challenge.ID).Scan(&snapshot))
	require.Equal(t, revision.ID, snapshot)
	_, err = store.Pool().Exec(ctx, `UPDATE competition_challenges SET revision_id='missing' WHERE competition_id=$1 AND challenge_id=$2`, c.ID, challenge.ID)
	require.Error(t, err)
}

func TestFreezeCompetitionAtomicallyRejectsMembershipAddedAfterEligibilitySnapshot(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, time.August, 18, 15, 30, 0, 0, time.UTC)
	c, err := competition.NewCompetition("freeze-eligibility", "Freeze eligibility", now)
	require.NoError(t, err)
	require.NoError(t, store.CreateCompetition(ctx, c))

	createChallenge := func(id string) competition.Challenge {
		revision, createErr := scenario.NewScenarioRevision(id, "sysbox", "topology.hcl", []byte(`resource "sysbox_node" "web" {}`))
		require.NoError(t, createErr)
		require.NoError(t, store.SaveRevision(ctx, revision))
		challenge := competition.Challenge{ID: id, Name: id, RevisionID: revision.ID}
		require.NoError(t, store.CreateChallenge(ctx, challenge))
		require.NoError(t, store.AddChallengeToCompetition(ctx, c.ID, challenge.ID))
		return challenge
	}
	first := createChallenge("freeze-challenge-a")
	validatedSnapshot := []competition.Challenge{first}

	// This is the critical interleaving: membership changes after the service
	// completed external Bundle validation but before the freeze transaction.
	createChallenge("freeze-challenge-b")
	require.NoError(t, c.Freeze(now.Add(time.Minute)))
	err = store.FreezeCompetition(ctx, c, 1, validatedSnapshot)
	require.ErrorIs(t, err, sandbox.ErrConflict)
	persisted, err := store.GetCompetition(ctx, c.ID)
	require.NoError(t, err)
	require.Equal(t, competition.CompetitionDraft, persisted.State)

	current, err := store.ListCompetitionChallenges(ctx, c.ID)
	require.NoError(t, err)
	err = store.FreezeCompetition(ctx, c, 1, current)
	require.NoError(t, err)
	persisted, err = store.GetCompetition(ctx, c.ID)
	require.NoError(t, err)
	require.Equal(t, competition.CompetitionFrozen, persisted.State)
}

func TestCompetitionMembershipKeepsRevisionSnapshotWhenChallengeChanges(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, time.August, 18, 16, 0, 0, 0, time.UTC)
	c, err := competition.NewCompetition("freeze-revision-snapshot", "Freeze revision snapshot", now)
	require.NoError(t, err)
	require.NoError(t, store.CreateCompetition(ctx, c))
	first, err := scenario.NewScenarioRevision("snapshot-first", "sysbox", "topology.hcl", []byte("first"))
	require.NoError(t, err)
	second, err := scenario.NewScenarioRevision("snapshot-second", "sysbox", "topology.hcl", []byte("second"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, first))
	require.NoError(t, store.SaveRevision(ctx, second))
	challenge := competition.Challenge{ID: "snapshot-challenge", Name: "Snapshot", RevisionID: first.ID}
	require.NoError(t, store.CreateChallenge(ctx, challenge))
	challenge.PreparationLane = competition.PreparationLaneParallel
	require.NoError(t, store.AddChallengeToCompetition(ctx, c.ID, challenge.ID))

	_, err = store.Pool().Exec(ctx, `UPDATE challenges SET revision_id=$1 WHERE id=$2`, second.ID, challenge.ID)
	require.NoError(t, err)
	current, err := store.ListCompetitionChallenges(ctx, c.ID)
	require.NoError(t, err)
	require.Equal(t, []competition.Challenge{challenge}, current)

	require.NoError(t, c.Freeze(now.Add(time.Minute)))
	require.NoError(t, store.FreezeCompetition(ctx, c, 1, []competition.Challenge{challenge}))
	_, err = store.Pool().Exec(ctx, `UPDATE competition_challenges SET revision_id=$1 WHERE competition_id=$2 AND challenge_id=$3`, second.ID, c.ID, challenge.ID)
	require.Error(t, err)
	_, err = store.Pool().Exec(ctx, `UPDATE challenges SET revision_id=$1 WHERE id=$2`, first.ID, challenge.ID)
	require.NoError(t, err)
	current, err = store.ListCompetitionChallenges(ctx, c.ID)
	require.NoError(t, err)
	require.Equal(t, []competition.Challenge{challenge}, current)
}
