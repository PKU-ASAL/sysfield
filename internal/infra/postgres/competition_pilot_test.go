package postgres

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/stretchr/testify/require"
)

func TestCompetitionCommandResultIsDurableAndIdempotent(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	require.NoError(t, store.SaveCompetitionCommand(ctx, "competition.create", "trial-command", "request-1", []byte(`{"id":"trial-command","state":"draft"}`)))
	require.NoError(t, store.SaveCompetitionCommand(ctx, "competition.create", "trial-command", "request-1", []byte(`{"id":"different"}`)))
	result, found, err := store.GetCompetitionCommand(ctx, "competition.create", "trial-command", "request-1")
	require.NoError(t, err)
	require.True(t, found)
	require.JSONEq(t, `{"id":"trial-command","state":"draft"}`, string(result))
}

func TestCompetitionPilotOptimisticUpdatesRejectStaleVersions(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 8, 18, 3, 0, 0, 0, time.UTC)
	c, _, _ := seedCompetitionMatrix(t, store, "pilot-conflict", now)

	stale := c
	require.NoError(t, c.Freeze(now.Add(time.Minute)))
	require.NoError(t, store.UpdateCompetition(ctx, c, 1))
	require.NoError(t, stale.Freeze(now.Add(2*time.Minute)))
	require.ErrorIs(t, store.UpdateCompetition(ctx, stale, 1), sandbox.ErrConflict)

	skipped := c
	skipped.Version = 100
	require.ErrorIs(t, store.UpdateCompetition(ctx, skipped, c.Version), sandbox.ErrConflict)
}

func TestCompetitionPilotFreezeRejectsMembershipChanges(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 8, 18, 3, 30, 0, 0, time.UTC)
	c, _, challenges := seedCompetitionMatrix(t, store, "pilot-frozen", now)
	require.NoError(t, c.Freeze(now.Add(time.Minute)))
	require.NoError(t, store.UpdateCompetition(ctx, c, 1))

	extraTeam := competition.Team{ID: "pilot-frozen-team-3", Name: "Team 3", TokenHash: append([]byte{2}, make([]byte, 31)...)}
	require.NoError(t, store.CreateTeam(ctx, extraTeam))
	require.ErrorIs(t, store.AddTeamToCompetition(ctx, c.ID, extraTeam.ID), sandbox.ErrConflict)
	extraRevision, err := scenario.NewScenarioRevision("pilot-frozen-scenario-3", "sysbox", "topology.hcl", []byte("topology-3"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, extraRevision))
	extraChallenge := competition.Challenge{ID: "pilot-frozen-challenge-3", Name: "Challenge 3", RevisionID: extraRevision.ID}
	require.NoError(t, store.CreateChallenge(ctx, extraChallenge))
	require.ErrorIs(t, store.AddChallengeToCompetition(ctx, c.ID, extraChallenge.ID), sandbox.ErrConflict)

	gotTeams, err := store.ListCompetitionTeams(ctx, c.ID)
	require.NoError(t, err)
	require.Len(t, gotTeams, 2)
	gotChallenges, err := store.ListCompetitionChallenges(ctx, c.ID)
	require.NoError(t, err)
	require.Equal(t, challenges, gotChallenges)
}

func TestCompetitionPilotPreflightIsBoundToFrozenVersion(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 8, 18, 3, 45, 0, 0, time.UTC)
	first, _, _ := seedCompetitionMatrix(t, store, "pilot-preflight-a", now)
	second, _, _ := seedCompetitionMatrix(t, store, "pilot-preflight-b", now)
	for _, current := range []*competition.Competition{&first, &second} {
		require.NoError(t, current.Freeze(now.Add(time.Minute)))
		require.NoError(t, store.UpdateCompetition(ctx, *current, 1))
	}
	report := passingPreflight("preflight-bound", first.Version, now.Add(2*time.Minute))
	require.NoError(t, store.SavePreflight(ctx, first.ID, report))

	_, err := store.GetPreflight(ctx, second.ID, report.ID, second.Version)
	require.ErrorIs(t, err, sandbox.ErrNotFound)
	_, err = store.GetPreflight(ctx, first.ID, report.ID, first.Version+1)
	require.ErrorIs(t, err, sandbox.ErrNotFound)
	stored, err := store.GetPreflight(ctx, first.ID, report.ID, first.Version)
	require.NoError(t, err)
	require.True(t, stored.Passed())
}

func TestCompetitionPilotPreflightCanRefreshBeforePreparation(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 8, 18, 3, 50, 0, 0, time.UTC)
	c, _, _ := seedCompetitionMatrix(t, store, "pilot-preflight-refresh", now)
	require.NoError(t, c.Freeze(now.Add(time.Minute)))
	require.NoError(t, store.UpdateCompetition(ctx, c, 1))

	report := passingPreflight("preflight-refresh", c.Version, now.Add(2*time.Minute))
	report.Checks[0].State = competition.PreflightFailed
	require.NoError(t, store.SavePreflight(ctx, c.ID, report))
	report.Checks[0].State = competition.PreflightPassed
	report.CreatedAt = now.Add(3 * time.Minute)
	require.NoError(t, store.SavePreflight(ctx, c.ID, report))

	stored, err := store.GetPreflight(ctx, c.ID, report.ID, c.Version)
	require.NoError(t, err)
	require.True(t, stored.Passed())
	require.True(t, report.CreatedAt.Equal(stored.CreatedAt))
}

func TestGetPreparationByCompetitionReturnsLatestAndNotFound(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 8, 18, 6, 0, 0, 0, time.UTC)
	c, _, _ := seedCompetitionMatrix(t, store, "pilot-latest-prep", now)

	// Two preparations for the same competition, each a distinct frozen_version,
	// so the "latest preparation" query must pick by created_at, not version.
	for i, frozenVersion := range []int64{1, 2} {
		preflightID := fmt.Sprintf("preflight-latest-%d", frozenVersion)
		_, err := store.Pool().Exec(ctx, `INSERT INTO preflight_reports(id,competition_id,frozen_version,passed,checks,created_at) VALUES($1,$2,$3,true,'[]'::jsonb,$4)`,
			preflightID, c.ID, frozenVersion, now.Add(time.Duration(i+1)*time.Minute))
		require.NoError(t, err)
		prepID := fmt.Sprintf("prep-latest-%d", frozenVersion)
		createdAt := now.Add(time.Duration(i+1) * time.Minute)
		_, err = store.Pool().Exec(ctx, `INSERT INTO preparations(id,competition_id,frozen_version,preflight_id,state,expected_items,version,created_at,updated_at) VALUES($1,$2,$3,$4,$5,4,2,$6,$6)`,
			prepID, c.ID, frozenVersion, preflightID, competition.PreparationRunning, createdAt)
		require.NoError(t, err)
	}

	latest, err := store.GetPreparationByCompetition(ctx, c.ID)
	require.NoError(t, err)
	require.Equal(t, "prep-latest-2", latest.ID)
	require.Equal(t, int64(2), latest.FrozenVersion)

	// A competition with no preparations maps the no-rows case to not-found.
	empty, _, _ := seedCompetitionMatrix(t, store, "pilot-latest-prep-empty", now)
	_, err = store.GetPreparationByCompetition(ctx, empty.ID)
	require.ErrorIs(t, err, sandbox.ErrNotFound)
}

func TestCommitPreparationReadyIsAtomicAndIdempotent(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 8, 18, 4, 0, 0, 0, time.UTC)
	c, teams, challenges := seedCompetitionMatrix(t, store, "pilot-commit", now)
	require.NoError(t, c.Freeze(now.Add(time.Minute)))
	require.NoError(t, store.UpdateCompetition(ctx, c, 1))
	report := passingPreflight("preflight-commit", c.Version, now.Add(2*time.Minute))
	require.NoError(t, store.SavePreflight(ctx, c.ID, report))
	p, err := competition.NewPreparation("prep-commit", c.ID, 2, 4, report.ID, now.Add(3*time.Minute))
	require.NoError(t, err)
	require.NoError(t, c.BeginPreparation(true, now.Add(3*time.Minute)))
	require.NoError(t, store.BeginCompetitionPreparation(ctx, c, p, teams, challenges, c.Version-1))
	require.NoError(t, p.Start(now.Add(4*time.Minute)))
	require.NoError(t, store.UpdatePreparation(ctx, p, 1))

	items, err := store.ListPreparationItems(ctx, p.ID)
	require.NoError(t, err)
	require.Len(t, items, 4)
	for index := range items {
		// BeginCompetitionPreparation leaves each attempt sandbox pending; advance
		// it to ready and seed a verified canary so CommitPreparationReady can see
		// a fully prepared matrix.
		var updatedID string
		require.NoError(t, store.Pool().QueryRow(ctx, `UPDATE sandboxes SET state='ready' WHERE id=$1 RETURNING id`, items[index].SandboxID).Scan(&updatedID))
		_, err := store.Pool().Exec(ctx, `INSERT INTO generated_value_instances(id,sandbox_id,generation,definition_key,purpose,secret_ref,digest,definition_digest,state,created_at) VALUES($1,$2,$3,'pilot_canary','canary',$4,$5,$6,'verified',now())`,
			fmt.Sprintf("canary-pilot-commit-%d", index+1), items[index].SandboxID, items[index].SandboxGeneration, "test-secret-ref", strings.Repeat("a", 64), strings.Repeat("b", 64))
		require.NoError(t, err)
		if index < len(items)-1 {
			items[index].Stage = competition.StageReady
		}
		items[index].Version++
		items[index].UpdatedAt = now.Add(5 * time.Minute)
		require.NoError(t, store.UpdatePreparationItem(ctx, items[index], 1))
	}

	readyPreparation := p
	require.NoError(t, readyPreparation.MarkReady(4, 4, now.Add(6*time.Minute)))
	readyCompetition := c
	require.NoError(t, readyCompetition.MarkReady(4, 4, now.Add(6*time.Minute)))
	require.ErrorIs(t, store.CommitPreparationReady(ctx, readyPreparation, readyCompetition, c.Version), sandbox.ErrConflict)
	require.Equal(t, 0, countCompetitionAssignments(t, store, c.ID))

	last := items[len(items)-1]
	last.Stage = competition.StageReady
	last.Version++
	last.UpdatedAt = now.Add(7 * time.Minute)
	require.NoError(t, store.UpdatePreparationItem(ctx, last, 2))
	require.NoError(t, store.CommitPreparationReady(ctx, readyPreparation, readyCompetition, c.Version))
	require.Equal(t, 4, countCompetitionAssignments(t, store, c.ID))

	// The final preparation worker may commit Ready immediately before an
	// administrator request reaches the API. The same desired transition must
	// return the committed Competition instead of surfacing a version conflict.
	service := competition.Service{Store: store, Now: func() time.Time { return now.Add(8 * time.Minute) }}
	replayed, err := service.MarkPreparationReady(ctx, c.ID, p.ID, c.Version)
	require.NoError(t, err)
	require.Equal(t, competition.CompetitionReady, replayed.State)
	require.Equal(t, c.Version+1, replayed.Version)
	require.Equal(t, 4, countCompetitionAssignments(t, store, c.ID))

	// River may redeliver a job after the transaction committed but before its
	// acknowledgement. Replaying the exact desired result must be a no-op.
	require.NoError(t, store.CommitPreparationReady(ctx, readyPreparation, readyCompetition, c.Version))
	require.Equal(t, 4, countCompetitionAssignments(t, store, c.ID))
}

func TestBeginPreparationRequiresPersistedPreflightAndPilotMatrix(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 8, 18, 4, 30, 0, 0, time.UTC)
	c, _, _ := seedCompetitionMatrix(t, store, "pilot-service", now)
	require.NoError(t, c.Freeze(now.Add(time.Minute)))
	require.NoError(t, store.UpdateCompetition(ctx, c, 1))
	service := competition.Service{Store: store, Now: func() time.Time { return now.Add(3 * time.Minute) }}

	_, err := service.BeginPreparation(ctx, c.ID, c.Version, "fabricated-preflight")
	require.ErrorIs(t, err, sandbox.ErrNotFound)

	report := passingPreflight("preflight-service", c.Version, now.Add(2*time.Minute))
	require.NoError(t, store.SavePreflight(ctx, c.ID, report))
	p, err := service.BeginPreparation(ctx, c.ID, c.Version, report.ID)
	require.NoError(t, err)
	require.Equal(t, 4, p.ExpectedItems)
	require.Equal(t, competition.PreparationRunning, p.State)
	persisted, err := store.GetPreparation(ctx, p.ID)
	require.NoError(t, err)
	require.Equal(t, competition.PreparationRunning, persisted.State)
	require.Equal(t, int64(2), persisted.Version)
	items, err := store.ListPreparationItems(ctx, p.ID)
	require.NoError(t, err)
	require.Len(t, items, 4)
	seen := make(map[string]struct{}, len(items))
	sandboxIDs := make([]string, 0, len(items))
	for _, item := range items {
		require.NotEmpty(t, item.SandboxID)
		require.Equal(t, int64(1), item.SandboxGeneration)
		require.Equal(t, 1, item.Attempt)
		require.Equal(t, competition.StageProvisioning, item.Stage)
		_, duplicate := seen[item.SandboxID]
		require.False(t, duplicate)
		seen[item.SandboxID] = struct{}{}
		sandboxIDs = append(sandboxIDs, item.SandboxID)

		box, getErr := store.GetSandbox(ctx, item.SandboxID)
		require.NoError(t, getErr)
		require.Equal(t, sandbox.SandboxPending, box.State())
		_, getErr = store.GetNetworkLease(ctx, item.SandboxID, item.SandboxGeneration)
		require.NoError(t, getErr)
	}
	var itemIntents, provisionIntents, attempts, cleanupTargets int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_type='prepare_competition_item' AND payload->>'preparation_id'=$1`, p.ID).Scan(&itemIntents))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_type='provision_sandbox' AND payload->>'sandbox_id'=ANY($1::text[])`, sandboxIDs).Scan(&provisionIntents))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM preparation_attempts pa JOIN preparation_items pi ON pi.id=pa.preparation_item_id WHERE pi.preparation_id=$1`, p.ID).Scan(&attempts))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM preparation_cleanup_targets WHERE preparation_id=$1`, p.ID).Scan(&cleanupTargets))
	require.Equal(t, 4, itemIntents)
	require.Equal(t, 4, provisionIntents)
	require.Equal(t, 4, attempts)
	require.Equal(t, 4, cleanupTargets)
}

// The pilot matrix was once hardcoded to 2 teams × 2 challenges. A trial
// competition is one team and one challenge, so that hardcode made the whole
// trial flow fail at prepare. The matrix size must be arbitrary and bounded
// only by "at least one of each".
func TestBeginPreparationAcceptsTrialSingleTeamSingleChallenge(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 8, 18, 4, 45, 0, 0, time.UTC)
	c, err := competition.NewCompetition("pilot-trial", "Trial", now)
	require.NoError(t, err)
	c.Kind = competition.CompetitionKindTrial
	require.NoError(t, store.CreateCompetition(ctx, c))

	hash := sha256.Sum256([]byte("pilot-trial"))
	team := competition.Team{ID: "pilot-trial-team", Name: "Trial Team", TokenHash: hash[:]}
	require.NoError(t, store.CreateTeam(ctx, team))
	require.NoError(t, store.AddTeamToCompetition(ctx, c.ID, team.ID))

	revision, err := scenario.NewScenarioRevision("pilot-trial-scenario", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	challenge := competition.Challenge{ID: "pilot-trial-challenge", Name: "Trial Challenge", RevisionID: revision.ID, PreparationLane: competition.PreparationLaneParallel}
	require.NoError(t, store.CreateChallenge(ctx, challenge))
	require.NoError(t, store.AddChallengeToCompetition(ctx, c.ID, challenge.ID))

	require.NoError(t, c.Freeze(now.Add(time.Minute)))
	require.NoError(t, store.UpdateCompetition(ctx, c, 1))
	report := passingPreflight("preflight-trial", c.Version, now.Add(2*time.Minute))
	require.NoError(t, store.SavePreflight(ctx, c.ID, report))
	service := competition.Service{Store: store, Now: func() time.Time { return now.Add(3 * time.Minute) }}

	p, err := service.BeginPreparation(ctx, c.ID, c.Version, report.ID)
	require.NoError(t, err)
	require.Equal(t, 1, p.ExpectedItems)
	items, err := store.ListPreparationItems(ctx, p.ID)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, team.ID, items[0].TeamID)
	require.Equal(t, challenge.ID, items[0].ChallengeID)
}

func TestBeginPreparationAllocationCapacityFailureIsAtomic(t *testing.T) {
	store := testStoreWithOptions(t, WithNetworkConfig(NetworkConfig{
		AddressSpace: netip.MustParsePrefix("10.219.0.0/23"),
		SubnetBits:   24,
		Cooldown:     10 * time.Minute,
	}))
	ctx := context.Background()
	now := time.Date(2026, 8, 18, 4, 40, 0, 0, time.UTC)
	c, _, _ := seedCompetitionMatrix(t, store, "pilot-capacity-atomic", now)
	require.NoError(t, c.Freeze(now.Add(time.Minute)))
	require.NoError(t, store.UpdateCompetition(ctx, c, 1))
	report := passingPreflight("preflight-capacity-atomic", c.Version, now.Add(2*time.Minute))
	require.NoError(t, store.SavePreflight(ctx, c.ID, report))
	service := competition.Service{Store: store, Now: func() time.Time { return now.Add(3 * time.Minute) }}

	_, err := service.BeginPreparation(ctx, c.ID, c.Version, report.ID)
	require.ErrorIs(t, err, sandbox.ErrNetworkCapacity)

	persisted, err := store.GetCompetition(ctx, c.ID)
	require.NoError(t, err)
	require.Equal(t, competition.CompetitionFrozen, persisted.State)
	var preparations, sandboxes, attempts, targets, intents int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM preparations WHERE competition_id=$1`, c.ID).Scan(&preparations))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM sandboxes WHERE id LIKE 'cfp-%'`).Scan(&sandboxes))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM preparation_attempts`).Scan(&attempts))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM preparation_cleanup_targets`).Scan(&targets))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_type IN ('provision_sandbox','prepare_competition_item')`).Scan(&intents))
	require.Zero(t, preparations)
	require.Zero(t, sandboxes)
	require.Zero(t, attempts)
	require.Zero(t, targets)
	require.Zero(t, intents)
}

func TestPreparationItemReplacementRetainsAttemptHistory(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 8, 18, 4, 45, 0, 0, time.UTC)
	c, _, _ := seedCompetitionMatrix(t, store, "pilot-replace", now)
	require.NoError(t, c.Freeze(now.Add(time.Minute)))
	require.NoError(t, store.UpdateCompetition(ctx, c, 1))
	report := passingPreflight("preflight-replace", c.Version, now.Add(2*time.Minute))
	require.NoError(t, store.SavePreflight(ctx, c.ID, report))
	service := competition.Service{Store: store, Now: func() time.Time { return now.Add(3 * time.Minute) }}
	p, err := service.BeginPreparation(ctx, c.ID, c.Version, report.ID)
	require.NoError(t, err)
	items, err := store.ListPreparationItems(ctx, p.ID)
	require.NoError(t, err)
	first := items[0]
	first = failPreparationItemAndCompleteGenericCleanup(t, store, first, now.Add(4*time.Minute))

	oldSandboxID := first.SandboxID
	replacement, err := store.AllocatePreparationReplacement(ctx, first, first.Version)
	require.NoError(t, err)
	require.Equal(t, 2, replacement.Attempt)
	require.Equal(t, int64(1), replacement.SandboxGeneration)
	require.Equal(t, competition.StageProvisioning, replacement.Stage)
	require.NotEqual(t, oldSandboxID, replacement.SandboxID)
	expectedID, err := competition.PreparationAttemptSandboxID(p.ID, first.ID, 2)
	require.NoError(t, err)
	require.Equal(t, expectedID, replacement.SandboxID)
	newBox, err := store.GetSandbox(ctx, replacement.SandboxID)
	require.NoError(t, err)
	require.Equal(t, sandbox.SandboxPending, newBox.State())
	newLease, err := store.GetNetworkLease(ctx, replacement.SandboxID, replacement.SandboxGeneration)
	require.NoError(t, err)
	require.Equal(t, sandbox.NetworkLeaseActive, newLease.Snapshot().State)

	var total, retired, targets, cleaned, provisionIntents, itemIntents int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE retired_at IS NOT NULL) FROM preparation_attempts WHERE preparation_item_id=$1`, first.ID).Scan(&total, &retired))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE state='cleaned') FROM preparation_cleanup_targets WHERE preparation_item_id=$1`, first.ID).Scan(&targets, &cleaned))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, fmt.Sprintf("provision:%s:%d", replacement.SandboxID, replacement.SandboxGeneration)).Scan(&provisionIntents))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, fmt.Sprintf("competition_prepare:%s:%d", first.ID, replacement.Attempt)).Scan(&itemIntents))
	require.Equal(t, 2, total)
	require.Equal(t, 1, retired)
	require.Equal(t, 2, targets)
	require.Equal(t, 1, cleaned)
	require.Equal(t, 1, provisionIntents)
	require.Equal(t, 1, itemIntents)
}

func TestPreparationReplacementUsesFrozenCompetitionRevisionSnapshot(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 8, 18, 4, 47, 0, 0, time.UTC)
	c, _, challenges := seedCompetitionMatrix(t, store, "pilot-replace-snapshot", now)
	require.NoError(t, c.Freeze(now.Add(time.Minute)))
	require.NoError(t, store.UpdateCompetition(ctx, c, 1))
	report := passingPreflight("preflight-replace-snapshot", c.Version, now.Add(2*time.Minute))
	require.NoError(t, store.SavePreflight(ctx, c.ID, report))
	service := competition.Service{Store: store, Now: func() time.Time { return now.Add(3 * time.Minute) }}
	p, err := service.BeginPreparation(ctx, c.ID, c.Version, report.ID)
	require.NoError(t, err)
	items, err := store.ListPreparationItems(ctx, p.ID)
	require.NoError(t, err)
	var first competition.PreparationItem
	for _, item := range items {
		if item.ChallengeID == challenges[0].ID {
			first = item
			break
		}
	}
	require.NotEmpty(t, first.ID)
	oldBox, err := store.GetSandbox(ctx, first.SandboxID)
	require.NoError(t, err)
	require.Equal(t, challenges[0].RevisionID, oldBox.RevisionID())

	newRevision, err := scenario.NewScenarioRevision("changed-global-challenge", "sysbox", "topology.hcl", []byte("changed"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, newRevision))
	_, err = store.Pool().Exec(ctx, `UPDATE challenges SET revision_id=$1 WHERE id=$2`, newRevision.ID, first.ChallengeID)
	require.NoError(t, err)
	first = failPreparationItemAndCompleteGenericCleanup(t, store, first, now.Add(4*time.Minute))

	replacement, err := store.AllocatePreparationReplacement(ctx, first, first.Version)
	require.NoError(t, err)
	replacementBox, err := store.GetSandbox(ctx, replacement.SandboxID)
	require.NoError(t, err)
	require.Equal(t, challenges[0].RevisionID, replacementBox.RevisionID())
	require.NotEqual(t, newRevision.ID, replacementBox.RevisionID())
}

func TestPreparationReplacementSurvivesNetworkLeaseCooldownReuse(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Add(-2 * time.Hour)
	c, _, _ := seedCompetitionMatrix(t, store, "pilot-replace-cooldown", now)
	require.NoError(t, c.Freeze(now.Add(time.Minute)))
	require.NoError(t, store.UpdateCompetition(ctx, c, 1))
	report := passingPreflight("preflight-replace-cooldown", c.Version, now.Add(2*time.Minute))
	require.NoError(t, store.SavePreflight(ctx, c.ID, report))
	service := competition.Service{Store: store, Now: func() time.Time { return now.Add(3 * time.Minute) }}
	p, err := service.BeginPreparation(ctx, c.ID, c.Version, report.ID)
	require.NoError(t, err)
	items, err := store.ListPreparationItems(ctx, p.ID)
	require.NoError(t, err)
	failed := failPreparationItemAndCompleteGenericCleanup(t, store, items[0], now.Add(4*time.Minute))
	_, err = store.Pool().Exec(ctx, `UPDATE network_leases
		SET created_at=now()-interval '3 minutes', released_at=now()-interval '2 minutes', reusable_at=now()-interval '1 minute'
		WHERE sandbox_id=$1 AND generation=$2`, failed.SandboxID, failed.SandboxGeneration)
	require.NoError(t, err)
	var cooldownExpired bool
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT reusable_at <= now() FROM network_leases WHERE sandbox_id=$1 AND generation=$2`, failed.SandboxID, failed.SandboxGeneration).Scan(&cooldownExpired))
	require.True(t, cooldownExpired)

	owned, err := store.GetSandbox(ctx, items[1].SandboxID)
	require.NoError(t, err)
	revision, err := store.GetRevision(ctx, owned.RevisionID())
	require.NoError(t, err)
	extra, err := sandbox.NewSandboxForRevision("cooldown-reuse-trigger", revision)
	require.NoError(t, err)
	require.NoError(t, store.PrepareSandboxes(ctx, []sandbox.Sandbox{extra}))

	replacement, err := store.AllocatePreparationReplacement(ctx, failed, failed.Version)
	require.NoError(t, err)
	require.NotEmpty(t, replacement.SandboxID)
	var oldLeaseState string
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT state FROM network_leases WHERE sandbox_id=$1 AND generation=$2`, failed.SandboxID, failed.SandboxGeneration).Scan(&oldLeaseState))
	require.Equal(t, "reusable", oldLeaseState)
}

func TestPreparationReplacementRequiresPersistedCleanupOwnership(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 8, 18, 4, 50, 0, 0, time.UTC)
	c, _, _ := seedCompetitionMatrix(t, store, "pilot-replace-owner", now)
	require.NoError(t, c.Freeze(now.Add(time.Minute)))
	require.NoError(t, store.UpdateCompetition(ctx, c, 1))
	report := passingPreflight("preflight-replace-owner", c.Version, now.Add(2*time.Minute))
	require.NoError(t, store.SavePreflight(ctx, c.ID, report))
	service := competition.Service{Store: store, Now: func() time.Time { return now.Add(3 * time.Minute) }}
	p, err := service.BeginPreparation(ctx, c.ID, c.Version, report.ID)
	require.NoError(t, err)
	items, err := store.ListPreparationItems(ctx, p.ID)
	require.NoError(t, err)
	first := failPreparationItemAndCompleteGenericCleanup(t, store, items[0], now.Add(4*time.Minute))
	attemptID := fmt.Sprintf("%s/attempt-%d", first.ID, first.Attempt)
	_, err = store.Pool().Exec(ctx, `DELETE FROM preparation_cleanup_targets WHERE attempt_id=$1`, attemptID)
	require.NoError(t, err)

	_, err = store.AllocatePreparationReplacement(ctx, first, first.Version)
	require.ErrorIs(t, err, sandbox.ErrConflict)

	persisted, err := store.ListPreparationItems(ctx, p.ID)
	require.NoError(t, err)
	var got competition.PreparationItem
	for _, item := range persisted {
		if item.ID == first.ID {
			got = item
		}
	}
	require.Equal(t, first.SandboxID, got.SandboxID)
	require.Equal(t, first.Attempt, got.Attempt)
	var attempts int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM preparation_attempts WHERE preparation_item_id=$1`, first.ID).Scan(&attempts))
	require.Equal(t, 1, attempts)
}

func TestUpdatePreparationItemSynchronizesCurrentAttemptState(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 8, 18, 5, 0, 0, 0, time.UTC)
	c, _, _ := seedCompetitionMatrix(t, store, "pilot-attempt-state", now)
	require.NoError(t, c.Freeze(now.Add(time.Minute)))
	require.NoError(t, store.UpdateCompetition(ctx, c, 1))
	report := passingPreflight("preflight-attempt-state", c.Version, now.Add(2*time.Minute))
	require.NoError(t, store.SavePreflight(ctx, c.ID, report))
	service := competition.Service{Store: store, Now: func() time.Time { return now.Add(3 * time.Minute) }}
	p, err := service.BeginPreparation(ctx, c.ID, c.Version, report.ID)
	require.NoError(t, err)
	items, err := store.ListPreparationItems(ctx, p.ID)
	require.NoError(t, err)
	item := items[0]
	item.Stage = competition.StageFailed
	item.FailureClass = "service"
	item.FailureMessage = "unhealthy"
	item.Version++
	item.UpdatedAt = now.Add(4 * time.Minute)
	require.NoError(t, store.UpdatePreparationItem(ctx, item, item.Version-1))

	var state competition.PreparationStage
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT state FROM preparation_attempts WHERE preparation_item_id=$1 AND attempt=$2`, item.ID, item.Attempt).Scan(&state))
	require.Equal(t, competition.StageFailed, state)
}

func TestUpdatePreparationItemRejectsAbortAfterWorkerRead(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 8, 18, 5, 10, 0, 0, time.UTC)
	c, _, _ := seedCompetitionMatrix(t, store, "pilot-abort-item-fence", now)
	require.NoError(t, c.Freeze(now.Add(time.Minute)))
	require.NoError(t, store.UpdateCompetition(ctx, c, 1))
	report := passingPreflight("preflight-abort-item-fence", c.Version, now.Add(2*time.Minute))
	require.NoError(t, store.SavePreflight(ctx, c.ID, report))
	service := competition.Service{Store: store, Now: func() time.Time { return now.Add(3 * time.Minute) }}
	p, err := service.BeginPreparation(ctx, c.ID, c.Version, report.ID)
	require.NoError(t, err)
	items, err := store.ListPreparationItems(ctx, p.ID)
	require.NoError(t, err)
	item := items[0]

	preparation, err := store.GetPreparation(ctx, p.ID)
	require.NoError(t, err)
	require.NoError(t, preparation.BeginAbort(now.Add(4*time.Minute)))
	require.NoError(t, store.UpdatePreparation(ctx, preparation, preparation.Version-1))

	item.Stage = competition.StageProvisioning
	item.Version++
	item.UpdatedAt = now.Add(5 * time.Minute)
	require.ErrorIs(t, store.UpdatePreparationItem(ctx, item, item.Version-1), sandbox.ErrConflict)

	current, err := store.GetPreparation(ctx, p.ID)
	require.NoError(t, err)
	require.Equal(t, competition.PreparationAborting, current.State)
	unchanged, err := store.ListPreparationItems(ctx, p.ID)
	require.NoError(t, err)
	require.Equal(t, items[0].Version, unchanged[0].Version)
}

func seedCompetitionMatrix(t *testing.T, store *Store, prefix string, now time.Time) (competition.Competition, []competition.Team, []competition.Challenge) {
	t.Helper()
	ctx := context.Background()
	c, err := competition.NewCompetition(prefix, "Pilot", now)
	require.NoError(t, err)
	require.NoError(t, store.CreateCompetition(ctx, c))
	firstHash := sha256.Sum256([]byte(prefix))
	secondHash := sha256.Sum256([]byte(prefix + "-second"))
	teams := []competition.Team{
		{ID: prefix + "-team-1", Name: "Team 1", TokenHash: firstHash[:]},
		{ID: prefix + "-team-2", Name: "Team 2", TokenHash: secondHash[:]},
	}
	challenges := make([]competition.Challenge, 2)
	for index := range challenges {
		revision, revisionErr := scenario.NewScenarioRevision(fmt.Sprintf("%s-scenario-%d", prefix, index+1), "sysbox", "topology.hcl", []byte(fmt.Sprintf("topology-%d", index+1)))
		require.NoError(t, revisionErr)
		require.NoError(t, store.SaveRevision(ctx, revision))
		challenges[index] = competition.Challenge{ID: fmt.Sprintf("%s-challenge-%d", prefix, index+1), Name: fmt.Sprintf("Challenge %d", index+1), RevisionID: revision.ID}
		require.NoError(t, store.CreateChallenge(ctx, challenges[index]))
		challenges[index].PreparationLane = competition.PreparationLaneParallel
		require.NoError(t, store.AddChallengeToCompetition(ctx, c.ID, challenges[index].ID))
	}
	for _, team := range teams {
		require.NoError(t, store.CreateTeam(ctx, team))
		require.NoError(t, store.AddTeamToCompetition(ctx, c.ID, team.ID))
	}
	return c, teams, challenges
}

func passingPreflight(id string, frozenVersion int64, now time.Time) competition.PreflightReport {
	return competition.PreflightReport{ID: id, FrozenVersion: frozenVersion, CreatedAt: now, Checks: []competition.PreflightCheck{{Name: "capacity", State: "passed"}}}
}

func failPreparationItemAndCompleteGenericCleanup(t *testing.T, store *Store, item competition.PreparationItem, now time.Time) competition.PreparationItem {
	t.Helper()
	ctx := context.Background()
	item.Stage = competition.StageFailed
	item.Version++
	item.UpdatedAt = now
	require.NoError(t, store.UpdatePreparationItem(ctx, item, item.Version-1))
	_, err := store.AllocatePreparationReplacement(ctx, item, item.Version)
	require.ErrorIs(t, err, sandbox.ErrConflict, "replacement must wait for old cleanup")
	box, err := store.GetSandbox(ctx, item.SandboxID)
	require.NoError(t, err)
	expected := box.Version()
	destroyGeneration, err := box.BeginDestroy()
	require.NoError(t, err)
	require.NoError(t, store.UpdateSandbox(ctx, box, expected))
	expected = box.Version()
	require.NoError(t, box.MarkDestroyed(destroyGeneration))
	require.NoError(t, store.UpdateSandbox(ctx, box, expected))
	_, err = store.ReleaseNetworkLease(ctx, item.SandboxID, item.SandboxGeneration, time.Now().UTC(), 10*time.Minute)
	require.NoError(t, err)
	return item
}

func countCompetitionAssignments(t *testing.T, store *Store, competitionID string) int {
	t.Helper()
	var count int
	require.NoError(t, store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM assignments WHERE competition_id=$1`, competitionID).Scan(&count))
	return count
}
