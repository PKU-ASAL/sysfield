package postgres_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/campaignquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

// The Reader is the HTTP read path's view of the database, kept separate from
// Store (the reconcile store). These tests pin the read queries' own
// properties — campaign filtering, ascending event order, NULL-to-empty
// normalization, and canary candidate enumeration — that the end-to-end test
// only exercises obliquely.

func TestReaderListAssignmentsFiltersByCampaign(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	reader := newReadFixture(pool)

	deadline := time.Now().Add(30 * time.Minute)
	wanted := seedFixture(t, ctx, pool, campaign.StateOpen, deadline)
	other := seedFixture(t, ctx, pool, campaign.StateOpen, deadline)

	rows, err := reader.ListAssignments(ctx, wanted.CampaignID)
	require.NoError(t, err)

	var ids []string
	for _, row := range rows {
		ids = append(ids, row.Assignment.ID)
	}
	require.Contains(t, ids, wanted.AssignmentID)
	require.NotContains(t, ids, other.AssignmentID)
	wantedRow := rows[0]
	require.WithinDuration(t, deadline, wantedRow.Assignment.ReadyDeadlineAt, time.Second)
}

func TestReaderGetAssignmentNotFound(t *testing.T) {
	pool := testPool(t)
	reader := newReadFixture(pool)

	_, err := reader.GetAssignment(t.Context(), randomID(t, "asg"))
	require.ErrorIs(t, err, query.ErrNotFound)
}

// TestReaderListEventsAscendingAndNullConditions pins the timeline's two
// properties: rows come back in ascending occurred_at order regardless of
// insertion order, and a NULL conditions snapshot (a ready event) surfaces as
// an empty slice, never null.
func TestReaderListEventsAscendingAndNullConditions(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewAssignmentRepository(pool, 2)
	reader := newReadFixture(pool)

	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(30*time.Minute))

	earlier := time.Now().Add(-2 * time.Minute).UTC().Truncate(time.Millisecond)
	later := time.Now().Add(-1 * time.Minute).UTC().Truncate(time.Millisecond)

	// Insert the later event first; the reader must still sort by time.
	require.NoError(t, store.Append(ctx, reconcile.NewCreatedEvent(f.AssignmentID, later)))
	require.NoError(t, store.Append(ctx, reconcile.NewReadyEvent(f.AssignmentID, earlier, "converging")))

	events, err := reader.ListEvents(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Len(t, events, 2)

	require.Equal(t, "ready", events[0].ToPhase)
	require.True(t, events[0].OccurredAt.Equal(earlier), "timestamps round-trip as the same instant regardless of location")
	require.NotNil(t, events[0].Conditions, "a ready event's NULL conditions must read as an empty slice, not nil")
	require.Len(t, events[0].Conditions, 0)

	require.Equal(t, "converging", events[1].ToPhase)
	require.True(t, events[1].OccurredAt.Equal(later))
}

func TestReaderListCanaryCandidates(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	reader := newReadFixture(pool)

	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(30*time.Minute))
	_, err := pool.Exec(ctx, `INSERT INTO flag_instances (assignment_id, generation, objective_key, derivation_version, digest) VALUES ($1, 0, 'flag', 'generation-v1', repeat('a',64)), ($1, 0, 'secondary', 'generation-v1', repeat('b',64))`, f.AssignmentID)
	require.NoError(t, err)

	candidates, err := reader.ListCanaryCandidates(ctx)
	require.NoError(t, err)

	var digests []string
	for _, candidate := range candidates {
		if candidate.AssignmentID == f.AssignmentID {
			digests = append(digests, string(candidate.Digest))
		}
	}
	require.ElementsMatch(t, []string{strings.Repeat("a", 64), strings.Repeat("b", 64)}, digests)
}

// TestReaderListCampaigns pins the management console's overview query: every
// campaign comes back ordered by id, with its state and time window but without
// the team/scenario rosters the detail view alone needs.
func TestReaderListCampaigns(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	reader := newReadFixture(pool)

	deadline := time.Now().Add(30 * time.Minute)
	open := seedFixture(t, ctx, pool, campaign.StateOpen, deadline)
	archived := seedFixture(t, ctx, pool, campaign.StateArchived, deadline)

	rows, err := reader.ListCampaigns(ctx)
	require.NoError(t, err)

	byID := make(map[string]campaignquery.Summary, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	require.Contains(t, byID, open.CampaignID)
	require.Contains(t, byID, archived.CampaignID)

	require.Equal(t, campaign.StateOpen, byID[open.CampaignID].State)
	require.Equal(t, campaign.StateArchived, byID[archived.CampaignID].State)
	require.Equal(t, "test campaign", byID[open.CampaignID].Name)

	// The list must be ordered by id: the open fixture's id is randomized, so
	// assert the relative order matches the ids' byte order, not insertion.
	for i := 1; i < len(rows); i++ {
		require.True(t, rows[i-1].ID < rows[i].ID, "campaigns must be ordered by id")
	}
}

// TestActivateAssignmentWithDeadline 回归：带截止时间的激活 SQL 里 version 必须
// 限定为 assignments 的列—— campaigns 表也有 version 列，不限定会报
// "column reference version is ambiguous"（SQLSTATE 42702），选手切换赛题直接 500。
func TestActivateAssignmentWithDeadline(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewAssignmentRepository(pool, 2)

	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(30*time.Minute))
	// 同队第二个 assignment：初始挂起，等待被激活。
	second := randomID(t, "asg")
	_, err := pool.Exec(ctx, `
		INSERT INTO assignments (id, campaign_id, team_id, revision_id, topology_name, inputs_digest, ready_deadline_at, active)
		VALUES ($1, $2, $3, $4, $5, 'inputs-digest', now(), FALSE)
	`, second, f.CampaignID, f.TeamID, f.RevisionID, randomID(t, "cf"))
	require.NoError(t, err)
	seedMatch(t, ctx, pool, second, f.CampaignID, f.TeamID)

	deadline := time.Now().Add(45 * time.Minute)
	suspended, err := store.ActivateAssignmentWithDeadline(ctx, f.CampaignID, f.TeamID, second, deadline)
	require.NoError(t, err)
	require.Equal(t, []string{f.AssignmentID}, suspended)

	var active bool
	var readyDeadline time.Time
	require.NoError(t, pool.QueryRow(ctx, `SELECT active, ready_deadline_at FROM assignments WHERE id=$1`, second).Scan(&active, &readyDeadline))
	require.True(t, active)
	require.WithinDuration(t, deadline, readyDeadline, time.Second)

	var peerActive bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT active FROM assignments WHERE id=$1`, f.AssignmentID).Scan(&peerActive))
	require.False(t, peerActive)

	// 无截止时间分支同样不应再报 ambiguous。
	_, err = store.ActivateAssignment(ctx, f.CampaignID, f.TeamID, f.AssignmentID)
	require.NoError(t, err)
}
