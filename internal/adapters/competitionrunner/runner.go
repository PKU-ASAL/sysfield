package competitionrunner

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/pku-asal/cyberfield/internal/competition"
	"github.com/pku-asal/cyberfield/internal/sandbox"
)

type ScenarioPreparer interface {
	PrepareScenario(context.Context, string, int) ([]string, error)
}

type Store interface {
	GetPreparation(context.Context, string) (competition.Preparation, error)
	ListCompetitionTeams(context.Context, string) ([]competition.Team, error)
	ListCompetitionChallenges(context.Context, string) ([]competition.Challenge, error)
	GetSandbox(context.Context, string) (sandbox.Sandbox, error)
	RequestDestroy(context.Context, string, bool) (sandbox.Sandbox, error)
}

// Runner maps each frozen Team/Challenge matrix item to one deterministic
// Sandbox instance and observes the existing generic Sandbox workflow. It does
// not execute Sysbox or Ansible itself.
type Runner struct {
	Store   Store
	Prepare ScenarioPreparer
	Retry   time.Duration
}

func (r *Runner) Provision(ctx context.Context, item competition.PreparationItem) (string, int64, error) {
	if r == nil || r.Store == nil || r.Prepare == nil {
		return "", 0, errors.New("competition preparation runner unavailable")
	}
	p, err := r.Store.GetPreparation(ctx, item.PreparationID)
	if err != nil {
		return "", 0, err
	}
	teams, err := r.Store.ListCompetitionTeams(ctx, p.CompetitionID)
	if err != nil {
		return "", 0, err
	}
	challenges, err := r.Store.ListCompetitionChallenges(ctx, p.CompetitionID)
	if err != nil {
		return "", 0, err
	}
	sort.Slice(teams, func(i, j int) bool { return teams[i].ID < teams[j].ID })
	teamIndex := -1
	for i := range teams {
		if teams[i].ID == item.TeamID {
			teamIndex = i
			break
		}
	}
	var revisionID string
	for _, challenge := range challenges {
		if challenge.ID == item.ChallengeID {
			revisionID = challenge.RevisionID
			break
		}
	}
	if teamIndex < 0 || revisionID == "" || len(teams) < 1 {
		return "", 0, competition.ErrInvalidPreparationItem
	}
	ids, err := r.Prepare.PrepareScenario(ctx, revisionID, len(teams))
	if err != nil {
		return "", 0, err
	}
	if teamIndex >= len(ids) {
		return "", 0, competition.ErrInvalidPreparationItem
	}
	box, err := r.Store.GetSandbox(ctx, ids[teamIndex])
	if err != nil {
		return "", 0, err
	}
	if box.State() != sandbox.SandboxReady {
		if box.State() == sandbox.SandboxQuarantined || box.State() == sandbox.SandboxDestroyFailed || box.State() == sandbox.SandboxDestroyed {
			return "", 0, fmt.Errorf("sandbox %s reached %s", box.ID(), box.State())
		}
		return "", 0, &sandbox.RetryAfterError{After: r.retryAfter(), Cause: fmt.Errorf("sandbox %s is %s", box.ID(), box.State())}
	}
	return box.ID(), box.Generation(), nil
}

func (r *Runner) Initialize(ctx context.Context, item competition.PreparationItem) error {
	return r.requireReady(ctx, item)
}
func (r *Runner) VerifyCanary(ctx context.Context, item competition.PreparationItem) error {
	return r.requireReady(ctx, item)
}
func (r *Runner) VerifyServices(ctx context.Context, item competition.PreparationItem) error {
	return r.requireReady(ctx, item)
}
func (r *Runner) VerifyNetwork(ctx context.Context, item competition.PreparationItem) error {
	return r.requireReady(ctx, item)
}

func (r *Runner) Retire(ctx context.Context, item competition.PreparationItem) error {
	if item.SandboxID == "" {
		return nil
	}
	box, err := r.Store.GetSandbox(ctx, item.SandboxID)
	if err != nil {
		if errors.Is(err, sandbox.ErrNotFound) {
			return nil
		}
		return err
	}
	if box.State() == sandbox.SandboxDestroyed || box.State() == sandbox.SandboxDestroying {
		return nil
	}
	_, err = r.Store.RequestDestroy(ctx, item.SandboxID, box.State() == sandbox.SandboxDestroyFailed)
	return err
}

func (r *Runner) requireReady(ctx context.Context, item competition.PreparationItem) error {
	box, err := r.Store.GetSandbox(ctx, item.SandboxID)
	if err != nil {
		return err
	}
	if box.Generation() != item.SandboxGeneration {
		return sandbox.ErrGenerationMismatch
	}
	if box.State() == sandbox.SandboxReady {
		return nil
	}
	return &sandbox.RetryAfterError{After: r.retryAfter(), Cause: fmt.Errorf("sandbox %s is %s", box.ID(), box.State())}
}

func (r *Runner) retryAfter() time.Duration {
	if r.Retry > 0 {
		return r.Retry
	}
	return time.Second
}

var _ competition.PreparationItemRunner = (*Runner)(nil)
var _ competition.PreparationItemRetirer = (*Runner)(nil)
