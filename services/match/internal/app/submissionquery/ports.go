package submissionquery

import (
	"context"
	"time"
)

type Item struct {
	AuthMethod    string    `json:"auth_method,omitempty"`
	SourceLoginID string    `json:"source_login_id,omitempty"`
	ID            string    `json:"id"`
	OccurredAt    time.Time `json:"occurred_at"`
	CampaignID    string    `json:"campaign_id"`
	TeamID        string    `json:"team_id"`
	SubjectID     string    `json:"subject_id"`
	CredentialID  string    `json:"credential_id,omitempty"`
	AssignmentID  string    `json:"assignment_id"`
	MatchID       string    `json:"match_id"`
	Generation    *int      `json:"generation,omitempty"`
	ObjectiveKey  string    `json:"objective_key,omitempty"`
	Result        string    `json:"result"`
	ScoreDelta    int       `json:"score_delta"`
	ForeignTeamID string    `json:"foreign_team_id,omitempty"`
}
type Page struct {
	Items []Item `json:"items"`
	Next  string `json:"next,omitempty"`
}
type Reader interface {
	List(context.Context, string, string, string, int) (Page, error)
}
