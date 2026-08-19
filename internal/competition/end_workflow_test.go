package competition

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type endStoreFake struct {
	CompetitionLifecycleStore
	competition Competition
	assignments []Assignment
}

func (s *endStoreFake) GetCompetition(context.Context, string) (Competition, error) {
	return s.competition, nil
}
func (s *endStoreFake) ListAssignmentsByCompetition(context.Context, string) ([]Assignment, error) {
	return s.assignments, nil
}
func (s *endStoreFake) UpdateCompetition(_ context.Context, c Competition, expected int64) error {
	if s.competition.Version != expected {
		return ErrVersionConflict
	}
	s.competition = c
	return nil
}

type endRevokerFake struct {
	syncCalls  int
	asyncCalls int
}

func (r *endRevokerFake) RevokeSandboxAccess(context.Context, string, int64) error {
	r.syncCalls++
	return nil
}
func (r *endRevokerFake) RevokeSandboxAccessAsync(context.Context, string, int64) error {
	r.asyncCalls++
	return nil
}

func TestEndUsesDurableAccessRevokeIntentsBeforeEndingCompetition(t *testing.T) {
	now := time.Date(2026, 8, 19, 2, 0, 0, 0, time.UTC)
	c, err := NewCompetition("pilot", "Pilot", now)
	require.NoError(t, err)
	require.NoError(t, c.Freeze(now.Add(time.Minute)))
	require.NoError(t, c.BeginPreparation(true, now.Add(2*time.Minute)))
	require.NoError(t, c.MarkReady(1, 1, now.Add(3*time.Minute)))
	require.NoError(t, c.Open(now.Add(4*time.Minute)))
	store := &endStoreFake{competition: c, assignments: []Assignment{{ID: "a", SandboxID: "sandbox-a", SandboxGeneration: 1}}}
	revoker := &endRevokerFake{}
	service := &Service{Store: store, AccessRevoker: revoker, Now: func() time.Time { return now.Add(5 * time.Minute) }}

	ended, err := service.End(context.Background(), c.ID, c.Version)
	require.NoError(t, err)
	require.Equal(t, CompetitionEnded, ended.State)
	require.Equal(t, 1, revoker.asyncCalls)
	require.Zero(t, revoker.syncCalls)
}
