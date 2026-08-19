package competition

import (
	"context"
	"time"
)

// PreflightEvidenceProvider is read-only. Implementations may query Catalog,
// Sysbox, network and Agent inventory, but must not allocate or mutate them.
type PreflightEvidenceProvider interface {
	CollectPreflightEvidence(context.Context, string, int64) (PreflightInput, error)
}

type PreflightService struct {
	Store    CompetitionLifecycleStore
	Evidence PreflightEvidenceProvider
	Now      func() time.Time
}

func (s *PreflightService) Run(ctx context.Context, competitionID string, expectedVersion int64) (PreflightReport, error) {
	if s == nil || s.Store == nil || s.Evidence == nil || competitionID == "" || expectedVersion < 1 {
		return PreflightReport{}, ErrInvalidCompetitionResource
	}
	c, err := s.Store.GetCompetition(ctx, competitionID)
	if err != nil {
		return PreflightReport{}, err
	}
	if c.State != CompetitionFrozen || c.Version != expectedVersion {
		return PreflightReport{}, ErrVersionConflict
	}
	input, err := s.Evidence.CollectPreflightEvidence(ctx, competitionID, expectedVersion)
	if err != nil {
		return PreflightReport{}, err
	}
	input.CompetitionID = competitionID
	input.FrozenVersion = expectedVersion
	input.Now = s.now()
	report := EvaluatePreflight(input)
	if err := s.Store.SavePreflight(ctx, competitionID, report); err != nil {
		return PreflightReport{}, err
	}
	return report, nil
}

func (s *PreflightService) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}
