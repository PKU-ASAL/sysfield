package postgres_test

import (
	"context"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/canary"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// seedScenario inserts one published scenario revision so a campaign commit
// has a scenarios row to reference through campaign_scenarios' foreign key.
func seedScenario(t *testing.T, ctx context.Context, pool *pgxpool.Pool, revisionID string) {
	t.Helper()
	_, err := pool.Exec(ctx, `
		INSERT INTO scenarios (revision_id, digest, bundle_ref, published_at)
		VALUES ($1, 'digest', 'bundle-ref', now())
	`, revisionID)
	require.NoError(t, err)
}

func TestCampaignStoreRoundTrip(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()

	masterKey := []byte("integration-master-key")
	campaignID := randomID(t, "camp")
	teamID := randomID(t, "team")
	revisionID := randomID(t, "rev")
	assignmentID := randomID(t, "asg")
	topologyName := randomID(t, "cf")

	seedScenario(t, ctx, pool, revisionID)

	canaryValue := canary.DeriveValue(masterKey, assignmentID, 0, "flag")
	digest := canary.ComputeDigest(masterKey, canaryValue)

	commit := buildcampaign.CampaignCommit{
		Campaign: campaign.Campaign{Mode: campaign.ModeOffensive,
			ID:            campaignID,
			Name:          "Test Campaign",
			State:         campaign.StateCommitted,
			WindowOpenAt:  time.Now().UTC().Truncate(time.Millisecond),
			WindowCloseAt: time.Now().Add(time.Hour).UTC().Truncate(time.Millisecond),
		},
		Teams:     []buildcampaign.TeamSnapshot{{ID: teamID, Name: "Test Team"}},
		Scenarios: []buildcampaign.ScenarioSnapshot{{RevisionID: revisionID, DisplayName: "Test Scenario"}},
		Assignments: []buildcampaign.AssignmentCommit{{
			Assignment: campaign.Assignment{
				ID:                 assignmentID,
				CampaignID:         campaignID,
				TeamID:             teamID,
				ScenarioRevisionID: revisionID,
				RuntimeRevision:    "sha256:sysbox-rev",
				CanaryFlags:        []campaign.FlagSpec{{Name: "flag"}},
				TopologyName:       topologyName,
				InputsDigest:       string(digest),
				ReadyDeadlineAt:    time.Now().Add(30 * time.Minute).UTC().Truncate(time.Millisecond),
				Generation:         0,
			},
			FlagInstances: []canary.Instance{{AssignmentID: assignmentID, Generation: 0, ObjectiveKey: "flag", DerivationVersion: canary.GenerationV1, Digest: digest}},
		}},
	}

	store := postgres.NewCampaignRepository(pool)
	require.NoError(t, store.CommitCampaign(ctx, commit))

	// Campaign.
	var state, name string
	require.NoError(t, pool.QueryRow(ctx, `SELECT state, name FROM campaigns WHERE id = $1`, campaignID).Scan(&state, &name))
	require.Equal(t, string(campaign.StateCommitted), state)
	require.Equal(t, "Test Campaign", name)

	// Team snapshot.
	var gotTeamID, gotTeamName string
	require.NoError(t, pool.QueryRow(ctx, `SELECT team_id, name FROM campaign_teams WHERE campaign_id = $1`, campaignID).Scan(&gotTeamID, &gotTeamName))
	require.Equal(t, teamID, gotTeamID)
	require.Equal(t, "Test Team", gotTeamName)

	// Scenario snapshot.
	var gotRevisionID, gotDisplayName string
	var ordinal int
	require.NoError(t, pool.QueryRow(ctx, `SELECT revision_id, display_name, ordinal FROM campaign_scenarios WHERE campaign_id = $1`, campaignID).Scan(&gotRevisionID, &gotDisplayName, &ordinal))
	require.Equal(t, revisionID, gotRevisionID)
	require.Equal(t, "Test Scenario", gotDisplayName)
	require.Equal(t, 0, ordinal)

	// Assignment.
	var gotSysboxRevision, gotCanaryVariable, gotInputsDigest string
	require.NoError(t, pool.QueryRow(ctx, `SELECT sysbox_revision, canary_variable, inputs_digest FROM assignments WHERE id = $1`, assignmentID).Scan(&gotSysboxRevision, &gotCanaryVariable, &gotInputsDigest))
	require.Equal(t, "sha256:sysbox-rev", gotSysboxRevision)
	require.Equal(t, `[{"name":"flag","node":"","value":0}]`, gotCanaryVariable)
	require.Equal(t, string(digest), gotInputsDigest)

	// Canary.
	var gotKey, gotDigest string
	require.NoError(t, pool.QueryRow(ctx, `SELECT objective_key, digest FROM flag_instances WHERE assignment_id = $1`, assignmentID).Scan(&gotKey, &gotDigest))
	require.Equal(t, "flag", gotKey)
	require.Equal(t, string(digest), gotDigest)
}

func TestCampaignStoreRecommitIsIdempotent(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()

	campaignID := randomID(t, "camp")
	teamID := randomID(t, "team")
	revisionID := randomID(t, "rev")
	assignmentID := randomID(t, "asg")

	seedScenario(t, ctx, pool, revisionID)

	commit := buildcampaign.CampaignCommit{
		Campaign: campaign.Campaign{Mode: campaign.ModeOffensive,
			ID: campaignID, Name: "Idempotent", State: campaign.StateCommitted,
			WindowOpenAt: time.Now(), WindowCloseAt: time.Now().Add(time.Hour),
		},
		Teams:     []buildcampaign.TeamSnapshot{{ID: teamID, Name: "Team"}},
		Scenarios: []buildcampaign.ScenarioSnapshot{{RevisionID: revisionID, DisplayName: "Scenario"}},
		Assignments: []buildcampaign.AssignmentCommit{{
			Assignment: campaign.Assignment{
				ID: assignmentID, CampaignID: campaignID, TeamID: teamID,
				ScenarioRevisionID: revisionID, RuntimeRevision: "sha256:sysbox-rev",
				CanaryFlags: []campaign.FlagSpec{{Name: "flag"}}, TopologyName: randomID(t, "cf"),
				InputsDigest: "digest", ReadyDeadlineAt: time.Now().Add(time.Minute),
			},
			FlagInstances: []canary.Instance{{AssignmentID: assignmentID, Generation: 0, ObjectiveKey: "flag", DerivationVersion: canary.GenerationV1, Digest: canary.ComputeDigest([]byte("fixture-key"), canary.Value("fixture"))}},
		}},
	}

	store := postgres.NewCampaignRepository(pool)
	require.NoError(t, store.CommitCampaign(ctx, commit))
	require.NoError(t, store.CommitCampaign(ctx, commit), "re-committing the same campaign must not error")

	var assignmentCount int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM assignments WHERE campaign_id = $1`, campaignID).Scan(&assignmentCount))
	require.Equal(t, 1, assignmentCount, "idempotent commit must not duplicate assignments")

	var teamCount int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM campaign_teams WHERE campaign_id = $1`, campaignID).Scan(&teamCount))
	require.Equal(t, 1, teamCount)

	var canaryCount int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM flag_instances WHERE assignment_id = $1`, assignmentID).Scan(&canaryCount))
	require.Equal(t, 1, canaryCount)
}

func TestCampaignStoreSkipsCanaryRowWhenNoVariable(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()

	campaignID := randomID(t, "camp")
	teamID := randomID(t, "team")
	revisionID := randomID(t, "rev")
	assignmentID := randomID(t, "asg")

	seedScenario(t, ctx, pool, revisionID)

	commit := buildcampaign.CampaignCommit{
		Campaign: campaign.Campaign{Mode: campaign.ModeOffensive,
			ID: campaignID, Name: "No Canary", State: campaign.StateCommitted,
			WindowOpenAt: time.Now(), WindowCloseAt: time.Now().Add(time.Hour),
		},
		Teams:     []buildcampaign.TeamSnapshot{{ID: teamID, Name: "Team"}},
		Scenarios: []buildcampaign.ScenarioSnapshot{{RevisionID: revisionID, DisplayName: "Scenario"}},
		Assignments: []buildcampaign.AssignmentCommit{{
			Assignment: campaign.Assignment{
				ID: assignmentID, CampaignID: campaignID, TeamID: teamID,
				ScenarioRevisionID: revisionID, RuntimeRevision: "sha256:sysbox-rev",
				CanaryFlags: nil, TopologyName: randomID(t, "cf"),
				InputsDigest: "digest", ReadyDeadlineAt: time.Now().Add(time.Minute),
			},
		}},
	}

	store := postgres.NewCampaignRepository(pool)
	require.NoError(t, store.CommitCampaign(ctx, commit))

	var canaryCount int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM flag_instances WHERE assignment_id = $1`, assignmentID).Scan(&canaryCount))
	require.Zero(t, canaryCount, "an assignment with no canary variable must not write a canary row")
}
