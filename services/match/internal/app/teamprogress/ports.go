package teamprogress

import (
	"context"
	release "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenariorelease"
	"time"
)

type Goal struct {
	Number          int        `json:"number"`
	Key             string     `json:"key"`
	Points          int        `json:"points"`
	Solved          bool       `json:"solved"`
	SolvedAt        *time.Time `json:"solved_at,omitempty"`
	AwardGeneration *int       `json:"award_generation,omitempty"`
}
type Lane struct {
	AssignmentID       string           `json:"assignment_id"`
	RevisionID         string           `json:"revision_id"`
	Name               string           `json:"name"`
	Ordinal            int              `json:"ordinal"`
	Generation         int              `json:"generation"`
	State              string           `json:"state"`
	Release            release.Decision `json:"release"`
	Goals              []Goal           `json:"goals"`
	Solved             int              `json:"solved"`
	Total              int              `json:"total"`
	ForeignSubmissions int              `json:"foreign_submissions"`
}
type Match struct {
	ID         string `json:"id"`
	Role       string `json:"role"`
	RedTeamID  string `json:"red_team_id"`
	RedName    string `json:"red_name"`
	BlueTeamID string `json:"blue_team_id,omitempty"`
	BlueName   string `json:"blue_name,omitempty"`
	Lanes      []Lane `json:"lanes"`
}
type Team struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Email     string  `json:"email,omitempty"`
	UserID    string  `json:"user_id"`
	Activated bool    `json:"activated"`
	Matches   []Match `json:"matches"`
}
type Page struct {
	SnapshotAt time.Time `json:"snapshot_at"`
	Teams      []Team    `json:"teams"`
	Next       string    `json:"next,omitempty"`
}
type Reader interface {
	ProgressTeams(context.Context, string, string, string, int) (Page, error)
}
