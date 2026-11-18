package adjustedscoring

import (
	"context"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"time"
)

var ErrConflict = errors.New("adjustment version or context conflict")
var ErrTargetContext = errors.New("adjustment target context conflict")
var ErrInvalid = errors.New("invalid adjustment request")
var ErrClosed = errors.New("adjustment acceptance closed")

type Config struct {
	Publisher   string    `json:"publisher"`
	AcceptUntil time.Time `json:"accept_until"`
}
type Command struct {
	RequestID             string `json:"request_id"`
	AssignmentID          string `json:"assignment_id"`
	RevisionID            string `json:"scenario_revision_id"`
	Generation            int    `json:"generation"`
	ObjectiveKey          string `json:"objective_key,omitempty"`
	Version               int64  `json:"version"`
	BPS                   *int   `json:"deduction_basis_points,omitempty"`
	UseEnvironmentDefault bool   `json:"use_environment_default,omitempty"`
	Reason                string `json:"reason,omitempty"`
}
type Receipt struct {
	RequestID       string `json:"request_id"`
	RequestVersion  int64  `json:"request_version"`
	AcceptedVersion int64  `json:"accepted_version"`
	AppliedVersion  int64  `json:"applied_version"`
}
type Award struct {
	ID              int64  `json:"award_id"`
	Objective       string `json:"objective_key"`
	Base            int64  `json:"base_score"`
	Net             int64  `json:"net_score"`
	AppliedBPS      int    `json:"applied_basis_points"`
	DeductionSource string `json:"deduction_source"`
}
type Adjustment struct {
	ObjectiveKey          string `json:"objective_key"`
	BPS                   int    `json:"deduction_basis_points"`
	AppliedBPS            int    `json:"applied_basis_points"`
	Accepted              int64  `json:"accepted_version"`
	Applied               int64  `json:"applied_version"`
	UseEnvironmentDefault bool   `json:"use_environment_default"`
	Status                string `json:"status"`
}
type Target struct {
	AssignmentID    string       `json:"assignment_id"`
	RevisionID      string       `json:"scenario_revision_id"`
	Generation      int          `json:"generation"`
	TeamID          string       `json:"team_id"`
	TeamName        string       `json:"team_name"`
	MatchID         string       `json:"match_id"`
	Name            string       `json:"display_name"`
	BPS             int          `json:"deduction_basis_points"`
	AppliedBPS      int          `json:"applied_basis_points"`
	Accepted        int64        `json:"accepted_version"`
	Applied         int64        `json:"applied_version"`
	Status          string       `json:"status"`
	CalculatedAt    *time.Time   `json:"calculated_at,omitempty"`
	BasisObservedAt *time.Time   `json:"basis_observed_at,omitempty"`
	Awards          []Award      `json:"awards"`
	Adjustments     []Adjustment `json:"objective_adjustments"`
}
type Standing struct {
	TeamID   string `json:"team_id"`
	Name     string `json:"team_name"`
	Base     int64  `json:"base_score"`
	Score    int64  `json:"score"`
	Position int    `json:"pos"`
}
type Snapshot struct {
	CampaignID string     `json:"campaign_id"`
	Enabled    bool       `json:"enabled"`
	Config     *Config    `json:"config,omitempty"`
	SnapshotAt time.Time  `json:"snapshot_at"`
	Targets    []Target   `json:"targets"`
	Standings  []Standing `json:"standings"`
	Next       string     `json:"next,omitempty"`
}

// TargetContext is the small, read-only context an external B-score publisher
// needs to construct or refresh its target map. It deliberately omits the
// progress root and award detail; those remain internal platform data.
type TargetContext struct {
	AssignmentID          string   `json:"assignment_id"`
	BlueTeamID            string   `json:"blue_team_id"`
	PreviousAssignmentIDs []string `json:"previous_assignment_ids"`
	RevisionID            string   `json:"scenario_revision_id"`
	Generation            int      `json:"generation"`
	ObjectiveKeys         []string `json:"objective_keys"`
	AcceptedVersion       int64    `json:"accepted_version"`
	AppliedVersion        int64    `json:"applied_version"`
}

type TargetPage struct {
	CampaignID string          `json:"campaign_id"`
	BlueTeamID string          `json:"blue_team_id,omitempty"`
	Targets    []TargetContext `json:"targets"`
	Next       string          `json:"next,omitempty"`
}

type Store interface {
	Configure(context.Context, identity.Principal, string, Config) error
	Accept(context.Context, identity.Principal, Command) (Receipt, error)
	Snapshot(context.Context, identity.Principal, string, string, int) (Snapshot, error)
	TargetContexts(context.Context, identity.Principal, string, string, int) (TargetPage, error)
	Tick(context.Context, int) error
}
