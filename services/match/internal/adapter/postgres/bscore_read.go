package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	bs "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/adjustedscoring"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/jackc/pgx/v5"
	"sort"
	"time"
)

func (s *BScoreStore) Snapshot(ctx context.Context, p identity.Principal, cid, after string, limit int) (bs.Snapshot, error) {
	out := bs.Snapshot{CampaignID: cid, Targets: []bs.Target{}, Standings: []bs.Standing{}}
	if cid == "" || limit < 1 || limit > 100 || len(after) > 128 {
		return out, bs.ErrInvalid
	}
	allowed := p.IsAdmin() && p.TokenID == "" || p.TokenID == "" && p.CampaignID == cid && p.TeamID != "" || authorization.CanAnalyzeObservations(p, cid)
	if p.Kind == identity.Service && p.Bounds.CampaignID == cid && authorization.Check(p, "scoring:adjustment:write", identity.Bounds{CampaignID: cid}) == nil {
		allowed = true
	}
	if !allowed {
		return out, identity.ErrForbidden
	}
	tx, e := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if e != nil {
		return out, e
	}
	defer tx.Rollback(ctx)
	if _, e = tx.Exec(ctx, `SET LOCAL statement_timeout='5s'`); e != nil {
		return out, e
	}
	if e = tx.QueryRow(ctx, `SELECT statement_timestamp(),pg_current_snapshot()::text`).Scan(&out.SnapshotAt, new(string)); e != nil {
		return out, e
	}
	var config bs.Config
	e = tx.QueryRow(ctx, `SELECT publisher,accept_until FROM bscore_campaigns WHERE campaign_id=$1`, cid).Scan(&config.Publisher, &config.AcceptUntil)
	if errors.Is(e, pgx.ErrNoRows) {
		return out, nil
	}
	if e != nil {
		return out, e
	}
	out.Enabled = true
	if p.IsAdmin() || p.Kind == identity.Service {
		out.Config = &config
	}
	rows, e := tx.Query(ctx, `SELECT t.team_id,t.name,COALESCE(SUM(b.base_score) FILTER(WHERE b.included),0),COALESCE(SUM(b.net_score) FILTER(WHERE b.included),0)
 FROM campaign_teams t LEFT JOIN bscore_targets b ON b.campaign_id=t.campaign_id AND b.team_id=t.team_id
 WHERE t.campaign_id=$1 AND EXISTS(SELECT 1 FROM match_seats s WHERE s.campaign_id=t.campaign_id AND s.team_id=t.team_id AND s.role='red')
 GROUP BY t.team_id,t.name`, cid)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		var x bs.Standing
		if e = rows.Scan(&x.TeamID, &x.Name, &x.Base, &x.Score); e != nil {
			rows.Close()
			return out, e
		}
		out.Standings = append(out.Standings, x)
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return out, e
	}
	sort.Slice(out.Standings, func(i, j int) bool {
		a, b := out.Standings[i], out.Standings[j]
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		return a.TeamID < b.TeamID
	})
	for i := range out.Standings {
		out.Standings[i].Position = i + 1
		if i > 0 && out.Standings[i].Score == out.Standings[i-1].Score {
			out.Standings[i].Position = out.Standings[i-1].Position
		}
	}
	// Public leaderboard totals are campaign-wide; detailed objective data remains
	// administrator/service only, or restricted to the caller's red/observer Match.
	rows, e = tx.Query(ctx, `SELECT b.assignment_id,b.revision_id,b.generation,b.team_id,t.name,b.match_id,b.display_name,b.bps,b.applied_bps,b.accepted_version,b.applied_version,b.dirty,b.calculated_at,b.observed_at,b.awards,
 COALESCE((SELECT jsonb_agg(jsonb_build_object('objective_key',oa.objective_key,'deduction_basis_points',oa.bps,'applied_basis_points',oa.applied_bps,'accepted_version',oa.accepted_version,'applied_version',oa.applied_version,'use_environment_default',oa.use_environment_default,'dirty',oa.dirty) ORDER BY oa.objective_key) FROM bscore_objective_adjustments oa WHERE oa.progress_root=b.progress_root),'[]'::jsonb)
 FROM bscore_targets b JOIN campaign_teams t ON t.campaign_id=b.campaign_id AND t.team_id=b.team_id
 WHERE b.campaign_id=$1 AND b.included AND b.assignment_id>$2 AND ($4 OR EXISTS(
 SELECT 1 FROM matches m LEFT JOIN match_observers o ON o.match_id=m.id WHERE m.id=b.match_id AND (m.red_team_id=$5 OR COALESCE(o.team_id,m.blue_team_id)=$5)))
 ORDER BY b.assignment_id LIMIT $3`, cid, after, limit+1, p.IsAdmin() || p.Kind == identity.Service, p.TeamID)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		x := bs.Target{Adjustments: []bs.Adjustment{}}
		var dirty bool
		var raw, rawAdjustments []byte
		if e = rows.Scan(&x.AssignmentID, &x.RevisionID, &x.Generation, &x.TeamID, &x.TeamName, &x.MatchID, &x.Name, &x.BPS, &x.AppliedBPS, &x.Accepted, &x.Applied, &dirty, &x.CalculatedAt, &x.BasisObservedAt, &raw, &rawAdjustments); e != nil {
			rows.Close()
			return out, e
		}
		if e = json.Unmarshal(raw, &x.Awards); e != nil {
			rows.Close()
			return out, e
		}
		// Pre-036 projections used one environment ratio for every award.
		for i := range x.Awards {
			if x.Awards[i].DeductionSource == "" {
				x.Awards[i].AppliedBPS = x.AppliedBPS
				x.Awards[i].DeductionSource = "environment"
			}
		}
		var adjustments []struct {
			ObjectiveKey          string `json:"objective_key"`
			BPS                   int    `json:"deduction_basis_points"`
			AppliedBPS            int    `json:"applied_basis_points"`
			Accepted              int64  `json:"accepted_version"`
			Applied               int64  `json:"applied_version"`
			UseEnvironmentDefault bool   `json:"use_environment_default"`
			Dirty                 bool   `json:"dirty"`
		}
		if e = json.Unmarshal(rawAdjustments, &adjustments); e != nil {
			rows.Close()
			return out, e
		}
		hasInstruction := x.Accepted > 0
		for _, rawAdjustment := range adjustments {
			hasInstruction = hasInstruction || rawAdjustment.Accepted > 0
			dirty = dirty || rawAdjustment.Dirty || rawAdjustment.Accepted > rawAdjustment.Applied
			a := bs.Adjustment{ObjectiveKey: rawAdjustment.ObjectiveKey, BPS: rawAdjustment.BPS, AppliedBPS: rawAdjustment.AppliedBPS, Accepted: rawAdjustment.Accepted, Applied: rawAdjustment.Applied, UseEnvironmentDefault: rawAdjustment.UseEnvironmentDefault}
			a.Status = "current"
			if a.Accepted == 0 {
				a.Status = "no_instruction"
			} else if rawAdjustment.Dirty || a.Applied < a.Accepted {
				a.Status = "pending"
			}
			x.Adjustments = append(x.Adjustments, a)
		}
		if !p.IsAdmin() && p.Kind != identity.Service {
			x.Adjustments = []bs.Adjustment{}
			for i := range x.Awards {
				x.Awards[i].Objective = fmt.Sprintf("计分点 %d", i+1)
			}
		}
		x.Status = "current"
		if !hasInstruction {
			x.Status = "no_instruction"
		}
		if dirty || x.CalculatedAt == nil {
			x.Status = "pending"
		}
		if x.BasisObservedAt != nil && out.SnapshotAt.Sub(*x.BasisObservedAt) > time.Minute {
			x.Status = "stale"
		}
		out.Targets = append(out.Targets, x)
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return out, e
	}
	if len(out.Targets) > limit {
		out.Targets = out.Targets[:limit]
		out.Next = out.Targets[limit-1].AssignmentID
	}
	return out, tx.Commit(ctx)
}
