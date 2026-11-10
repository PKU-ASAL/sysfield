package postgres

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/submissionquery"
)

func (s *ScoringStore) List(ctx context.Context, campaign, team, before string, limit int) (submissionquery.Page, error) {
	out := submissionquery.Page{Items: []submissionquery.Item{}}
	if limit < 1 || limit > 100 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `SELECT id,occurred_at,campaign_id,team_id,subject_id,credential_id,assignment_id,match_id,generation,objective_key,result,score_delta,foreign_team_id,auth_method,source_login_id FROM flag_submissions WHERE campaign_id=$1 AND ($2='' OR team_id=$2) AND ($3='' OR (occurred_at,id)<(SELECT occurred_at,id FROM flag_submissions WHERE id=NULLIF($3,'')::uuid AND campaign_id=$1)) ORDER BY occurred_at DESC,id DESC LIMIT $4`, campaign, team, before, limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item submissionquery.Item
		if err = rows.Scan(&item.ID, &item.OccurredAt, &item.CampaignID, &item.TeamID, &item.SubjectID, &item.CredentialID, &item.AssignmentID, &item.MatchID, &item.Generation, &item.ObjectiveKey, &item.Result, &item.ScoreDelta, &item.ForeignTeamID, &item.AuthMethod, &item.SourceLoginID); err != nil {
			return out, err
		}
		out.Items = append(out.Items, item)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	if len(out.Items) > limit {
		out.Items = out.Items[:limit]
		out.Next = out.Items[limit-1].ID
	}
	return out, nil
}
