package postgres

import (
	"context"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/enrollment"
)

func (s *TeamEnrollmentStore) Rename(ctx context.Context, input enrollment.NameChange) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var role, status, state, previous string
	if err = tx.QueryRow(ctx, `SELECT role,status FROM users WHERE id=$1`, input.ActorID).Scan(&role, &status); err != nil {
		return err
	}
	if status != "approved" || (role != "admin" && role != "super_admin") {
		return errors.New("administrator required")
	}
	if err = tx.QueryRow(ctx, `SELECT state FROM campaigns WHERE id=$1 FOR SHARE`, input.CampaignID).Scan(&state); err != nil {
		return err
	}
	if state != "committed" && state != "open" {
		return errors.New("比赛当前不能修改队名")
	}
	if err = tx.QueryRow(ctx, `SELECT name FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2 FOR UPDATE`, input.CampaignID, input.TeamID).Scan(&previous); err != nil {
		return err
	}
	if previous != input.ExpectedName {
		return errors.New("队名已变更，请刷新后重试")
	}
	if previous == input.Name {
		return tx.Commit(ctx)
	}
	if _, err = tx.Exec(ctx, `UPDATE campaign_teams SET name=$3 WHERE campaign_id=$1 AND team_id=$2`, input.CampaignID, input.TeamID, input.Name); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO team_identity_events(campaign_id,team_id,action,actor,metadata) VALUES($1,$2,'rename',$3,jsonb_build_object('previous',$4::text,'name',$5::text))`, input.CampaignID, input.TeamID, input.ActorID, previous, input.Name); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
