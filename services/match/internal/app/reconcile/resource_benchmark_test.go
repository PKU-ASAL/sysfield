package reconcile_test

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

type measuredObserver struct {
	*fakeSysbox
	slow, target  string
	started       time.Time
	mu            sync.Mutex
	targetLatency time.Duration
}

func (s *measuredObserver) Observe(ctx context.Context, name string) (*campaign.TopologyStatus, error) {
	if name == s.slow {
		timer := time.NewTimer(2 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	if name == s.target {
		s.mu.Lock()
		s.targetLatency = time.Since(s.started)
		s.mu.Unlock()
	}
	return s.fakeSysbox.Observe(ctx, name)
}

// Synthetic comparison only: fixed 2ms observer latency for one ready team.
// No provider calls, Apply admission, or production latency guarantees.
func BenchmarkResourceTeamProgress(b *testing.B) {
	for _, teams := range []int{1, 10, 50} {
		for _, workers := range []int{1, 2, 4} {
			b.Run(fmt.Sprintf("teams=%d/workers=%d", teams, workers), func(b *testing.B) {
				times := make([]time.Duration, 0, b.N)
				for range b.N {
					b.StopTimer()
					records := make([]reconcile.AssignmentRecord, teams)
					box := &measuredObserver{fakeSysbox: newFakeSysbox()}
					ready := campaign.OutcomeReady
					for i := range teams {
						a := testAssignment(fmt.Sprintf("a-%03d", i), 0, loopNow.Add(time.Hour))
						a.TeamID = fmt.Sprintf("team-%d", i)
						a.Outcome = &ready
						name, err := campaign.DeriveTopologyName(a.CampaignID, a.TeamID, a.ScenarioRevisionID, 0)
						if err != nil {
							b.Fatal(err)
						}
						if i == 0 {
							box.slow = name
						}
						if i == min(1, teams-1) {
							box.target = name
						}
						box.setStatus(name, campaign.TopologyStatus{Name: name, Phase: campaign.PhaseReady})
						records[i] = reconcile.AssignmentRecord{Assignment: a, CampaignState: campaign.StateOpen}
					}
					loop := newTestLoop(newFakeAssignmentStore(records...), box, &fakeEventAppender{}, newFakeClock(loopNow), nil).CoordinateResources(coordination.NewResources()).WithWorkers(workers)
					box.started = time.Now()
					b.StartTimer()
					if _, err := loop.RunRound(b.Context()); err != nil {
						b.Fatal(err)
					}
					box.mu.Lock()
					times = append(times, box.targetLatency)
					box.mu.Unlock()
				}
				b.StopTimer()
				sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
				b.ReportMetric(float64(times[(len(times)*95+99)/100-1].Nanoseconds()), "p95-other-team-ns")
			})
		}
	}
}
