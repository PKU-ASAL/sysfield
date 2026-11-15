package postgres

import (
	"context"
	"encoding/json"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scoring"
	"github.com/jackc/pgx/v5"
	"time"
)

// lockedFlagAward is called after the campaign/team/assignment locks and flag
// validation. The objective row serializes first solves across different teams.
func lockedFlagAward(ctx context.Context, tx pgx.Tx, campaignID, assignmentID, teamID, objective string, base int) (int, int, time.Time, error) {
	var policy scoring.Policy
	var revision string
	err := tx.QueryRow(ctx, `SELECT c.scoring_policy,a.revision_id FROM campaigns c JOIN assignments a ON a.campaign_id=c.id WHERE a.id=$1`, assignmentID).Scan(&policy, &revision)
	if err != nil {
		return 0, 0, time.Time{}, err
	}
	policy, err = policy.Normalize()
	if err != nil {
		return 0, 0, time.Time{}, err
	}
	var at time.Time
	if policy.Mode == "fixed" {
		err = tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&at)
		return base, 0, at, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO scoring_objective_counters(campaign_id,revision_id,objective_key) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, campaignID, revision, objective)
	if err != nil {
		return 0, 0, at, err
	}
	var prior int
	err = tx.QueryRow(ctx, `SELECT solves FROM scoring_objective_counters WHERE campaign_id=$1 AND revision_id=$2 AND objective_key=$3 FOR UPDATE`, campaignID, revision, objective).Scan(&prior)
	if err != nil {
		return 0, 0, at, err
	}
	var score, order int
	err = tx.QueryRow(ctx, `SELECT awarded_score,solve_order,awarded_at FROM scoring_objective_solves WHERE campaign_id=$1 AND revision_id=$2 AND objective_key=$3 AND team_id=$4`, campaignID, revision, objective, teamID).Scan(&score, &order, &at)
	if err == nil {
		// A restart lineage earns the same locked amount but reaches that score now.
		err = tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&at)
		return score, order, at, err
	}
	if err != pgx.ErrNoRows {
		return 0, 0, at, err
	}
	award, err := policy.Award(base, prior)
	if err != nil {
		return 0, 0, at, err
	}
	raw, err := json.Marshal(policy)
	if err != nil {
		return 0, 0, at, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO scoring_objective_solves(campaign_id,revision_id,objective_key,team_id,solve_order,base_score,awarded_score,policy,awarded_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,clock_timestamp()) RETURNING awarded_at`, campaignID, revision, objective, teamID, prior+1, base, award.Score, raw).Scan(&at)
	if err != nil {
		return 0, 0, at, err
	}
	_, err = tx.Exec(ctx, `UPDATE scoring_objective_counters SET solves=solves+1 WHERE campaign_id=$1 AND revision_id=$2 AND objective_key=$3`, campaignID, revision, objective)
	return award.Score, prior + 1, at, err
}
