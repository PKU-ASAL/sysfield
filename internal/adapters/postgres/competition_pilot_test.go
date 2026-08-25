package postgres

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapters/postgres/migrations"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/stretchr/testify/require"
)

func TestCompetitionPilotPersistsFrozenFourItemMatrix(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 8, 18, 2, 0, 0, 0, time.UTC)
	c, teams, challenges := seedCompetitionMatrix(t, store, "pilot-matrix", now)

	require.NoError(t, c.Freeze(now.Add(time.Minute)))
	require.NoError(t, store.UpdateCompetition(ctx, c, 1))
	report := passingPreflight("preflight-matrix", c.Version, now.Add(2*time.Minute))
	require.NoError(t, store.SavePreflight(ctx, c.ID, report))
	p, err := competition.NewPreparation("prep-matrix", c.ID, c.Version, 4, report.ID, now.Add(3*time.Minute))
	require.NoError(t, err)
	require.NoError(t, store.CreatePreparation(ctx, p, teams, challenges))

	items, err := store.ListPreparationItems(ctx, p.ID)
	require.NoError(t, err)
	require.Len(t, items, 4)
	require.Equal(t, []string{
		"pilot-matrix-v2:pilot-matrix-team-1:pilot-matrix-challenge-1",
		"pilot-matrix-v2:pilot-matrix-team-1:pilot-matrix-challenge-2",
		"pilot-matrix-v2:pilot-matrix-team-2:pilot-matrix-challenge-1",
		"pilot-matrix-v2:pilot-matrix-team-2:pilot-matrix-challenge-2",
	}, []string{items[0].ID, items[1].ID, items[2].ID, items[3].ID})
	for _, item := range items {
		require.Empty(t, item.SandboxID)
		require.Zero(t, item.SandboxGeneration)
		require.Equal(t, competition.StagePending, item.Stage)
	}
}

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
	require.NoError(t, store.CreatePreparation(ctx, p, teams, challenges))
	require.NoError(t, c.BeginPreparation(true, now.Add(3*time.Minute)))
	require.NoError(t, store.UpdateCompetition(ctx, c, 2))
	require.NoError(t, p.Start(now.Add(4*time.Minute)))
	require.NoError(t, store.UpdatePreparation(ctx, p, 1))

	boxes := createReadyCompetitionSandboxes(t, store, challenges, "pilot-commit", 4)
	items, err := store.ListPreparationItems(ctx, p.ID)
	require.NoError(t, err)
	for index := range items {
		items[index].SandboxID = boxes[index].ID()
		items[index].SandboxGeneration = boxes[index].Generation()
		items[index].Attempt = 1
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

func TestReusableLeaseMigrationBackfillsLegacyPreparationJobs(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Add(-time.Hour)
	c, _, _ := seedCompetitionMatrix(t, store, "legacy-prepare-job-upgrade", now)
	require.NoError(t, c.Freeze(now.Add(time.Minute)))
	require.NoError(t, store.UpdateCompetition(ctx, c, 1))
	report := passingPreflight("preflight-legacy-prepare-job-upgrade", c.Version, now.Add(2*time.Minute))
	require.NoError(t, store.SavePreflight(ctx, c.ID, report))
	service := competition.Service{Store: store, Now: func() time.Time { return now.Add(3 * time.Minute) }}
	p, err := service.BeginPreparation(ctx, c.ID, c.Version, report.ID)
	require.NoError(t, err)
	items, err := store.ListPreparationItems(ctx, p.ID)
	require.NoError(t, err)
	require.NotEmpty(t, items)
	item := items[0]

	_, err = store.Pool().Exec(ctx, `UPDATE job_intents SET payload=payload-'attempt'
		WHERE job_type='prepare_competition_item' AND payload->>'item_id'=$1`, item.ID)
	require.NoError(t, err)
	_, err = store.Pool().Exec(ctx, `CREATE TABLE river_job (
		id bigserial PRIMARY KEY, kind text NOT NULL, args jsonb NOT NULL, created_at timestamptz NOT NULL
	)`)
	require.NoError(t, err)
	_, err = store.Pool().Exec(ctx, `INSERT INTO river_job(kind,args,created_at) VALUES(
		'prepare_competition_item', jsonb_build_object('competition_id',$1::text,'preparation_id',$2::text,'item_id',$3::text), $4
	)`, c.ID, p.ID, item.ID, item.CreatedAt.Add(time.Minute))
	require.NoError(t, err)

	_, err = store.Pool().Exec(ctx, `
		DROP INDEX network_leases_live_subnet_unique;
		ALTER TABLE network_leases
			DROP CONSTRAINT network_leases_state_check,
			DROP CONSTRAINT network_leases_lifecycle_check,
			ADD CONSTRAINT network_leases_state_check CHECK (state IN ('active','cooling')),
			ADD CONSTRAINT network_leases_check1 CHECK (
				(state='active' AND released_at IS NULL AND reusable_at IS NULL) OR
				(state='cooling' AND released_at IS NOT NULL AND reusable_at IS NOT NULL
					AND released_at >= created_at AND reusable_at > released_at)
			),
			ADD CONSTRAINT network_leases_provider_address_space_subnet_cidr_key UNIQUE(provider,address_space,subnet_cidr);
		DELETE FROM schema_migrations WHERE version=24;
	`)
	require.NoError(t, err)

	require.NoError(t, store.migrate(ctx))
	var intentAttempt, riverAttempt int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT (payload->>'attempt')::int FROM job_intents
		WHERE job_type='prepare_competition_item' AND payload->>'item_id'=$1`, item.ID).Scan(&intentAttempt))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT (args->>'attempt')::int FROM river_job
		WHERE kind='prepare_competition_item' AND args->>'item_id'=$1`, item.ID).Scan(&riverAttempt))
	require.Equal(t, item.Attempt, intentAttempt)
	require.Equal(t, item.Attempt, riverAttempt)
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

func TestPilotRecoveryFreshInstallBackfillsDestroyedAttemptAfterSandboxGenerationAdvances(t *testing.T) {
	store := testStore(t)
	item := seedDestroyedAttemptWithoutCleanupTarget(t, store, "pilot-recovery-fresh")

	backfillAt := strings.Index(migrations.PilotRecovery, "INSERT INTO preparation_cleanup_targets")
	require.NotEqual(t, -1, backfillAt)
	_, err := store.Pool().Exec(context.Background(), migrations.PilotRecovery[backfillAt:])
	require.NoError(t, err)

	var state string
	require.NoError(t, store.Pool().QueryRow(context.Background(), `SELECT state FROM preparation_cleanup_targets WHERE preparation_item_id=$1`, item.ID).Scan(&state))
	require.Equal(t, "cleaned", state)
}

func TestPilotRecoveryCorrectionBackfillsDatabaseThatAlreadyAppliedMigration021(t *testing.T) {
	store := testStore(t)
	item := seedDestroyedAttemptWithoutCleanupTarget(t, store, "pilot-recovery-upgrade")
	ctx := context.Background()
	_, err := store.Pool().Exec(ctx, `DELETE FROM schema_migrations WHERE version=22`)
	require.NoError(t, err)
	_, err = store.Pool().Exec(ctx, `UPDATE schema_migrations SET checksum=$1 WHERE version=21`, "9000402774856476cc36439c80898d701633b621b18f1e58da893f971cdf5df6")
	require.NoError(t, err)

	require.NoError(t, store.migrate(ctx))
	require.NoError(t, store.migrate(ctx), "a deployment retry must remain harmless")

	var state string
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT state FROM preparation_cleanup_targets WHERE preparation_item_id=$1`, item.ID).Scan(&state))
	require.Equal(t, "cleaned", state)
	var version22 int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM schema_migrations WHERE version=22`).Scan(&version22))
	require.Equal(t, 1, version22)
}

func seedDestroyedAttemptWithoutCleanupTarget(t *testing.T, store *Store, prefix string) competition.PreparationItem {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 8, 18, 4, 55, 0, 0, time.UTC)
	c, _, _ := seedCompetitionMatrix(t, store, prefix, now)
	require.NoError(t, c.Freeze(now.Add(time.Minute)))
	require.NoError(t, store.UpdateCompetition(ctx, c, 1))
	report := passingPreflight("preflight-"+prefix, c.Version, now.Add(2*time.Minute))
	require.NoError(t, store.SavePreflight(ctx, c.ID, report))
	service := competition.Service{Store: store, Now: func() time.Time { return now.Add(3 * time.Minute) }}
	p, err := service.BeginPreparation(ctx, c.ID, c.Version, report.ID)
	require.NoError(t, err)
	items, err := store.ListPreparationItems(ctx, p.ID)
	require.NoError(t, err)
	item := failPreparationItemAndCompleteGenericCleanup(t, store, items[0], now.Add(4*time.Minute))
	_, err = store.Pool().Exec(ctx, `DELETE FROM preparation_cleanup_targets WHERE preparation_item_id=$1`, item.ID)
	require.NoError(t, err)
	return item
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

func createReadyCompetitionSandboxes(t *testing.T, store *Store, challenges []competition.Challenge, prefix string, count int) []sandbox.Sandbox {
	t.Helper()
	boxes := make([]sandbox.Sandbox, count)
	for index := range boxes {
		challenge := challenges[index%len(challenges)]
		box, err := sandbox.NewSandbox(fmt.Sprintf("%s-sandbox-%d", prefix, index+1), challenge.RevisionID, "sysbox")
		require.NoError(t, err)
		require.NoError(t, box.MarkProvisioning())
		handle, err := sandbox.NewProviderHandle([]byte(fmt.Sprintf(`{"topology_id":"%s-%d"}`, prefix, index+1)))
		require.NoError(t, err)
		require.NoError(t, box.MarkProviderRun(sandbox.ProviderOperation{ExternalID: fmt.Sprintf("operation-%d", index+1), Status: sandbox.OperationSucceeded, Handle: handle}))
		require.NoError(t, box.MarkInitializing(sandbox.HealthObservation{Status: sandbox.HealthHealthy}, 1))
		require.NoError(t, box.MarkVerifying(1))
		require.NoError(t, box.MarkReady(sandbox.HealthObservation{Status: sandbox.HealthHealthy}, 1))
		boxes[index] = box
	}
	require.NoError(t, store.CreateSandboxes(context.Background(), boxes))
	for index, box := range boxes {
		_, err := store.Pool().Exec(context.Background(), `INSERT INTO generated_value_instances(id,sandbox_id,generation,definition_key,purpose,secret_ref,digest,definition_digest,state,created_at) VALUES($1,$2,1,'pilot_canary','canary',$3,$4,$5,'verified',now())`, fmt.Sprintf("canary-%s-%d", prefix, index+1), box.ID(), "test-secret-ref", strings.Repeat("a", 64), strings.Repeat("b", 64))
		require.NoError(t, err)
	}
	return boxes
}

func countCompetitionAssignments(t *testing.T, store *Store, competitionID string) int {
	t.Helper()
	var count int
	require.NoError(t, store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM assignments WHERE competition_id=$1`, competitionID).Scan(&count))
	return count
}
