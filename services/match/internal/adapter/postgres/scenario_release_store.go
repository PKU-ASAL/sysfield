package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	app "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/scenariorelease"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	policy "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenariorelease"
	"github.com/jackc/pgx/v5"
)

func loadReleaseRules(ctx context.Context, q releaseQuerier, cid string) ([]policy.Scenario, error) {
	rows, err := q.Query(ctx, `SELECT cs.revision_id,cs.release_mode,
 ARRAY(SELECT prerequisite_revision_id FROM campaign_scenario_dependencies d WHERE d.campaign_id=cs.campaign_id AND d.revision_id=cs.revision_id ORDER BY prerequisite_revision_id)
 FROM campaign_scenarios cs WHERE cs.campaign_id=$1 AND cs.retired_at IS NULL ORDER BY cs.ordinal,cs.revision_id`, cid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []policy.Scenario{}
	for rows.Next() {
		var s policy.Scenario
		if err = rows.Scan(&s.RevisionID, &s.Rule.Mode, &s.Rule.Prerequisites); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Callers own the campaign lock and have inserted every roster row first.
func saveReleaseRule(ctx context.Context, tx pgx.Tx, cid, id string, rule policy.Rule) error {
	rule = rule.Normalized()
	if rule.Mode != policy.Auto && rule.Mode != policy.ForceOpen && rule.Mode != policy.ForceClosed {
		return &policy.Invalid{Message: "发布模式无效"}
	}
	seen := map[string]bool{}
	for _, pre := range rule.Prerequisites {
		if pre == id || seen[pre] {
			return &policy.Invalid{Message: "前置题不能是自己或重复"}
		}
		seen[pre] = true
		var found bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM campaign_scenarios WHERE campaign_id=$1 AND revision_id=$2 AND retired_at IS NULL)`, cid, pre).Scan(&found); err != nil {
			return err
		}
		if !found {
			return &policy.Invalid{Message: "前置题必须属于本场比赛当前赛题名单"}
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE campaign_scenarios SET release_mode=$3 WHERE campaign_id=$1 AND revision_id=$2`, cid, id, rule.Mode); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM campaign_scenario_dependencies WHERE campaign_id=$1 AND revision_id=$2`, cid, id); err != nil {
		return err
	}
	for _, pre := range rule.Prerequisites {
		if _, err := tx.Exec(ctx, `INSERT INTO campaign_scenario_dependencies(campaign_id,revision_id,prerequisite_revision_id) VALUES($1,$2,$3)`, cid, id, pre); err != nil {
			return err
		}
	}
	return nil
}
func validateReleaseGraph(ctx context.Context, tx pgx.Tx, cid string) error {
	rules, err := loadReleaseRules(ctx, tx, cid)
	if err != nil {
		return err
	}
	if err = policy.Validate(rules); err != nil {
		return err
	}
	var invalid bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM campaign_scenario_dependencies d
 JOIN campaign_scenarios cs ON cs.campaign_id=d.campaign_id AND cs.revision_id=d.revision_id AND cs.retired_at IS NULL
 LEFT JOIN scenarios s ON s.revision_id=d.prerequisite_revision_id
 WHERE d.campaign_id=$1 AND (s.revision_id IS NULL OR jsonb_array_length(COALESCE(NULLIF(s.canary_variable,''),'[]')::jsonb)=0))`, cid).Scan(&invalid)
	if err != nil {
		return err
	}
	if invalid {
		return &policy.Invalid{Message: "自动前置题必须存在且至少声明一个 flag 计分点"}
	}
	return validateReleaseMembership(ctx, tx, cid)
}
func validateReleaseMembership(ctx context.Context, tx pgx.Tx, cid string) error {
	var invalid bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM match_current_environments mc JOIN matches m ON m.id=mc.match_id
 JOIN assignments a ON a.id=mc.assignment_id AND a.retired_at IS NULL
 JOIN campaign_scenario_dependencies d ON d.campaign_id=m.campaign_id AND d.revision_id=mc.scenario_revision_id
 WHERE m.campaign_id=$1 AND NOT EXISTS(SELECT 1 FROM match_current_environments pc JOIN assignments pa ON pa.id=pc.assignment_id AND pa.retired_at IS NULL
 WHERE pc.match_id=mc.match_id AND pc.scenario_revision_id=d.prerequisite_revision_id))`, cid).Scan(&invalid)
	if err != nil {
		return err
	}
	if invalid {
		return &policy.Invalid{Message: "每个对局必须同时分配所选赛题的全部前置题"}
	}
	return nil
}
func rejectDependentRemoval(ctx context.Context, tx pgx.Tx, cid, revision, match string) error {
	var dependent bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM campaign_scenario_dependencies d
 JOIN campaign_scenarios cs ON cs.campaign_id=d.campaign_id AND cs.revision_id=d.revision_id AND cs.retired_at IS NULL
 WHERE d.campaign_id=$1 AND d.prerequisite_revision_id=$2 AND ($3='' OR EXISTS(SELECT 1 FROM match_current_environments mc JOIN assignments a ON a.id=mc.assignment_id AND a.retired_at IS NULL WHERE mc.match_id=$3 AND mc.scenario_revision_id=d.revision_id)))`, cid, revision, match).Scan(&dependent)
	if err != nil {
		return err
	}
	if dependent {
		return &app.Conflict{Message: "仍有当前赛题依赖此题，请先处理后继赛题，不能移除或重新开始此前置题"}
	}
	return nil
}
func (s *CampaignRepository) ChangeRelease(ctx context.Context, in app.Request, p identity.Principal) (app.Result, error) {
	out := app.Result{AssignmentIDs: []string{}, Accepted: true}
	if err := in.Validate(); err != nil {
		return out, err
	}
	if !p.IsAdmin() || p.Kind != identity.User || p.TokenID != "" {
		return out, identity.ErrForbidden
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	var state string
	var version int64
	err = tx.QueryRow(ctx, `SELECT state,version FROM campaigns WHERE id=$1 FOR UPDATE`, in.CampaignID).Scan(&state, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, campaign.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	var role string
	if err = tx.QueryRow(ctx, `SELECT role FROM users WHERE id=$1 FOR SHARE`, p.SubjectID).Scan(&role); errors.Is(err, pgx.ErrNoRows) {
		return out, identity.ErrForbidden
	} else if err != nil {
		return out, err
	}
	if role != "admin" && role != "super_admin" {
		return out, identity.ErrForbidden
	}
	kind := "release_mode"
	if in.Rules {
		kind = "release_rules"
	}
	raw, err := json.Marshal(struct {
		Request     app.Request
		Actor, Kind string
	}{in, p.SubjectID, kind})
	if err != nil {
		return out, err
	}
	hash := sha256.Sum256(raw)
	digest := hex.EncodeToString(hash[:])
	var oldDigest string
	var result []byte
	err = tx.QueryRow(ctx, `SELECT request_digest,result FROM campaign_scenario_operations WHERE campaign_id=$1 AND idempotency_key=$2`, in.CampaignID, in.Key).Scan(&oldDigest, &result)
	if err == nil {
		if oldDigest != digest {
			return out, &app.Conflict{Message: "幂等键已用于其他请求"}
		}
		if err = json.Unmarshal(result, &out); err != nil {
			return out, err
		}
		return out, tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	if version != in.ExpectedVersion {
		return out, &app.Conflict{Message: "比赛配置已变化，请刷新后重新确认"}
	}
	if state != "committed" && state != "open" {
		return out, &app.Conflict{Message: "当前比赛状态不能修改发布策略"}
	}
	existing, err := loadReleaseRules(ctx, tx, in.CampaignID)
	if err != nil {
		return out, err
	}
	ids := []string{}
	if in.Rules {
		if state != "committed" {
			return out, &app.Conflict{Message: "开赛后不能修改前置关系或排序，请使用统一开放/关闭"}
		}
		if err = policy.Validate(in.Scenarios); err != nil {
			return out, err
		}
		oldIDs := []string{}
		for _, sc := range existing {
			oldIDs = append(oldIDs, sc.RevisionID)
		}
		for _, sc := range in.Scenarios {
			ids = append(ids, sc.RevisionID)
		}
		sorted := append([]string{}, ids...)
		slices.Sort(sorted)
		slices.Sort(oldIDs)
		if !slices.Equal(sorted, oldIDs) {
			return out, &policy.Invalid{Message: "规则编辑不能增加或移除赛题，请先更新名单"}
		}
		for ordinal, sc := range in.Scenarios {
			if err = saveReleaseRule(ctx, tx, in.CampaignID, sc.RevisionID, sc.Rule); err != nil {
				return out, err
			}
			if _, err = tx.Exec(ctx, `UPDATE campaign_scenarios SET ordinal=$3 WHERE campaign_id=$1 AND revision_id=$2`, in.CampaignID, sc.RevisionID, ordinal); err != nil {
				return out, err
			}
		}
		if err = validateReleaseGraph(ctx, tx, in.CampaignID); err != nil {
			return out, err
		}
	} else {
		ids = in.RevisionIDs
		if len(ids) == 0 || (in.Mode != policy.Auto && in.Mode != policy.ForceOpen && in.Mode != policy.ForceClosed) {
			return out, &policy.Invalid{Message: "发布模式或赛题列表无效"}
		}
		tag, e := tx.Exec(ctx, `UPDATE campaign_scenarios SET release_mode=$3 WHERE campaign_id=$1 AND revision_id=ANY($2) AND retired_at IS NULL`, in.CampaignID, ids, in.Mode)
		if e != nil {
			return out, e
		}
		if tag.RowsAffected() != int64(len(ids)) {
			return out, &policy.Invalid{Message: "赛题已移除或不属于当前比赛"}
		}
	}
	// The campaign writer excludes admission/scoring before sorted assignment locks.
	rows, err := tx.Query(ctx, `SELECT id FROM assignments WHERE campaign_id=$1 AND revision_id=ANY($2) AND retired_at IS NULL ORDER BY id FOR UPDATE`, in.CampaignID, ids)
	if err != nil {
		return out, err
	}
	targets := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return out, err
		}
		targets = append(targets, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	decisions, err := readReleases(ctx, tx, targets)
	if err != nil {
		return out, err
	}
	for _, id := range targets {
		if !decisions[id].Available {
			out.AssignmentIDs = append(out.AssignmentIDs, id)
		}
	}
	blockers, err := queryRevisionIDs(ctx, tx, `SELECT DISTINCT assignment_id FROM reset_requests WHERE assignment_id=ANY($1) AND status IN ('pending','running','rebuilding') ORDER BY assignment_id`, out.AssignmentIDs)
	if err != nil {
		return out, err
	}
	if len(blockers) > 0 {
		return out, &app.Conflict{Message: "部分环境正在重置，本次发布变更未生效，请等待重置完成", Blockers: blockers}
	}
	for _, id := range out.AssignmentIDs {
		if _, err = tx.Exec(ctx, `UPDATE assignments SET active=false,suspend_pending=true,suspend_revision=intent_revision+1,intent_revision=intent_revision+1,version=version+1 WHERE id=$1`, id); err != nil {
			return out, err
		}
		for _, sql := range []string{
			`UPDATE access_leases SET revoked_at=COALESCE(revoked_at,now()) WHERE assignment_id=$1 AND deregistered_at IS NULL`,
			`DELETE FROM provisioned_packages WHERE assignment_id=$1`,
			`UPDATE api_credentials SET revoked_at=COALESCE(revoked_at,now()) WHERE assignment_id=$1`,
			`UPDATE reset_requests SET status='rejected',failure='赛题发布策略已关闭访问',updated_at=now() WHERE assignment_id=$1 AND status='awaiting_approval'`,
		} {
			if _, err = tx.Exec(ctx, sql, id); err != nil {
				return out, err
			}
		}
		if err = appendAssignmentEvent(ctx, tx, reconcile.Event{AssignmentID: id, OccurredAt: time.Now(), Actor: p.SubjectID, ToPhase: "release_closed", Reason: kind, Message: in.Reason}); err != nil {
			return out, err
		}
	}
	out.Version = version + 1
	if _, err = tx.Exec(ctx, `UPDATE campaigns SET version=version+1 WHERE id=$1`, in.CampaignID); err != nil {
		return out, err
	}
	result, err = json.Marshal(out)
	if err != nil {
		return out, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO campaign_scenario_operations(campaign_id,idempotency_key,request_digest,request,kind,result,actor,reason) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, in.CampaignID, in.Key, digest, raw, kind, result, p.SubjectID, in.Reason)
	if err != nil {
		return out, err
	}
	return out, tx.Commit(ctx)
}
