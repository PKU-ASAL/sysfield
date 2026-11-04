package buildcampaign

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/canary"
)

type ScenarioChange struct {
	CampaignID      string          `json:"-"`
	ExpectedVersion int64           `json:"expected_version"`
	IdempotencyKey  string          `json:"idempotency_key"`
	Scenarios       []ScenarioInput `json:"scenarios,omitempty"`
	MatchIDs        []string        `json:"match_ids,omitempty"`
	RevisionID      string          `json:"revision_id,omitempty"`
	Policy          string          `json:"policy"`
}
type ScenarioChangeResult struct {
	Version       int64    `json:"version"`
	AssignmentIDs []string `json:"assignment_ids"`
}
type ScenarioBlocker struct {
	MatchID      string `json:"match_id"`
	AssignmentID string `json:"assignment_id"`
}
type ScenarioConflict struct {
	Message  string
	Blockers []ScenarioBlocker
}

func (e *ScenarioConflict) Error() string       { return e.Message }
func (e *ScenarioConflict) UserMessage() string { return e.Message }
func (e *ScenarioConflict) Unwrap() error       { return ErrScenariosFrozen }

type ScenarioTarget struct{ MatchID, RedTeamID, BlueTeamID string }
type ImportedEnvironment struct {
	MatchID string
	Commit  AssignmentCommit
}
type ScenarioChangeStore interface {
	ScenarioTargets(context.Context, string, []string) ([]ScenarioTarget, error)
	ImportScenarios(context.Context, ScenarioChange, []ScenarioSnapshot, []ImportedEnvironment) (ScenarioChangeResult, error)
	RetireScenario(context.Context, ScenarioChange) (ScenarioChangeResult, error)
}
type ScenarioMutator interface {
	ImportScenarios(context.Context, []byte, ScenarioChange) (ScenarioChangeResult, error)
	RetireScenario(context.Context, ScenarioChange) (ScenarioChangeResult, error)
}

func (u *UseCase) CoordinateScenarios(c coordination.ResourceCoordinator) *UseCase {
	u.coordinator = c
	return u
}
func (u *UseCase) changeScope(ctx context.Context, id string, fn func(context.Context) error) error {
	if u.coordinator != nil {
		return u.coordinator.RunCampaign(ctx, id, fn)
	}
	return fn(ctx)
}
func validateChange(in ScenarioChange) error {
	if in.ExpectedVersion < 1 || len(in.IdempotencyKey) < 1 || len(in.IdempotencyKey) > 128 {
		return ErrInvalidCampaign
	}
	return nil
}
func (u *UseCase) ImportScenarios(ctx context.Context, key []byte, in ScenarioChange) (out ScenarioChangeResult, err error) {
	if err = validateChange(in); err != nil {
		return
	}
	if in.Policy != "restore" && in.Policy != "fresh" || len(in.Scenarios) == 0 || in.RevisionID != "" {
		return out, ErrInvalidCampaign
	}
	seen := map[string]bool{}
	for _, sc := range in.Scenarios {
		if strings.TrimSpace(sc.RevisionID) == "" || seen[sc.RevisionID] {
			return out, ErrInvalidCampaign
		}
		seen[sc.RevisionID] = true
	}
	seen = map[string]bool{}
	for _, id := range in.MatchIDs {
		if id == "" || seen[id] {
			return out, ErrInvalidCampaign
		}
		seen[id] = true
	}
	store, ok := u.store.(ScenarioChangeStore)
	if !ok {
		return out, fmt.Errorf("scenario changes are not configured")
	}
	err = u.changeScope(ctx, in.CampaignID, func(ctx context.Context) error {
		snapshots, resolved, e := u.resolveScenarios(ctx, in.Scenarios)
		if e != nil {
			return e
		}
		targets, e := store.ScenarioTargets(ctx, in.CampaignID, in.MatchIDs)
		if e != nil {
			return e
		}
		state, e := u.store.TeamState(ctx, in.CampaignID)
		if e != nil {
			return e
		}
		environments := []ImportedEnvironment{}
		for _, target := range targets {
			commits, e := deriveTeamAssignments(key, in.CampaignID, target.RedTeamID, state.WindowCloseAt, 0, resolved)
			if e != nil {
				return e
			}
			for i := range commits {
				a := &commits[i].Assignment
				a.ID = campaign.DeriveAssignmentID(in.CampaignID, target.MatchID, a.ScenarioRevisionID+"\x00"+in.IdempotencyKey)
				a.RuntimeIdentity = a.ScenarioRevisionID + ":" + a.ID
				a.RedTeamID = target.RedTeamID
				a.BlueTeamID = target.BlueTeamID
				a.ParticipantTeams = [2]string{target.RedTeamID, target.BlueTeamID}
				a.TopologyName, e = a.TopologyForGeneration(0)
				if e != nil {
					return e
				}
				names := []string{}
				for _, f := range a.CanaryFlags {
					names = append(names, f.Name)
				}
				commits[i].FlagInstances, a.InputsDigest, e = canary.DeriveInstances(key, a.ID, 0, names)
				if e != nil {
					return e
				}
				environments = append(environments, ImportedEnvironment{target.MatchID, commits[i]})
			}
		}
		out, e = store.ImportScenarios(ctx, in, snapshots, environments)
		return e
	})
	return
}
func (u *UseCase) RetireScenario(ctx context.Context, in ScenarioChange) (out ScenarioChangeResult, err error) {
	if err = validateChange(in); err != nil {
		return
	}
	if in.RevisionID == "" || in.Policy != "keep" && in.Policy != "hide" || len(in.Scenarios) > 0 || len(in.MatchIDs) > 0 {
		return out, ErrInvalidCampaign
	}
	store, ok := u.store.(ScenarioChangeStore)
	if !ok {
		return out, fmt.Errorf("scenario changes are not configured")
	}
	err = u.changeScope(ctx, in.CampaignID, func(ctx context.Context) error { var e error; out, e = store.RetireScenario(ctx, in); return e })
	return
}

// ChangeDigest includes the operation kind to reject cross-operation key reuse.
func ChangeDigest(kind string, in ScenarioChange) string {
	b, _ := json.Marshal(in)
	sum := sha256.Sum256(append([]byte(kind+"\x00"), b...))
	return hex.EncodeToString(sum[:])
}
