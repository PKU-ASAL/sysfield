package dashboards

import (
	"context"
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"hash/fnv"
	"strings"
)

// InternalScoreboard adapts CyberField's immutable score ledger to the existing
// dashboard read contract while the UI migrates away from CTFd.
type InternalScoreboard struct {
	store    *postgres.ScoringStore
	campaign string
	ids      map[int]string
}

func NewInternalScoreboard(store *postgres.ScoringStore) *InternalScoreboard {
	return &InternalScoreboard{store: store, ids: map[int]string{}}
}
func accountID(team string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(team))
	return int(h.Sum32() & 0x7fffffff)
}
func (s *InternalScoreboard) Standings(ctx context.Context) ([]Standing, error) {
	all, err := s.store.AllStandings(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Standing, 0, len(all))
	for _, x := range all {
		s.ids[accountID(x.TeamID)] = x.TeamID
		parts := strings.SplitN(x.TeamID, ":", 2)
		name := x.TeamID
		if len(parts) == 2 {
			name = "[" + parts[0] + "] " + parts[1]
		}
		out = append(out, Standing{AccountID: accountID(x.TeamID), Name: name, Score: x.Score, Pos: len(out) + 1})
	}
	return out, nil
}
func (s *InternalScoreboard) TeamSolves(ctx context.Context, id int) ([]Solve, error) {
	team := s.ids[id]
	points, err := s.store.AllTeamHistory(ctx, team)
	if err != nil {
		return nil, err
	}
	out := make([]Solve, 0, len(points))
	for _, p := range points {
		out = append(out, Solve{Date: p.AwardedAt, Value: p.Score})
	}
	return out, nil
}
