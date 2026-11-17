package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	bs "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/adjustedscoring"
	core "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/adjustedscoring"
	"github.com/jackc/pgx/v5"
)

// Tick discovers a bounded batch then handles each target in a short transaction.
// Row locks act as durable claims: connection loss rolls back, so no lease renewal
// protocol is needed. It never locks or writes an A award or assignment.
func (s *BScoreStore) Tick(ctx context.Context, limit int) error {
	if limit < 1 || limit > 100 {
		return bs.ErrInvalid
	}
	_, e := s.pool.Exec(ctx, `INSERT INTO bscore_targets(progress_root,campaign_id,assignment_id,revision_id,generation,team_id,match_id,display_name)
 SELECT a.progress_root,a.campaign_id,a.id,a.revision_id,a.generation,seat.team_id,m.id,COALESCE(cs.display_name,a.revision_id)
 FROM assignments a JOIN bscore_campaigns c ON c.campaign_id=a.campaign_id
 JOIN assignment_match_scope m ON m.assignment_id=a.id JOIN match_seats seat ON seat.match_id=m.id AND seat.role='red' AND seat.campaign_id=a.campaign_id
 LEFT JOIN campaign_scenarios cs ON cs.campaign_id=a.campaign_id AND cs.revision_id=a.revision_id
 WHERE a.score_included AND NOT EXISTS(SELECT 1 FROM bscore_targets t WHERE t.progress_root=a.progress_root)
 ORDER BY a.id LIMIT $1 ON CONFLICT DO NOTHING`, limit)
	if e != nil {
		return e
	}
	var errs []error
	for i := 0; i < limit; i++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if e = s.refreshTarget(ctx); e != nil {
			errs = append(errs, e)
			break
		}
	}
	return errors.Join(errs...)
}
func (s *BScoreStore) refreshTarget(ctx context.Context) (resultErr error) {
	var selectedRoot string
	defer func() {
		if resultErr != nil && selectedRoot != "" && ctx.Err() == nil {
			_, _ = s.pool.Exec(ctx, `UPDATE bscore_targets SET checked_at=clock_timestamp() WHERE progress_root=$1`, selectedRoot)
		}
	}()
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	if _, e = tx.Exec(ctx, `SET LOCAL statement_timeout='5s'`); e != nil {
		return e
	}
	var root string
	var bps int
	var accepted, applied int64
	var priorDigest, priorID string
	var priorIncluded, targetDirty, legacyAwards bool
	var priorGeneration int
	// Fair rotation: dirty traffic cannot starve old clean targets/new awards.
	e = tx.QueryRow(ctx, `SELECT progress_root,bps,accepted_version,applied_version,basis_digest,assignment_id,included,generation,dirty,
 EXISTS(SELECT 1 FROM jsonb_array_elements(awards) a WHERE NOT (a ? 'applied_basis_points' AND a ? 'deduction_source')) FROM bscore_targets ORDER BY checked_at,progress_root FOR UPDATE SKIP LOCKED LIMIT 1`).Scan(&root, &bps, &accepted, &applied, &priorDigest, &priorID, &priorIncluded, &priorGeneration, &targetDirty, &legacyAwards)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	selectedRoot = root
	// One statement provides a consistent basis for identity, inclusion and awards.
	var id, rev, team, match, name string
	var generation int
	var included bool
	var raw []byte
	e = tx.QueryRow(ctx, `WITH current AS (
 SELECT a.* FROM assignments a JOIN match_environments env ON env.assignment_id=a.id WHERE a.progress_root=$1
 ORDER BY (a.retired_at IS NULL) DESC,env.created_at DESC,a.id DESC LIMIT 1)
 SELECT a.id,a.revision_id,a.generation,seat.team_id,m.id,COALESCE(cs.display_name,a.revision_id),
 EXISTS(SELECT 1 FROM assignments x WHERE x.progress_root=$1 AND x.score_included),
 COALESCE((SELECT jsonb_agg(jsonb_build_object('award_id',w.event_id,'objective_key',w.objective_key,'base_score',w.awarded_score,'net_score',w.awarded_score) ORDER BY w.event_id)
 FROM score_awards w JOIN assignments x ON x.id=w.assignment_id WHERE w.progress_root=$1 AND x.score_included AND w.kind='flag'),'[]'::jsonb)
 FROM current a JOIN assignment_match_scope m ON m.assignment_id=a.id JOIN match_seats seat ON seat.match_id=m.id AND seat.role='red'
 LEFT JOIN campaign_scenarios cs ON cs.campaign_id=a.campaign_id AND cs.revision_id=a.revision_id`, root).Scan(&id, &rev, &generation, &team, &match, &name, &included, &raw)
	if e != nil {
		return e
	}
	var awards []bs.Award
	if e = json.Unmarshal(raw, &awards); e != nil {
		return e
	}
	// Objective overrides are scoped to the stable progress root. A row marked
	// use_environment_default deliberately falls back to the target ratio.
	objectiveBPS := map[string]int{}
	objectiveSource := map[string]string{}
	// Lock each scope while reading its version and ratio. Objective commands
	// must wait until this result publishes, or publish before this read.
	rows, e := tx.Query(ctx, `SELECT objective_key,bps,use_environment_default FROM bscore_objective_adjustments WHERE progress_root=$1 FOR UPDATE`, root)
	if e != nil {
		return e
	}
	for rows.Next() {
		var key string
		var value int
		var useDefault bool
		if e = rows.Scan(&key, &value, &useDefault); e != nil {
			rows.Close()
			return e
		}
		if useDefault {
			objectiveBPS[key] = bps
			objectiveSource[key] = "environment"
		} else {
			objectiveBPS[key] = value
			objectiveSource[key] = "objective"
		}
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return e
	}
	var base, net int64
	for i := range awards {
		applied := bps
		source := "environment"
		if value, ok := objectiveBPS[awards[i].Objective]; ok {
			applied = value
			source = objectiveSource[awards[i].Objective]
		}
		v, err := core.NetScore(awards[i].Base, applied)
		if err != nil {
			return err
		}
		awards[i].Net = v
		awards[i].AppliedBPS = applied
		awards[i].DeductionSource = source
		base += awards[i].Base
		net += v
		if base > 9007199254740991 {
			return core.ErrInvalid
		}
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	var objectiveDirty bool
	if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM bscore_objective_adjustments WHERE progress_root=$1 AND dirty)`, root).Scan(&objectiveDirty); e != nil {
		return e
	}
	if priorDigest == digest && accepted == applied && priorID == id && priorIncluded == included && priorGeneration == generation && !objectiveDirty && !targetDirty && !legacyAwards {
		_, e = tx.Exec(ctx, `UPDATE bscore_targets SET observed_at=clock_timestamp(),checked_at=clock_timestamp() WHERE progress_root=$1`, root)
		if e != nil {
			return e
		}
		return tx.Commit(ctx)
	}
	result, e := json.Marshal(awards)
	if e != nil {
		return e
	}
	_, e = tx.Exec(ctx, `UPDATE bscore_targets SET assignment_id=$2,revision_id=$3,generation=$4,team_id=$5,match_id=$6,display_name=$7,included=$8,
 awards=$9,base_score=$10,net_score=$11,basis_digest=$12,applied_version=$13,applied_bps=bps,dirty=false,
 calculated_at=clock_timestamp(),
 observed_at=clock_timestamp(),checked_at=clock_timestamp() WHERE progress_root=$1`, root, id, rev, generation, team, match, name, included, result, base, net, digest, accepted)
	if e != nil {
		return e
	}
	_, e = tx.Exec(ctx, `UPDATE bscore_objective_adjustments SET applied_version=accepted_version,applied_bps=CASE WHEN use_environment_default THEN $2 ELSE bps END,dirty=false WHERE progress_root=$1`, root, bps)
	if e != nil {
		return e
	}
	return tx.Commit(ctx)
}
