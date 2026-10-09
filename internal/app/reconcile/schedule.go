package reconcile

import (
	"context"
	"fmt"
	"github.com/pku-asal/cyberfield/internal/app/coordination"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"sync"
	"time"
)

type scheduledResult struct {
	record AssignmentRecord
	name   string
	err    error
}

// schedule queues each team once. A worker processes one candidate and then
// returns the team's next candidate to the dispatcher tail; queued work for one
// team can never consume all workers by waiting on the same team lock.
func (l *Loop) schedule(ctx context.Context, exec *executor, records []AssignmentRecord, workers int) []scheduledResult {
	groups := map[coordination.ParticipantScope][]AssignmentRecord{}
	order := []coordination.ParticipantScope{}
	for _, r := range records {
		k := (coordination.ParticipantScope{CampaignID: r.Assignment.CampaignID, TeamIDs: r.Assignment.ParticipantTeams}).Normalized()
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], r)
	}
	type job struct {
		k coordination.ParticipantScope
		r AssignmentRecord
	}
	type completed struct {
		job    job
		result scheduledResult
	}
	jobs := make(chan job)
	done := make(chan completed, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				done <- completed{j, l.executeCandidate(ctx, exec, j.k, j.r)}
			}
		}()
	}
	out := make([]scheduledResult, 0, len(records))
	active := 0
	activeScopes := map[coordination.ParticipantScope]bool{}
	for len(order) > 0 || active > 0 {
		var send chan job
		var next job
		selected := nextScopeIndex(order, activeScopes)
		if selected >= 0 {
			key := order[selected]
			send = jobs
			next = job{key, groups[key][0]}
		}

		select {
		case send <- next:
			order = append(order[:selected], order[selected+1:]...)
			activeScopes[next.k] = true
			groups[next.k] = groups[next.k][1:]
			active++
		case result := <-done:
			active--
			delete(activeScopes, result.job.k)
			out = append(out, result.result)
			if len(groups[result.job.k]) > 0 {
				order = append(order, result.job.k)
			} else {
				delete(groups, result.job.k)
			}
		}
	}
	close(jobs)
	wg.Wait()
	return out
}
func (l *Loop) executeCandidate(ctx context.Context, exec *executor, key coordination.ParticipantScope, candidate AssignmentRecord) scheduledResult {
	result := scheduledResult{record: candidate}
	result.name, _ = campaign.DeriveTopologyName(candidate.Assignment.CampaignID, candidate.Assignment.TeamID, candidate.Assignment.ScenarioRevisionID, candidate.Assignment.Generation)
	timeout := l.stepTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	run := func(inner context.Context) error {
		fresh, ok, err := l.reread(inner, candidate.Assignment.ID)
		if err != nil {
			return fmt.Errorf("reread assignment: %w", err)
		}
		if !ok {
			return fmt.Errorf("assignment disappeared before execution")
		}
		if fresh.Assignment.CampaignID != key.CampaignID || (coordination.ParticipantScope{CampaignID: fresh.Assignment.CampaignID, TeamIDs: fresh.Assignment.ParticipantTeams}).Normalized() != key.Normalized() {
			return fmt.Errorf("assignment scope changed")
		}
		result.record = fresh
		result.name, err = l.processRecord(inner, exec, fresh)
		return err
	}
	result.err = l.resources.RunParticipants(ctx, key, run)
	return result
}

// Queue conflicts stay in the dispatcher rather than occupying a worker while
// waiting on a participant already running. Earlier conflicting waiters win.
func nextScopeIndex(order []coordination.ParticipantScope, active map[coordination.ParticipantScope]bool) int {
	for i, key := range order {
		blocked := false
		for running := range active {
			if key.Conflicts(running) {
				blocked = true
				break
			}
		}
		if !blocked {
			for _, earlier := range order[:i] {
				if key.Conflicts(earlier) {
					blocked = true
					break
				}
			}
		}
		if !blocked {
			return i
		}
	}
	return -1
}
