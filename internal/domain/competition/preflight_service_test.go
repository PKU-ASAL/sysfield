package competition

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type preflightEvidenceFake struct {
	input PreflightInput
	calls int
}

func (f *preflightEvidenceFake) CollectPreflightEvidence(context.Context, string, int64) (PreflightInput, error) {
	f.calls++
	return f.input, nil
}

type preflightStoreFake struct {
	CompetitionLifecycleStore
	competition Competition
	report      PreflightReport
	saved       int
}

func (s *preflightStoreFake) GetCompetition(context.Context, string) (Competition, error) {
	return s.competition, nil
}
func (s *preflightStoreFake) SavePreflight(_ context.Context, _ string, report PreflightReport) error {
	s.saved++
	s.report = report
	return nil
}

func TestPreflightServiceComputesAndPersistsReadOnlyReport(t *testing.T) {
	now := time.Date(2026, 8, 19, 1, 0, 0, 0, time.UTC)
	c, err := NewCompetition("pilot", "Pilot", now)
	require.NoError(t, err)
	require.NoError(t, c.Freeze(now.Add(time.Minute)))
	evidence := &preflightEvidenceFake{input: validPilotPreflightInput(now)}
	store := &preflightStoreFake{competition: c}
	service := &PreflightService{Store: store, Evidence: evidence, Now: func() time.Time { return now.Add(2 * time.Minute) }}

	report, err := service.Run(context.Background(), c.ID, c.Version)
	require.NoError(t, err)
	require.True(t, report.Passed())
	require.Equal(t, 1, evidence.calls)
	require.Equal(t, 1, store.saved)
	require.Equal(t, report, store.report)
	require.Equal(t, "preflight-pilot-v2", report.ID)
}

func TestPreflightServiceRejectsStaleVersionBeforeCollectingEvidence(t *testing.T) {
	now := time.Date(2026, 8, 19, 1, 0, 0, 0, time.UTC)
	c, err := NewCompetition("pilot", "Pilot", now)
	require.NoError(t, err)
	require.NoError(t, c.Freeze(now.Add(time.Minute)))
	evidence := &preflightEvidenceFake{}
	store := &preflightStoreFake{competition: c}
	service := &PreflightService{Store: store, Evidence: evidence, Now: func() time.Time { return now }}

	_, err = service.Run(context.Background(), c.ID, c.Version-1)
	require.ErrorIs(t, err, ErrVersionConflict)
	require.Zero(t, evidence.calls)
	require.Zero(t, store.saved)
}
