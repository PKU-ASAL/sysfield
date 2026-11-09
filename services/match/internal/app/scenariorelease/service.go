// Package scenariorelease coordinates administrator release changes with resource work.
package scenariorelease

import (
	"context"
	"strings"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	policy "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenariorelease"
)

type Request struct {
	CampaignID      string            `json:"-"`
	Rules           bool              `json:"-"`
	ExpectedVersion int64             `json:"expected_version"`
	Key             string            `json:"idempotency_key"`
	Reason          string            `json:"reason"`
	Scenarios       []policy.Scenario `json:"scenarios,omitempty"`
	RevisionIDs     []string          `json:"revision_ids,omitempty"`
	Mode            policy.Mode       `json:"mode,omitempty"`
}
type Result struct {
	Version       int64    `json:"version"`
	AssignmentIDs []string `json:"assignment_ids"`
	Accepted      bool     `json:"accepted"`
}
type Conflict struct {
	Message  string
	Blockers []string
}

func (e *Conflict) Error() string       { return e.Message }
func (e *Conflict) UserMessage() string { return e.Message }

type Store interface {
	ChangeRelease(context.Context, Request, identity.Principal) (Result, error)
}
type Service struct {
	store       Store
	coordinator coordination.ResourceCoordinator
}

func New(store Store, c coordination.ResourceCoordinator) *Service { return &Service{store, c} }
func (s *Service) Change(ctx context.Context, in Request, p identity.Principal) (Result, error) {
	if !p.IsAdmin() || p.Kind != identity.User || p.TokenID != "" {
		return Result{}, identity.ErrForbidden
	}
	if err := in.Validate(); err != nil {
		return Result{}, err
	}
	var out Result
	err := s.coordinator.RunCampaign(ctx, in.CampaignID, func(ctx context.Context) error { var e error; out, e = s.store.ChangeRelease(ctx, in, p); return e })
	return out, err
}

// Validate is shared by the use case and the transactional persistence boundary.
func (in Request) Validate() error {
	if in.CampaignID == "" || in.ExpectedVersion < 1 || len(in.Key) < 1 || len(in.Key) > 128 || strings.TrimSpace(in.Reason) == "" || len(in.Reason) > 2000 {
		return &policy.Invalid{Message: "请填写操作原因、版本和幂等键"}
	}
	if in.Rules {
		if len(in.RevisionIDs) > 0 || in.Mode != "" {
			return &policy.Invalid{Message: "规则请求不能包含开放模式操作"}
		}
		if err := policy.Validate(in.Scenarios); err != nil {
			return err
		}
	} else {
		if len(in.Scenarios) > 0 || len(in.RevisionIDs) == 0 || (in.Mode != policy.Auto && in.Mode != policy.ForceOpen && in.Mode != policy.ForceClosed) {
			return &policy.Invalid{Message: "请选择赛题及有效发布模式"}
		}
		seen := map[string]bool{}
		for _, id := range in.RevisionIDs {
			if id == "" || seen[id] {
				return &policy.Invalid{Message: "赛题版本无效或重复"}
			}
			seen[id] = true
		}
	}
	return nil
}
