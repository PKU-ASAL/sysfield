// Package matchgroups exposes the aggregate Match read model. It is separate
// from the legacy per-assignment pairing reader while the storage transition
// keeps old scoring and seat rows intact.
package matchgroups

import "context"

type Environment struct {
	AssignmentID       string
	ScenarioRevisionID string
	Ordinal            int
}

type Group struct {
	ID                    string
	CampaignID            string
	RedTeamID             string
	BlueTeamID            string
	MaxActiveEnvironments int
	Environments          []Environment
}

type Reader interface {
	ListGroups(context.Context, string) ([]Group, error)
}

type ObserverWriter interface {
	SetObserver(context.Context, string, string, string) error
}
