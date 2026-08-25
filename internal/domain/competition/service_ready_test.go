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
