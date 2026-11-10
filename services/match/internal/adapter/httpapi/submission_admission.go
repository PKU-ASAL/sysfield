package httpapi

import "sync"

type submissionAdmission struct {
	accepted, rejected     uint64
	mu                     sync.Mutex
	active, total, perTeam int
	teams                  map[string]int
}

func newSubmissionAdmission(total, perTeam int) *submissionAdmission {
	return &submissionAdmission{total: total, perTeam: perTeam, teams: map[string]int{}}
}
func (a *submissionAdmission) acquire(key string) (func(), bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.active >= a.total || a.teams[key] >= a.perTeam {
		a.rejected++
		return nil, false
	}
	a.accepted++
	a.active++
	a.teams[key]++
	var once sync.Once
	return func() {
		once.Do(func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			a.active--
			a.teams[key]--
			if a.teams[key] == 0 {
				delete(a.teams, key)
			}
		})
	}, true
}

func (a *submissionAdmission) snapshot() map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	return map[string]any{"in_flight": a.active, "capacity": a.total, "per_team_capacity": a.perTeam, "accepted": a.accepted, "rejected": a.rejected}
}
