package analysisquery

import "context"

type Environment struct {
	CampaignID   string `json:"campaign_id"`
	MatchID      string `json:"match_id"`
	RedTeamID    string `json:"red_team_id"`
	RedTeamName  string `json:"red_team_name"`
	AssignmentID string `json:"assignment_id"`
	RevisionID   string `json:"scenario_revision_id"`
	Name         string `json:"display_name"`
	Generation   int    `json:"generation"`
	Retired      bool   `json:"retired"`
}
type Page struct {
	Environments []Environment `json:"environments"`
	Next         string        `json:"next,omitempty"`
}
type Reader interface {
	ListAnalysisEnvironments(context.Context, string, string, int) (Page, error)
}
