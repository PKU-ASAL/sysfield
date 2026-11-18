package postgres

import (
	"context"
	"encoding/json"
	"errors"
	release "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenariorelease"
	"reflect"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/jackc/pgx/v5"
)

func (s *CampaignRepository) ScenarioTargets(ctx context.Context, cid string, ids []string) ([]buildcampaign.ScenarioTarget, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,red_team_id,COALESCE(blue_team_id,'') FROM matches WHERE campaign_id=$1 AND id=ANY($2) ORDER BY id`, cid, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []buildcampaign.ScenarioTarget{}
	for rows.Next() {
		var t buildcampaign.ScenarioTarget
		if err = rows.Scan(&t.MatchID, &t.RedTeamID, &t.BlueTeamID); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(out) != len(ids) {
		return nil, buildcampaign.ErrInvalidCampaign
	}
	return out, nil
}

// The campaign row is always acquired before participant/assignment locks.
// Replay is checked before the version so an accepted request survives retries.
func beginScenarioChange(ctx context.Context, tx pgx.Tx, in buildcampaign.ScenarioChange, kind string) (buildcampaign.ScenarioChangeResult, bool, error) {
	var version int64
	var state string
	err := tx.QueryRow(ctx, `SELECT version,state FROM campaigns WHERE id=$1 FOR UPDATE`, in.CampaignID).Scan(&version, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return buildcampaign.ScenarioChangeResult{}, false, campaign.ErrNotFound
	}
	if err != nil {
		return buildcampaign.ScenarioChangeResult{}, false, err
	}
	var digest string
	var raw []byte
	err = tx.QueryRow(ctx, `SELECT request_digest,result FROM campaign_scenario_operations WHERE campaign_id=$1 AND idempotency_key=$2`, in.CampaignID, in.IdempotencyKey).Scan(&digest, &raw)
	if err == nil {
		var result buildcampaign.ScenarioChangeResult
		if digest != buildcampaign.ChangeDigest(kind, in) {
			return result, false, &buildcampaign.ScenarioConflict{Message: "赛题变更内容与上次提交不一致"}
		}
		err = json.Unmarshal(raw, &result)
		return result, true, err
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return buildcampaign.ScenarioChangeResult{}, false, err
	}
	if version != in.ExpectedVersion {
		return buildcampaign.ScenarioChangeResult{}, false, &buildcampaign.ScenarioConflict{Message: "赛题列表已变更，请刷新后重新选择"}
	}
	if state != "committed" && state != "open" {
		message := "比赛已结束，不能变更赛题"
		if state == "draft" {
			message = "比赛尚未确认，暂不能变更赛题"
		}
		return buildcampaign.ScenarioChangeResult{}, false, &buildcampaign.ScenarioConflict{Message: message}
	}
	return buildcampaign.ScenarioChangeResult{Version: version + 1, AssignmentIDs: []string{}}, false, nil
}
func finishScenarioChange(ctx context.Context, tx pgx.Tx, in buildcampaign.ScenarioChange, kind string, out buildcampaign.ScenarioChangeResult) error {
	if _, err := tx.Exec(ctx, `UPDATE campaigns SET version=version+1 WHERE id=$1`, in.CampaignID); err != nil {
		return err
	}
	request, err := json.Marshal(in)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO campaign_scenario_operations(campaign_id,idempotency_key,request_digest,result,request,kind) VALUES($1,$2,$3,$4,$5,$6)`, in.CampaignID, in.IdempotencyKey, buildcampaign.ChangeDigest(kind, in), raw, request, kind)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (s *CampaignRepository) ImportScenarios(ctx context.Context, in buildcampaign.ScenarioChange, snapshots []buildcampaign.ScenarioSnapshot, environments []buildcampaign.ImportedEnvironment) (buildcampaign.ScenarioChangeResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return buildcampaign.ScenarioChangeResult{}, err
	}
	defer tx.Rollback(ctx)
	out, replay, err := beginScenarioChange(ctx, tx, in, "import")
	if err != nil {
		return out, err
	}
	if replay {
		return out, tx.Commit(ctx)
	}
	// Lock available revisions in the same order as catalog removal.
	ids := make([]string, 0, len(snapshots))
	for _, sc := range snapshots {
		ids = append(ids, sc.RevisionID)
	}
	found, err := queryRevisionIDs(ctx, tx, `SELECT revision_id FROM scenarios WHERE revision_id=ANY($1) ORDER BY revision_id FOR KEY SHARE`, ids)
	if err != nil {
		return out, err
	}
	if len(found) != len(ids) {
		return out, buildcampaign.ErrScenarioNotFound
	}
	oldRules, e := loadReleaseRules(ctx, tx, in.CampaignID)
	if e != nil {
		return out, e
	}
	existing := map[string]release.Rule{}
	for _, sc := range oldRules {
		existing[sc.RevisionID] = sc.Rule.Normalized()
	}
	for _, sc := range snapshots {
		if old, ok := existing[sc.RevisionID]; ok && sc.Release != nil && !reflect.DeepEqual(old, sc.Release.Normalized()) {
			return out, &release.Invalid{Message: "导入不能修改已有题的发布规则，请使用规则编辑"}
		}
		var busy bool
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM assignments a LEFT JOIN assignment_cleanup ac ON ac.assignment_id=a.id WHERE a.campaign_id=$1 AND a.revision_id=$2 AND a.retired_at IS NOT NULL AND COALESCE(ac.state,'pending')<>'complete')`, in.CampaignID, sc.RevisionID).Scan(&busy)
		if err != nil {
			return out, err
		}
		if busy {
			return out, &buildcampaign.ScenarioConflict{Message: "上次移除的赛题环境仍在清理，暂不能重新导入"}
		}
		_, err = tx.Exec(ctx, `INSERT INTO campaign_scenarios(campaign_id,revision_id,display_name,ordinal) VALUES($1,$2,$3,(SELECT COALESCE(max(ordinal),-1)+1 FROM campaign_scenarios WHERE campaign_id=$1)) ON CONFLICT(campaign_id,revision_id) DO UPDATE SET retired_at=NULL`, in.CampaignID, sc.RevisionID, sc.DisplayName)
		if err != nil {
			return out, err
		}
	}
	for _, sc := range snapshots {
		if _, ok := existing[sc.RevisionID]; !ok && sc.Release != nil {
			if err = saveReleaseRule(ctx, tx, in.CampaignID, sc.RevisionID, *sc.Release); err != nil {
				return out, err
			}
		}
	}
	for _, env := range environments {
		a := env.Commit.Assignment
		var red, blue string
		err = tx.QueryRow(ctx, `SELECT red_team_id,COALESCE(blue_team_id,'') FROM matches WHERE id=$1 AND campaign_id=$2`, env.MatchID, in.CampaignID).Scan(&red, &blue)
		if err != nil {
			return out, err
		}
		if red != a.RedTeamID || blue != a.BlueTeamID || a.CampaignID != in.CampaignID {
			return out, buildcampaign.ErrInvalidCampaign
		}
		var exists bool
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM match_current_environments WHERE match_id=$1 AND scenario_revision_id=$2)`, env.MatchID, a.ScenarioRevisionID).Scan(&exists)
		if err != nil {
			return out, err
		}
		if exists {
			continue
		}
		if in.Policy == "fresh" {
			if err = rejectDependentRemoval(ctx, tx, in.CampaignID, a.ScenarioRevisionID, env.MatchID); err != nil {
				return out, err
			}
		}
		root := a.ID
		var previousRoot string
		err = tx.QueryRow(ctx, `SELECT a.progress_root FROM match_environments e JOIN assignments a ON a.id=e.assignment_id WHERE e.match_id=$1 AND e.scenario_revision_id=$2 ORDER BY e.created_at DESC,a.id DESC LIMIT 1`, env.MatchID, a.ScenarioRevisionID).Scan(&previousRoot)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return out, err
		}
		if previousRoot != "" {
			if in.Policy == "restore" {
				root = previousRoot
			}
			// A fresh epoch excludes older awards. Restore only the most recent epoch.
			_, err = tx.Exec(ctx, `UPDATE assignments a SET score_included=($3='restore' AND a.progress_root=$4),history_visible=($3='restore' AND a.progress_root=$4) FROM match_environments e WHERE e.assignment_id=a.id AND e.match_id=$1 AND e.scenario_revision_id=$2`, env.MatchID, a.ScenarioRevisionID, in.Policy, previousRoot)
			if err != nil {
				return out, err
			}
		}
		flags, err := marshalFlags(a.CanaryFlags)
		if err != nil {
			return out, err
		}
		_, err = tx.Exec(ctx, `INSERT INTO assignments(id,campaign_id,team_id,revision_id,sysbox_revision,canary_variable,topology_name,inputs_digest,ready_deadline_at,active,runtime_identity,progress_root) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,false,$10,$11)`, a.ID, a.CampaignID, red, a.ScenarioRevisionID, a.RuntimeRevision, flags, a.TopologyName, a.InputsDigest, a.ReadyDeadlineAt, a.RuntimeIdentity, root)
		if err != nil {
			return out, err
		}
		_, err = tx.Exec(ctx, `INSERT INTO match_environments(match_id,campaign_id,assignment_id,scenario_revision_id,ordinal) SELECT $1,$2,$3,$4,ordinal FROM campaign_scenarios WHERE campaign_id=$2 AND revision_id=$4`, env.MatchID, in.CampaignID, a.ID, a.ScenarioRevisionID)
		if err != nil {
			return out, err
		}
		if err = recordResetGeneration(ctx, tx, a.ID, 0, ""); err != nil {
			return out, err
		}
		for _, f := range env.Commit.FlagInstances {
			_, err = tx.Exec(ctx, `INSERT INTO flag_instances(assignment_id,generation,objective_key,derivation_version,digest) VALUES($1,$2,$3,$4,$5)`, a.ID, f.Generation, f.ObjectiveKey, f.DerivationVersion, f.Digest)
			if err != nil {
				return out, err
			}
		}
		if err = appendAssignmentEvent(ctx, tx, reconcile.Event{AssignmentID: a.ID, OccurredAt: time.Now(), Actor: "admin", FromPhase: "none", ToPhase: "queued", Reason: "scenario_imported", Message: in.Policy}); err != nil {
			return out, err
		}
		out.AssignmentIDs = append(out.AssignmentIDs, a.ID)
	}
	if err = validateReleaseGraph(ctx, tx, in.CampaignID); err != nil {
		return out, err
	}
	return out, finishScenarioChange(ctx, tx, in, "import", out)
}
func (s *CampaignRepository) RetireScenario(ctx context.Context, in buildcampaign.ScenarioChange) (buildcampaign.ScenarioChangeResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return buildcampaign.ScenarioChangeResult{}, err
	}
	defer tx.Rollback(ctx)
	out, replay, err := beginScenarioChange(ctx, tx, in, "retire")
	if err != nil {
		return out, err
	}
	if replay {
		return out, tx.Commit(ctx)
	}
	if err = rejectDependentRemoval(ctx, tx, in.CampaignID, in.RevisionID, ""); err != nil {
		return out, err
	}

	var found bool
	var count int
	err = tx.QueryRow(ctx, `SELECT count(*),COALESCE(bool_or(revision_id=$2),false) FROM campaign_scenarios WHERE campaign_id=$1 AND retired_at IS NULL`, in.CampaignID, in.RevisionID).Scan(&count, &found)
	if err != nil {
		return out, err
	}
	if !found {
		return out, buildcampaign.ErrScenarioNotFound
	}
	if count <= 1 {
		return out, buildcampaign.Invalid("比赛至少需要保留一道赛题")
	}
	rows, err := tx.Query(ctx, `SELECT e.match_id,a.id FROM assignments a JOIN match_environments e ON e.assignment_id=a.id WHERE a.campaign_id=$1 AND a.revision_id=$2 AND a.retired_at IS NULL AND (a.active OR a.suspend_pending OR EXISTS(SELECT 1 FROM reset_requests r WHERE r.assignment_id=a.id AND r.status IN ('pending','running','rebuilding'))) ORDER BY e.match_id,a.id`, in.CampaignID, in.RevisionID)
	if err != nil {
		return out, err
	}
	blockers := []buildcampaign.ScenarioBlocker{}
	for rows.Next() {
		var b buildcampaign.ScenarioBlocker
		if err = rows.Scan(&b.MatchID, &b.AssignmentID); err != nil {
			rows.Close()
			return out, err
		}
		blockers = append(blockers, b)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	if len(blockers) > 0 {
		return out, &buildcampaign.ScenarioConflict{Message: "赛题环境尚未停止或清理完成，无法移除", Blockers: blockers}
	}
	rows, err = tx.Query(ctx, `UPDATE assignments SET retired_at=now(),active=false,history_visible=$3,score_included=$3,intent_revision=intent_revision+1,version=version+1 WHERE campaign_id=$1 AND revision_id=$2 AND retired_at IS NULL RETURNING id`, in.CampaignID, in.RevisionID, in.Policy == "keep")
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return out, err
		}
		out.AssignmentIDs = append(out.AssignmentIDs, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	if _, err = tx.Exec(ctx, `UPDATE assignments SET score_included=$2,history_visible=$2 WHERE progress_root IN (SELECT progress_root FROM assignments WHERE id=ANY($1))`, out.AssignmentIDs, in.Policy == "keep"); err != nil {
		return out, err
	}
	for _, id := range out.AssignmentIDs {
		if _, err = tx.Exec(ctx, `UPDATE access_leases SET revoked_at=COALESCE(revoked_at,now()) WHERE assignment_id=$1 AND deregistered_at IS NULL`, id); err != nil {
			return out, err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM provisioned_packages WHERE assignment_id=$1`, id); err != nil {
			return out, err
		}
		if _, err = tx.Exec(ctx, `UPDATE api_credentials SET revoked_at=COALESCE(revoked_at,now()) WHERE assignment_id=$1`, id); err != nil {
			return out, err
		}
		if _, err = tx.Exec(ctx, `UPDATE reset_requests SET status='rejected',failure='scenario retired',updated_at=now() WHERE assignment_id=$1 AND status='awaiting_approval'`, id); err != nil {
			return out, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO assignment_cleanup(assignment_id,state) VALUES($1,'pending') ON CONFLICT(assignment_id) DO UPDATE SET state='pending',completed_at=NULL`, id); err != nil {
			return out, err
		}
		if err = appendAssignmentEvent(ctx, tx, reconcile.Event{AssignmentID: id, OccurredAt: time.Now(), Actor: "admin", FromPhase: "inactive", ToPhase: "retired", Reason: "scenario_retired", Message: in.Policy}); err != nil {
			return out, err
		}
	}
	if _, err = tx.Exec(ctx, `DELETE FROM match_current_environments WHERE assignment_id=ANY($1)`, out.AssignmentIDs); err != nil {
		return out, err
	}
	if _, err = tx.Exec(ctx, `UPDATE campaign_scenarios SET retired_at=now() WHERE campaign_id=$1 AND revision_id=$2`, in.CampaignID, in.RevisionID); err != nil {
		return out, err
	}
	return out, finishScenarioChange(ctx, tx, in, "retire", out)
}
