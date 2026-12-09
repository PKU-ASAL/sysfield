package postgres_test

import (
	"context"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
)

// A lifecycle writer owns the team row before taking the assignment. Wait for
// the contender to block on that team, then prove it has not already locked
// the assignment. NOWAIT turns a deterministic lock inversion into an immediate
// failure without waiting for PostgreSQL's deadlock detector.
func TestScoringAndCredentialsFollowLifecycleLockOrder(t *testing.T) {
	pool := testPool(t)
	for _, kind := range []string{"scoring", "credential"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
			if kind == "credential" {
				_, err := pool.Exec(ctx, `UPDATE assignments SET outcome='ready' WHERE id=$1`, f.AssignmentID)
				require.NoError(t, err)
			}
			var userID string
			require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,status) VALUES('lock-order-test','approved') RETURNING id`).Scan(&userID))
			_, err := pool.Exec(ctx, `UPDATE campaign_teams SET member_user_id=$1 WHERE campaign_id=$2 AND team_id=$3`, userID, f.CampaignID, f.TeamID)
			require.NoError(t, err)
			p := identity.Principal{Kind: identity.User, SubjectID: userID, CampaignID: f.CampaignID, TeamID: f.TeamID}
			blocker, err := pool.Begin(ctx)
			require.NoError(t, err)
			defer blocker.Rollback(context.Background())
			var pid int
			require.NoError(t, blocker.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid))
			_, err = blocker.Exec(ctx, `SELECT team_id FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2 FOR UPDATE`, f.CampaignID, f.TeamID)
			require.NoError(t, err)
			done := make(chan error, 1)
			go func() {
				if kind == "scoring" {
					_, e := postgres.NewScoringStore(pool).Submit(ctx, nil, p, f.AssignmentID, "wrong")
					done <- e
					return
				}
				subject := p
				subject.Scopes = []string{authorization.FlagSubmit}
				subject.Bounds = identity.Bounds{CampaignID: f.CampaignID, TeamID: f.TeamID, AssignmentID: f.AssignmentID}
				_, _, e := credentials.New(postgres.NewSecurityStore(pool)).Issue(ctx, p, credentials.Token{Name: "Agent", Principal: subject, ExpiresAt: time.Now().Add(time.Minute)})
				done <- e
			}()
			// Synchronize using PostgreSQL's actual wait graph, not goroutine timing.
			ticker := time.NewTicker(time.Millisecond)
			defer ticker.Stop()
			for {
				var waiting bool
				require.NoError(t, pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)))`, pid).Scan(&waiting))
				if waiting {
					break
				}
				select {
				case <-ticker.C:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
			_, err = blocker.Exec(ctx, `SELECT id FROM assignments WHERE id=$1 FOR UPDATE NOWAIT`, f.AssignmentID)
			require.NoError(t, err, "contender acquired assignment before waiting for team: lifecycle deadlock")
			require.NoError(t, blocker.Commit(ctx))
			require.NoError(t, <-done)
		})
	}
}
