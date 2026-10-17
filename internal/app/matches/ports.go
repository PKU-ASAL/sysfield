// Package matches defines the aggregate Match read and observer ports.
package matches

import "context"

type Environment struct {
	Retired            bool
	AssignmentID       string
	ScenarioRevisionID string
	Ordinal            int
}

type Match struct {
	ID                    string
	CampaignID            string
	RedTeamID             string
	BlueTeamID            string
	MaxActiveEnvironments int
	Environments          []Environment
}

type Reader interface {
	ListMatches(context.Context, string) ([]Match, error)
}

type ObserverWriter interface {
	SetObserver(context.Context, string, string, string) error
}
