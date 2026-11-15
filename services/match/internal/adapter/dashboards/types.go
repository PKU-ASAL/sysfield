package dashboards

import "time"

type Standing struct {
	Pos        int
	CampaignID string
	TeamID     string
	TeamName   string
	Name       string
	Score      int
	ReachedAt  *time.Time
	Members    []Member
}
type Member struct {
	Name  string
	Score int
}
type Solve struct {
	Date  time.Time
	Value int
}
