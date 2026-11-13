package postgres

import (
	"context"
	"encoding/json"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/scoring"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/jackc/pgx/v5"
)

func (s *ScoringStore) Progress(ctx context.Context, p identity.Principal, id string) (scoring.Progress, error) {
	out := scoring.Progress{Items: []scoring.ProgressItem{}}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	raw, err := authorizeFlagStatus(ctx, tx, p, id)
	if err != nil {
		return out, err
	}
	var flags []struct {
		Name string `json:"name"`
	}
	if len(raw) > 0 {
		if err = json.Unmarshal(raw, &flags); err != nil {
			return out, err
		}
	}
	for i, f := range flags {
		item := scoring.ProgressItem{Number: i + 1}
		err = tx.QueryRow(ctx, `SELECT awarded_score,awarded_at FROM score_awards WHERE progress_root=(SELECT progress_root FROM assignments WHERE id=$1) AND objective_key=$2 AND kind='flag'`, id, f.Name).Scan(&item.Score, &item.SolvedAt)
		if err != nil && err != pgx.ErrNoRows {
			return out, err
		}
		if err == nil {
			item.Solved = true
			out.Solved++
			out.Score += item.Score
		}
		out.Items = append(out.Items, item)
	}
	return out, tx.Commit(ctx)
}

// Both progress and attempt history use the current fixed red seat and membership.
func authorizeFlagStatus(ctx context.Context, tx pgx.Tx, p identity.Principal, id string) ([]byte, error) {
	var resource identity.Bounds
	resource.AssignmentID = id
	var raw []byte
	err := tx.QueryRow(ctx, `SELECT a.campaign_id,red.team_id,a.generation,a.canary_variable FROM assignments a JOIN assignment_match_scope m ON m.assignment_id=a.id JOIN match_seats red ON red.match_id=m.id AND red.role='red' WHERE a.id=$1 AND a.history_visible`, id).Scan(&resource.CampaignID, &resource.TeamID, &resource.Generation, &raw)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, scoring.ErrNotFound
		}
		return nil, err
	}
	if err = authorization.Check(p, authorization.FlagSubmit, resource); err != nil {
		return nil, err
	}
	if p.Kind == identity.User && !p.IsAdmin() {
		var member bool
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2 AND member_user_id=$3)`, resource.CampaignID, resource.TeamID, p.SubjectID).Scan(&member)
		if err != nil {
			return nil, err
		}
		if !member {
			return nil, identity.ErrForbidden
		}
	}
	return raw, nil
}
