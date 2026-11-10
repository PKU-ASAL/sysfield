// Package campaignquery defines application contracts shared by protocol and persistence adapters.
package campaignquery

import (
	"context"
	release "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenariorelease"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

type Team struct {
	Email     string `json:"email"`
	UserID    string `json:"user_id"`
	Activated bool   `json:"activated"`
	ID        string
	Name      string
}

type Scenario struct {
	Release      release.Rule
	RevisionID   string
	DisplayName  string
	Retired      bool
	CleanupState string
	Ordinal      int
}

// Summary omits the rosters needed only by the detail view.
type Summary struct {
	ID            string
	Name          string
	State         campaign.State
	Mode          campaign.Mode
	Disclosure    string
	WindowOpenAt  time.Time
	WindowCloseAt time.Time
	CleanupState  string
}

// Detail includes the committed team and scenario rosters.
type Detail struct {
	Campaign         campaign.Campaign
	Teams            []Team
	Scenarios        []Scenario
	RetiredScenarios []Scenario
}

type Reader interface {
	GetCampaignDetail(context.Context, string) (Detail, error)
	ListCampaigns(context.Context) ([]Summary, error)
}

type ParticipantReader interface {
	TeamName(context.Context, string, string) (string, error)
}
