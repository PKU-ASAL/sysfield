package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	bs "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/adjustedscoring"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/jackc/pgx/v5"
)

// canonicalBScoreAssignment selects the same assignment for a progress root as
// the worker. A live replacement wins, otherwise the latest retired member can
// still accept adjustments if it retains scoring eligibility.
const canonicalBScoreAssignment = `
 SELECT candidate.id FROM assignments candidate JOIN match_environments env ON env.assignment_id=candidate.id
 WHERE candidate.progress_root=%s
 ORDER BY (candidate.retired_at IS NULL) DESC,env.created_at DESC,candidate.id DESC LIMIT 1`

// TargetContexts returns only the current assignment identity and objective
// names needed by an external publisher to refresh target-map.json.
func (s *BScoreStore) TargetContexts(ctx context.Context, p identity.Principal, campaignID, after string, limit int) (bs.TargetPage, error) {
	out := bs.TargetPage{CampaignID: campaignID, Targets: []bs.TargetContext{}}
	if campaignID == "" || limit < 1 || limit > 100 || len(after) > 128 {
		return out, bs.ErrInvalid
	}
	allowed := p.IsAdmin() && p.TokenID == ""
	if p.Kind == identity.Service && p.Bounds.CampaignID == campaignID && p.Bounds.AssignmentID == "" && p.Bounds.Generation == 0 &&
		authorization.Check(p, "scoring:adjustment:write", identity.Bounds{CampaignID: campaignID, TeamID: p.Bounds.TeamID}) == nil {
		allowed = true
		out.BlueTeamID = p.Bounds.TeamID
	}
	if !allowed {
		return out, identity.ErrForbidden
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SET LOCAL statement_timeout='5s'`); err != nil {
		return out, err
	}
	rows, err := tx.Query(ctx, fmt.Sprintf(`
SELECT a.id,a.revision_id,a.generation,a.canary_variable,
       COALESCE(b.accepted_version,0),COALESCE(b.applied_version,0),COALESCE(blue.team_id,''),
       ARRAY(SELECT prev.id FROM assignments prev
             JOIN assignment_match_scope pm ON pm.assignment_id=prev.id AND pm.id=m.id AND pm.campaign_id=m.campaign_id
             WHERE prev.progress_root=a.progress_root AND prev.id<>a.id AND prev.retired_at IS NOT NULL
             ORDER BY prev.id)
FROM assignments a
JOIN assignment_match_scope m ON m.assignment_id=a.id AND m.campaign_id=a.campaign_id
LEFT JOIN match_seats blue ON blue.match_id=m.id AND blue.campaign_id=m.campaign_id AND blue.role='blue'
LEFT JOIN bscore_targets b ON b.progress_root=a.progress_root
WHERE a.campaign_id=$1 AND a.score_included AND a.id>$2
  AND ($4='' OR blue.team_id=$4)
  AND EXISTS (SELECT 1 FROM bscore_campaigns c WHERE c.campaign_id=a.campaign_id)
  AND a.id=(%s)
ORDER BY a.id LIMIT $3`, fmt.Sprintf(canonicalBScoreAssignment, "a.progress_root")), campaignID, after, limit+1, out.BlueTeamID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		item := bs.TargetContext{ObjectiveKeys: []string{}}
		var raw string
		if err = rows.Scan(&item.AssignmentID, &item.RevisionID, &item.Generation, &raw, &item.AcceptedVersion, &item.AppliedVersion, &item.BlueTeamID, &item.PreviousAssignmentIDs); err != nil {
			return out, err
		}
		var flags []struct {
			Name string `json:"name"`
		}
		if raw != "" && raw != "null" {
			if err = json.Unmarshal([]byte(raw), &flags); err != nil {
				return out, errors.New("invalid assignment objective metadata")
			}
		}
		for _, flag := range flags {
			if flag.Name != "" {
				item.ObjectiveKeys = append(item.ObjectiveKeys, flag.Name)
			}
		}
		sort.Strings(item.ObjectiveKeys)
		out.Targets = append(out.Targets, item)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	if len(out.Targets) > limit {
		out.Targets = out.Targets[:limit]
		out.Next = out.Targets[len(out.Targets)-1].AssignmentID
	}
	return out, tx.Commit(ctx)
}
