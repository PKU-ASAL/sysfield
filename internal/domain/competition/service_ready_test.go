package competition

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type readyStoreFake struct {
	CompetitionLifecycleStore
	competition Competition
	preparation Preparation
	commitCalls int
}

func (s *readyStoreFake) GetCompetition(context.Context, string) (Competition, error) {
	return s.competition, nil
}

func (s *readyStoreFake) GetPreparation(context.Context, string) (Preparation, error) {
	return s.preparation, nil
}

func (s *readyStoreFake) CommitPreparationReady(context.Context, Preparation, Competition, int64) error {
	s.commitCalls++
	return nil
}

func TestMarkPreparationReadyReturnsWorkerCommittedResult(t *testing.T) {
	now := time.Date(2026, 8, 21, 2, 0, 0, 0, time.UTC)
	store := &readyStoreFake{
		competition: Competition{ID: "pilot", Name: "Pilot", State: CompetitionReady, Version: 4, CreatedAt: now, UpdatedAt: now},
		preparation: Preparation{ID: "prep-pilot-2", CompetitionID: "pilot", FrozenVersion: 2, State: PreparationReady, ExpectedItems: 4, Version: 3, CreatedAt: now, UpdatedAt: now},
	}
	service := Service{Store: store, Now: func() time.Time { return now.Add(time.Minute) }}

	got, err := service.MarkPreparationReady(context.Background(), "pilot", "prep-pilot-2", 3)

	require.NoError(t, err)
	require.Equal(t, store.competition, got)
	require.Zero(t, store.commitCalls)
}

type tornReadyStoreFake struct {
	CompetitionLifecycleStore
	competitions []Competition
	preparation  Preparation
	reads        int
}

func (s *tornReadyStoreFake) GetCompetition(context.Context, string) (Competition, error) {
	result := s.competitions[s.reads]
	s.reads++
	return result, nil
}

func (s *tornReadyStoreFake) GetPreparation(context.Context, string) (Preparation, error) {
	return s.preparation, nil
}

func TestMarkPreparationReadyConvergesTornReadDuringWorkerCommit(t *testing.T) {
	now := time.Date(2026, 8, 21, 2, 30, 0, 0, time.UTC)
	preparing := Competition{ID: "pilot", Name: "Pilot", State: CompetitionPreparing, Version: 3, CreatedAt: now, UpdatedAt: now}
	ready := preparing
	ready.State = CompetitionReady
	ready.Version = 4
	ready.UpdatedAt = now.Add(time.Second)
	store := &tornReadyStoreFake{
		competitions: []Competition{preparing, ready},
		preparation:  Preparation{ID: "prep-pilot-2", CompetitionID: "pilot", FrozenVersion: 2, State: PreparationReady, ExpectedItems: 4, Version: 3, CreatedAt: now, UpdatedAt: now},
	}
	service := Service{Store: store, Now: func() time.Time { return now.Add(time.Minute) }}

	got, err := service.MarkPreparationReady(context.Background(), "pilot", "prep-pilot-2", 3)

	require.NoError(t, err)
	require.Equal(t, ready, got)
	require.Equal(t, 2, store.reads)
}

type commitReadyStoreFake struct {
	CompetitionLifecycleStore
	competition Competition
	preparation Preparation
	items       []PreparationItem
}

func (s *commitReadyStoreFake) GetCompetition(context.Context, string) (Competition, error) {
	return s.competition, nil
}

func (s *commitReadyStoreFake) GetPreparation(context.Context, string) (Preparation, error) {
	return s.preparation, nil
}

func (s *commitReadyStoreFake) ListPreparationItems(context.Context, string) ([]PreparationItem, error) {
	return s.items, nil
}

func (s *commitReadyStoreFake) CommitPreparationReady(context.Context, Preparation, Competition, int64) error {
	return nil
}

type recordingRegistrar struct {
	assignments []Assignment
}

func (r *recordingRegistrar) RegisterAssignmentSources(_ context.Context, a Assignment) error {
	r.assignments = append(r.assignments, a)
	return nil
}

func TestMarkPreparationReadyRegistersObservationSources(t *testing.T) {
	now := time.Date(2026, 8, 21, 2, 0, 0, 0, time.UTC)
	store := &commitReadyStoreFake{
		competition: Competition{ID: "pilot", Name: "Pilot", State: CompetitionPreparing, Version: 3, CreatedAt: now, UpdatedAt: now},
		preparation: Preparation{ID: "prep-pilot-2", CompetitionID: "pilot", FrozenVersion: 2, State: PreparationRunning, ExpectedItems: 2, Version: 3, CreatedAt: now, UpdatedAt: now},
		items: []PreparationItem{
			{ID: "pilot:team-a:test-small", TeamID: "team-a", ChallengeID: "test-small", SandboxID: "sandbox-a", SandboxGeneration: 1, Stage: StageReady},
			{ID: "pilot:team-b:test-small", TeamID: "team-b", ChallengeID: "test-small", SandboxID: "sandbox-b", SandboxGeneration: 1, Stage: StageReady},
		},
	}
	registrar := &recordingRegistrar{}
	service := Service{Store: store, Registrar: registrar, Now: func() time.Time { return now.Add(time.Minute) }}

	got, err := service.MarkPreparationReady(context.Background(), "pilot", "prep-pilot-2", 3)

	require.NoError(t, err)
	require.Equal(t, CompetitionReady, got.State)
	require.Len(t, registrar.assignments, 2)
	require.Equal(t, "assignment-pilot:team-a:test-small", registrar.assignments[0].ID)
	require.Equal(t, "team-a", registrar.assignments[0].TeamID)
	require.Equal(t, "test-small", registrar.assignments[0].ChallengeID)
	require.Equal(t, "sandbox-a", registrar.assignments[0].SandboxID)
	require.Equal(t, int64(1), registrar.assignments[0].SandboxGeneration)
}

func TestMarkPreparationReadyIdempotentPathRegistersObservationSources(t *testing.T) {
	now := time.Date(2026, 8, 21, 2, 0, 0, 0, time.UTC)
	store := &commitReadyStoreFake{
		competition: Competition{ID: "pilot", Name: "Pilot", State: CompetitionReady, Version: 4, CreatedAt: now, UpdatedAt: now},
		preparation: Preparation{ID: "prep-pilot-2", CompetitionID: "pilot", FrozenVersion: 2, State: PreparationReady, ExpectedItems: 2, Version: 3, CreatedAt: now, UpdatedAt: now},
		items: []PreparationItem{
			{ID: "pilot:team-a:test-small", TeamID: "team-a", ChallengeID: "test-small", SandboxID: "sandbox-a", SandboxGeneration: 1, Stage: StageReady},
			{ID: "pilot:team-b:test-small", TeamID: "team-b", ChallengeID: "test-small", SandboxID: "sandbox-b", SandboxGeneration: 1, Stage: StageReady},
		},
	}
	registrar := &recordingRegistrar{}
	service := Service{Store: store, Registrar: registrar, Now: func() time.Time { return now.Add(time.Minute) }}

	got, err := service.MarkPreparationReady(context.Background(), "pilot", "prep-pilot-2", 3)

	require.NoError(t, err)
	require.Equal(t, CompetitionReady, got.State)
	require.Len(t, registrar.assignments, 2)
	require.Equal(t, "assignment-pilot:team-a:test-small", registrar.assignments[0].ID)
	require.Equal(t, "assignment-pilot:team-b:test-small", registrar.assignments[1].ID)
}
