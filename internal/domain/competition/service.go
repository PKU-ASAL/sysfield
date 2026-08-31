package competition

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

var ErrDuplicateMatrixItem = errors.New("duplicate team and challenge in competition")

type RevisionEligibility interface {
	IsCompetitionEligibleRevision(context.Context, string) (bool, error)
}

type CompetitionFreezer interface {
	FreezeCompetition(context.Context, Competition, int64, []Challenge) error
}

type Service struct {
	Store         CompetitionLifecycleStore
	Revisions     RevisionEligibility
	Now           func() time.Time
	Values        GeneratedValueRetirer
	Registrar     ObservationRegistrar
	AccessRevoker interface {
		RevokeSandboxAccess(context.Context, string, int64) error
	}
}

func (s *Service) SavePreflight(ctx context.Context, competitionID string, report PreflightReport) error {
	current, err := s.Store.GetCompetition(ctx, competitionID)
	if err != nil {
		return err
	}
	if current.State != CompetitionFrozen || current.Version != report.FrozenVersion {
		return ErrVersionConflict
	}
	return s.Store.SavePreflight(ctx, competitionID, report)
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) Create(ctx context.Context, id, name string, kind CompetitionKind) (Competition, error) {
	c, err := NewCompetition(id, name, s.now())
	if err != nil {
		return Competition{}, err
	}
	c.Kind = kind
	if err := c.Validate(); err != nil {
		return Competition{}, err
	}
	if err := s.Store.CreateCompetition(ctx, c); err != nil {
		return Competition{}, err
	}
	return c, nil
}

func (s *Service) Get(ctx context.Context, id string) (Competition, error) {
	return s.Store.GetCompetition(ctx, id)
}

func (s *Service) List(ctx context.Context) ([]Competition, error) {
	return s.Store.ListCompetitions(ctx)
}

func (s *Service) GetPreparationView(ctx context.Context, competitionID, preparationID string) (PreparationView, error) {
	p, err := s.Store.GetPreparation(ctx, preparationID)
	if err != nil {
		return PreparationView{}, err
	}
	if p.CompetitionID != competitionID {
		return PreparationView{}, ErrVersionConflict
	}
	items, err := s.Store.ListPreparationItems(ctx, preparationID)
	if err != nil {
		return PreparationView{}, err
	}
	return PreparationView{Preparation: p, Items: items}, nil
}

func (s *Service) GetPreparationByCompetition(ctx context.Context, competitionID string) (Preparation, error) {
	return s.Store.GetPreparationByCompetition(ctx, competitionID)
}

func (s *Service) AbortPreparation(ctx context.Context, command AbortPreparationCommand) (AbortPreparationResult, error) {
	if s == nil || s.Store == nil {
		return AbortPreparationResult{}, ErrInvalidAbortRequest
	}
	command.RequestedAt = s.now()
	return s.Store.BeginPreparationAbort(ctx, command)
}

func (s *Service) RetryPreparationAbort(ctx context.Context, command RetryPreparationAbortCommand) (AbortPreparationResult, error) {
	if s == nil || s.Store == nil {
		return AbortPreparationResult{}, ErrInvalidAbortRequest
	}
	command.RequestedAt = s.now()
	return s.Store.RetryPreparationAbort(ctx, command)
}

func (s *Service) GetPreparationAbortStatus(ctx context.Context, competitionID, preparationID, operationID string) (PreparationAbortStatus, error) {
	if s == nil || s.Store == nil || competitionID == "" || preparationID == "" || operationID == "" {
		return PreparationAbortStatus{}, ErrInvalidAbortRequest
	}
	abortStore, ok := s.Store.(interface {
		GetPreparationAbortOperation(context.Context, string) (PreparationAbortOperation, error)
		ListPreparationCleanupTargets(context.Context, string) ([]PreparationCleanupTarget, error)
	})
	if !ok {
		return PreparationAbortStatus{}, ErrInvalidCompetitionResource
	}
	operation, err := abortStore.GetPreparationAbortOperation(ctx, operationID)
	if err != nil {
		return PreparationAbortStatus{}, err
	}
	if operation.CompetitionID != competitionID || operation.PreparationID != preparationID {
		return PreparationAbortStatus{}, ErrVersionConflict
	}
	targets, err := abortStore.ListPreparationCleanupTargets(ctx, operationID)
	if err != nil {
		return PreparationAbortStatus{}, err
	}
	return PreparationAbortStatus{Operation: operation, Targets: targets}, nil
}

func (s *Service) RequestReplacement(ctx context.Context, competitionID, preparationID, itemID string) error {
	c, err := s.Store.GetCompetition(ctx, competitionID)
	if err != nil {
		return err
	}
	if c.State != CompetitionPreparing {
		return ErrVersionConflict
	}
	p, err := s.Store.GetPreparation(ctx, preparationID)
	if err != nil {
		return err
	}
	if p.CompetitionID != competitionID || p.State != PreparationRunning {
		return ErrVersionConflict
	}
	requester, ok := s.Store.(interface {
		RequestPreparationReplacement(context.Context, string, string, string) error
	})
	if !ok {
		return ErrInvalidCompetitionResource
	}
	return requester.RequestPreparationReplacement(ctx, competitionID, preparationID, itemID)
}

func (s *Service) Freeze(ctx context.Context, id string, expectedVersion int64) (Competition, error) {
	c, err := s.Store.GetCompetition(ctx, id)
	if err != nil {
		return Competition{}, err
	}
	if c.Version != expectedVersion {
		return Competition{}, ErrVersionConflict
	}
	if s.Revisions == nil {
		return Competition{}, ErrInvalidCompetitionResource
	}
	challenges, err := s.Store.ListCompetitionChallenges(ctx, id)
	if err != nil {
		return Competition{}, err
	}
	if len(challenges) == 0 {
		return Competition{}, ErrInvalidCompetitionResource
	}
	for _, challenge := range challenges {
		eligible, err := s.Revisions.IsCompetitionEligibleRevision(ctx, challenge.RevisionID)
		if err != nil {
			return Competition{}, err
		}
		if !eligible {
			return Competition{}, ErrInvalidCompetitionResource
		}
	}
	if err = c.Freeze(s.now()); err != nil {
		return Competition{}, err
	}
	freezer, ok := s.Store.(CompetitionFreezer)
	if !ok {
		return Competition{}, ErrInvalidCompetitionResource
	}
	if err = freezer.FreezeCompetition(ctx, c, expectedVersion, challenges); err != nil {
		return Competition{}, err
	}
	return c, nil
}

func (s *Service) AddTeam(ctx context.Context, competitionID, teamID string, expectedVersion int64) error {
	c, err := s.Store.GetCompetition(ctx, competitionID)
	if err != nil {
		return err
	}
	if c.Version != expectedVersion || c.State != CompetitionDraft {
		return ErrVersionConflict
	}
	return s.Store.AddTeamToCompetition(ctx, competitionID, teamID)
}

func (s *Service) AddChallenge(ctx context.Context, competitionID, challengeID string, expectedVersion int64) error {
	c, err := s.Store.GetCompetition(ctx, competitionID)
	if err != nil {
		return err
	}
	if c.Version != expectedVersion || c.State != CompetitionDraft {
		return ErrVersionConflict
	}
	return s.Store.AddChallengeToCompetition(ctx, competitionID, challengeID)
}

func (s *Service) BeginPreparation(ctx context.Context, id string, expectedVersion int64, preflightID string) (Preparation, error) {
	c, err := s.Store.GetCompetition(ctx, id)
	if err != nil {
		return Preparation{}, err
	}
	if c.Version != expectedVersion {
		return Preparation{}, ErrVersionConflict
	}
	report, err := s.Store.GetPreflight(ctx, id, preflightID, c.Version)
	if err != nil {
		return Preparation{}, err
	}
	if !report.Passed() {
		return Preparation{}, ErrCompetitionNotPreflight
	}
	if err = c.BeginPreparation(true, s.now()); err != nil {
		return Preparation{}, err
	}
	teams, err := s.Store.ListCompetitionTeams(ctx, id)
	if err != nil {
		return Preparation{}, err
	}
	challenges, err := s.Store.ListCompetitionChallenges(ctx, id)
	if err != nil {
		return Preparation{}, err
	}
	if len(teams) != 2 || len(challenges) != 2 {
		return Preparation{}, ErrInvalidPreparation
	}
	now := s.now()
	p, err := NewPreparation("prep-"+id+fmt.Sprintf("-%d", expectedVersion), id, expectedVersion, len(teams)*len(challenges), report.ID, now)
	if err != nil {
		return Preparation{}, err
	}
	if err = p.Start(now); err != nil {
		return Preparation{}, err
	}
	if err = s.Store.BeginCompetitionPreparation(ctx, c, p, teams, challenges, expectedVersion); err != nil {
		return Preparation{}, err
	}
	return p, nil
}

func (s *Service) MarkPreparationReady(ctx context.Context, competitionID, preparationID string, expectedVersion int64) (Competition, error) {
	c, err := s.Store.GetCompetition(ctx, competitionID)
	if err != nil {
		return Competition{}, err
	}
	p, err := s.Store.GetPreparation(ctx, preparationID)
	if err != nil {
		return Competition{}, err
	}
	if p.CompetitionID != c.ID {
		return Competition{}, ErrVersionConflict
	}
	if p.State == PreparationReady {
		if c.State != CompetitionReady {
			c, err = s.Store.GetCompetition(ctx, competitionID)
			if err != nil {
				return Competition{}, err
			}
		}
		if c.ID == p.CompetitionID && c.State == CompetitionReady && c.Version == expectedVersion+1 && p.FrozenVersion+1 == expectedVersion {
			// The worker commits preparation readiness and registers observation
			// sources as two non-atomic steps. A concurrent `/ready` that lands
			// between them must converge the sources itself, or callers that open
			// the competition immediately observe no observation metadata.
			if err := s.registerAssignmentSources(ctx, p); err != nil {
				return Competition{}, err
			}
			return c, nil
		}
		return Competition{}, ErrVersionConflict
	}
	if c.Version != expectedVersion {
		return Competition{}, ErrVersionConflict
	}
	items, err := s.Store.ListPreparationItems(ctx, preparationID)
	if err != nil {
		return Competition{}, err
	}
	ready := 0
	for _, item := range items {
		if item.Stage == StageReady {
			ready++
		}
	}
	if err = p.MarkReady(ready, p.ExpectedItems, s.now()); err != nil {
		return Competition{}, err
	}
	if err = c.MarkReady(ready, p.ExpectedItems, s.now()); err != nil {
		return Competition{}, err
	}
	if err = s.Store.CommitPreparationReady(ctx, p, c, expectedVersion); err != nil {
		return Competition{}, err
	}
	if err := s.registerAssignmentSources(ctx, p); err != nil {
		return Competition{}, err
	}
	return c, nil
}

func (s *Service) registerAssignmentSources(ctx context.Context, p Preparation) error {
	if s.Registrar == nil {
		return nil
	}
	items, err := s.Store.ListPreparationItems(ctx, p.ID)
	if err != nil {
		return err
	}
	for _, item := range items {
		if err := s.Registrar.RegisterAssignmentSources(ctx, Assignment{
			ID:                "assignment-" + item.ID,
			TeamID:            item.TeamID,
			ChallengeID:       item.ChallengeID,
			SandboxID:         item.SandboxID,
			SandboxGeneration: item.SandboxGeneration,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) Open(ctx context.Context, id string, expectedVersion int64) (Competition, error) {
	c, err := s.Store.GetCompetition(ctx, id)
	if err != nil {
		return Competition{}, err
	}
	if c.Version != expectedVersion {
		return Competition{}, ErrVersionConflict
	}
	if err = c.Open(s.now()); err != nil {
		return Competition{}, err
	}
	if err = s.Store.UpdateCompetition(ctx, c, expectedVersion); err != nil {
		return Competition{}, err
	}
	return c, nil
}

func (s *Service) Discard(ctx context.Context, id string, expectedVersion int64) (Competition, error) {
	c, err := s.Store.GetCompetition(ctx, id)
	if err != nil {
		return Competition{}, err
	}
	if c.Version != expectedVersion {
		return Competition{}, ErrVersionConflict
	}
	if err = c.Discard(s.now()); err != nil {
		return Competition{}, err
	}
	if err = s.Store.UpdateCompetition(ctx, c, expectedVersion); err != nil {
		return Competition{}, err
	}
	return c, nil
}

func (s *Service) End(ctx context.Context, id string, expectedVersion int64) (Competition, error) {
	if atomic, ok := s.Store.(interface {
		EndCompetitionWithAccessRevokes(context.Context, string, int64) (Competition, error)
	}); ok {
		return atomic.EndCompetitionWithAccessRevokes(ctx, id, expectedVersion)
	}
	c, err := s.Store.GetCompetition(ctx, id)
	if err != nil {
		return Competition{}, err
	}
	if c.Version != expectedVersion {
		return Competition{}, ErrVersionConflict
	}
	if lister, ok := s.Store.(interface {
		ListAssignmentsByCompetition(context.Context, string) ([]Assignment, error)
	}); ok && s.AccessRevoker != nil {
		assignments, listErr := lister.ListAssignmentsByCompetition(ctx, id)
		if listErr != nil {
			return Competition{}, listErr
		}
		for _, assignment := range assignments {
			if assignment.SandboxID == "" || assignment.SandboxGeneration < 1 {
				return Competition{}, ErrInvalidCompetitionResource
			}
			revoke := s.AccessRevoker.RevokeSandboxAccess
			if async, ok := s.AccessRevoker.(interface {
				RevokeSandboxAccessAsync(context.Context, string, int64) error
			}); ok {
				revoke = async.RevokeSandboxAccessAsync
			}
			if revokeErr := revoke(ctx, assignment.SandboxID, assignment.SandboxGeneration); revokeErr != nil {
				return Competition{}, revokeErr
			}
		}
	}
	if err = c.End(s.now()); err != nil {
		return Competition{}, err
	}
	if err = s.Store.UpdateCompetition(ctx, c, expectedVersion); err != nil {
		return Competition{}, err
	}
	return c, nil
}

func (s *Service) Destroy(ctx context.Context, id string, expectedVersion int64) (Competition, error) {
	c, err := s.Store.GetCompetition(ctx, id)
	if err != nil {
		return Competition{}, err
	}
	if c.Version != expectedVersion || c.State != CompetitionEnded {
		return Competition{}, ErrVersionConflict
	}
	lister, ok := s.Store.(interface {
		ListAssignmentsByCompetition(context.Context, string) ([]Assignment, error)
	})
	destroyer, destroyOK := s.Store.(interface {
		RequestDestroy(context.Context, string, bool) (sandbox.Sandbox, error)
	})
	lookup, lookupOK := s.Store.(interface {
		GetSandbox(context.Context, string) (sandbox.Sandbox, error)
	})
	if !ok || !destroyOK || !lookupOK {
		return Competition{}, ErrInvalidCompetitionResource
	}
	assignments, err := lister.ListAssignmentsByCompetition(ctx, id)
	if err != nil {
		return Competition{}, err
	}
	ids := make([]string, 0, len(assignments))
	seen := make(map[string]struct{}, len(assignments))
	for _, assignment := range assignments {
		if assignment.SandboxID != "" {
			seen[assignment.SandboxID] = struct{}{}
			ids = append(ids, assignment.SandboxID)
		}
	}
	if historical, ok := s.Store.(interface {
		ListCompetitionSandboxIDs(context.Context, string) ([]string, error)
	}); ok {
		historicalIDs, listErr := historical.ListCompetitionSandboxIDs(ctx, id)
		if listErr != nil {
			return Competition{}, listErr
		}
		for _, sandboxID := range historicalIDs {
			if sandboxID != "" {
				if _, exists := seen[sandboxID]; !exists {
					seen[sandboxID] = struct{}{}
					ids = append(ids, sandboxID)
				}
			}
		}
	}
	for _, sandboxID := range ids {
		box, getErr := lookup.GetSandbox(ctx, sandboxID)
		if getErr != nil {
			return Competition{}, getErr
		}
		if box.State() == sandbox.SandboxDestroyed || box.State() == sandbox.SandboxDestroying {
			continue
		}
		if _, destroyErr := destroyer.RequestDestroy(ctx, box.ID(), box.State() == sandbox.SandboxDestroyFailed); destroyErr != nil {
			return Competition{}, destroyErr
		}
	}
	valueLister, ok := s.Store.(interface {
		ListCompetitionGeneratedValueIDs(context.Context, string) ([]string, error)
	})
	if !ok || s.Values == nil {
		return Competition{}, ErrInvalidCompetitionResource
	}
	valueIDs, err := valueLister.ListCompetitionGeneratedValueIDs(ctx, id)
	if err != nil {
		return Competition{}, err
	}
	for _, valueID := range valueIDs {
		if err := s.Values.Retire(ctx, valueID); err != nil {
			return Competition{}, err
		}
	}
	return c, nil
}

func (s *Service) Archive(ctx context.Context, id string, expectedVersion int64, clean bool) (Competition, error) {
	if clean {
		if atomic, ok := s.Store.(interface {
			ArchiveCompetitionWithMetadata(context.Context, string, int64, time.Time) (Competition, error)
		}); ok {
			return atomic.ArchiveCompetitionWithMetadata(ctx, id, expectedVersion, s.now())
		}
	}
	c, err := s.Store.GetCompetition(ctx, id)
	if err != nil {
		return Competition{}, err
	}
	if c.Version != expectedVersion {
		return Competition{}, ErrVersionConflict
	}
	if clean {
		if checker, ok := s.Store.(interface {
			CompetitionSandboxesDestroyed(context.Context, string) (bool, error)
		}); ok {
			ready, checkErr := checker.CompetitionSandboxesDestroyed(ctx, id)
			if checkErr != nil {
				return Competition{}, checkErr
			}
			if !ready {
				return Competition{}, ErrCompetitionNotReady
			}
		}
	}
	if err = c.Archive(clean, s.now()); err != nil {
		return Competition{}, err
	}
	if err = s.Store.UpdateCompetition(ctx, c, expectedVersion); err != nil {
		return Competition{}, err
	}
	return c, nil
}
