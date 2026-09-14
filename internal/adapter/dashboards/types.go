package dashboards

import "time"

type Standing struct {
	Pos, AccountID, Score int
	Name                  string
	Members               []Member
}
type Member struct {
	Name  string
	Score int
}
type Solve struct {
	Date  time.Time
	Value int
}
