package postgres

import (
	"context"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/analysisquery"
)

func (r *AssignmentRepository) ListAnalysisEnvironments(ctx context.Context, campaignID, after string, limit int) (analysisquery.Page, error) {
	out := analysisquery.Page{Environments: []analysisquery.Environment{}}
	if campaignID == "" || limit < 1 || limit > 100 || len(after) > 128 {
		return out, errors.New("invalid analysis directory bounds")
	}
	rows, err := r.pool.Query(ctx, `SELECT a.campaign_id,m.id,s.team_id,t.name,a.id,a.revision_id,
 COALESCE(NULLIF(cs.display_name,''),sc.metadata->>'name',a.revision_id),a.generation,a.retired_at IS NOT NULL
 FROM assignments a JOIN assignment_match_scope m ON m.assignment_id=a.id
 JOIN match_seats s ON s.match_id=m.id AND s.role='red' AND s.campaign_id=a.campaign_id
 JOIN campaign_teams t ON t.campaign_id=a.campaign_id AND t.team_id=s.team_id
 JOIN scenarios sc ON sc.revision_id=a.revision_id
 LEFT JOIN campaign_scenarios cs ON cs.campaign_id=a.campaign_id AND cs.revision_id=a.revision_id
 WHERE a.campaign_id=$1 AND a.id>$2 ORDER BY a.id LIMIT $3`, campaignID, after, limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var x analysisquery.Environment
		if err = rows.Scan(&x.CampaignID, &x.MatchID, &x.RedTeamID, &x.RedTeamName, &x.AssignmentID, &x.RevisionID, &x.Name, &x.Generation, &x.Retired); err != nil {
			return out, err
		}
		out.Environments = append(out.Environments, x)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	if len(out.Environments) > limit {
		out.Environments = out.Environments[:limit]
		out.Next = out.Environments[limit-1].AssignmentID
	}
	return out, nil
}
