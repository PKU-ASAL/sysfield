package postgres

import (
	"context"
	"errors"
	"strings"
	"time"

	ec "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/environmentcontrol"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/jackc/pgx/v5"
)

// The transaction only records intent. Sysbox and WireGuard convergence stays
// in the durable reconciler; never interpret an accepted HTTP request as release.
func (s *AssignmentRepository) ControlEnvironment(ctx context.Context, in ec.Request, p identity.Principal) (ec.Result, error) {
	if in.AssignmentID == "" || len(in.Key) < 1 || len(in.Key) > 128 || strings.TrimSpace(in.Reason) == "" || len(in.Reason) > 2000 || in.Generation < 0 || in.Version < 1 || (in.Operation != "pause" && in.Operation != "resume" && in.Operation != "archive") {
		return ec.Result{}, ec.ErrInvalid
	}
	out := ec.Result{AssignmentID: in.AssignmentID, Operation: in.Operation, Accepted: true}
	conflict := func(m string) (ec.Result, error) { return ec.Result{}, &ec.Conflict{Message: m} }
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ec.Result{}, err
	}
	defer tx.Rollback(ctx)
	// Exclusive campaign lock matches contestant activation lock order and
	// serializes capacity checks without suspending another environment.
	var cid, state string
	var limit int
	var closeAt time.Time
	err = tx.QueryRow(ctx, `SELECT c.id,c.state,c.max_active_per_team,c.window_close_at FROM campaigns c JOIN assignments a ON a.campaign_id=c.id WHERE a.id=$1 FOR NO KEY UPDATE OF c`, in.AssignmentID).Scan(&cid, &state, &limit, &closeAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ec.Result{}, ec.ErrNotFound
	}
	if err != nil {
		return ec.Result{}, err
	}
	if err = lockAssignmentLifecycle(ctx, tx, in.AssignmentID); err != nil {
		return ec.Result{}, err
	}
	admin, _, _, err := resetActor(ctx, tx, in.AssignmentID, p)
	if err != nil {
		return ec.Result{}, err
	}
	if !admin {
		return ec.Result{}, identity.ErrForbidden
	}
	var op, reason, actor string
	var gen int
	var version int64
	err = tx.QueryRow(ctx, `SELECT operation,reason,actor,expected_generation,expected_version FROM assignment_admin_operations WHERE assignment_id=$1 AND idempotency_key=$2`, in.AssignmentID, in.Key).Scan(&op, &reason, &actor, &gen, &version)
	if err == nil {
		if op != in.Operation || reason != in.Reason || actor != p.SubjectID || gen != in.Generation || version != in.Version {
			return conflict("幂等键已用于不同请求，请刷新后重试")
		}
		return out, tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return ec.Result{}, err
	}
	var active, paused, retired, archived, suspending bool
	var outcome *string
	err = tx.QueryRow(ctx, `SELECT active,admin_paused,retired_at IS NOT NULL,admin_archived_at IS NOT NULL,suspend_pending,generation,version,outcome FROM assignments WHERE id=$1`, in.AssignmentID).Scan(&active, &paused, &retired, &archived, &suspending, &gen, &version, &outcome)
	if err != nil {
		return ec.Result{}, err
	}
	if gen != in.Generation || version != in.Version {
		return conflict("环境状态已更新，请刷新后重新确认")
	}
	if state == "draft" || state == "archived" || (retired && !archived) {
		return conflict("当前比赛或环境状态不允许此操作")
	}
	if archived && in.Operation != "archive" {
		return conflict("环境已归档，不能恢复或暂停")
	}
	var resetting bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM reset_requests WHERE assignment_id=$1 AND status IN ('pending','running','rebuilding'))`, in.AssignmentID).Scan(&resetting)
	if err != nil {
		return ec.Result{}, err
	}
	if resetting {
		return conflict("环境正在重置，请等待重置结束后再操作")
	}
	if in.Operation == "archive" {
		var revision, match string
		if err = tx.QueryRow(ctx, `SELECT a.revision_id,e.match_id FROM assignments a JOIN match_environments e ON e.assignment_id=a.id WHERE a.id=$1`, in.AssignmentID).Scan(&revision, &match); err != nil {
			return ec.Result{}, err
		}
		if err = rejectDependentRemoval(ctx, tx, cid, revision, match); err != nil {
			return ec.Result{}, err
		}
	}
	if in.Operation == "resume" {
		if err = requireRelease(ctx, tx, in.AssignmentID); err != nil {
			return ec.Result{}, err
		}
		if !paused {
			return conflict("环境未被管理员暂停")
		}
		if state != "open" || !closeAt.After(time.Now()) {
			return conflict("仅比赛进行中可以恢复环境")
		}
		if suspending {
			return conflict("暂停回收尚未完成，请稍后恢复")
		}
		var pending bool
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM access_leases l WHERE l.assignment_id=$1 AND l.deregistered_at IS NULL AND `+notStrandedLease+`) OR EXISTS(SELECT 1 FROM assignment_runtime_operations o WHERE o.assignment_id=$1 AND o.status NOT IN ('succeeded','handed_off') AND NOT EXISTS(SELECT 1 FROM assignment_generations sg WHERE sg.assignment_id=o.assignment_id AND sg.generation=o.generation AND sg.residue_acknowledged_at IS NOT NULL))`, in.AssignmentID).Scan(&pending)
		if err != nil {
			return ec.Result{}, err
		}
		if pending {
			return conflict("资源或接入清理尚未完成，不能恢复")
		}
		// A reset fences Apply by marking its environment inactive, but keeps
		// the red team's slot reserved until it finishes. Match player activation.
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM reset_requests rr JOIN assignment_match_scope m ON m.assignment_id=rr.assignment_id JOIN match_seats red ON red.match_id=m.id AND red.role='red' WHERE red.campaign_id=$1 AND red.team_id IN (SELECT s.team_id FROM assignment_match_scope m JOIN match_seats s ON s.match_id=m.id AND s.role='red' WHERE m.assignment_id=$2) AND rr.status IN ('pending','running','rebuilding'))`, cid, in.AssignmentID).Scan(&resetting)
		if err != nil {
			return ec.Result{}, err
		}
		if resetting {
			return conflict("该队伍有环境正在重置，请等待重置结束后再恢复")
		}
		var count int
		err = tx.QueryRow(ctx, `SELECT count(DISTINCT a.id) FROM assignments a JOIN assignment_match_scope m ON m.assignment_id=a.id JOIN match_seats red ON red.match_id=m.id AND red.role='red' WHERE a.campaign_id=$1 AND a.active AND a.retired_at IS NULL AND red.team_id IN (SELECT s.team_id FROM assignment_match_scope m JOIN match_seats s ON s.match_id=m.id AND s.role='red' WHERE m.assignment_id=$2)`, cid, in.AssignmentID).Scan(&count)
		if err != nil {
			return ec.Result{}, err
		}
		if count >= limit {
			return conflict("该队伍运行席位已满；请先暂停其他环境，不会自动停止其他环境")
		}
		deadline := in.Deadline
		if deadline.IsZero() {
			deadline = time.Now().Add(30 * time.Minute)
		}
		_, err = tx.Exec(ctx, `UPDATE assignments SET admin_paused=false,active=true,intent_revision=intent_revision+1,version=version+1,ready_deadline_at=LEAST($2::timestamptz,$3::timestamptz),outcome=CASE WHEN outcome='ready' THEN NULL ELSE outcome END,failure_class=CASE WHEN outcome='ready' THEN NULL ELSE failure_class END,failure_message=CASE WHEN outcome='ready' THEN NULL ELSE failure_message END WHERE id=$1`, in.AssignmentID, closeAt, deadline)
	} else if in.Operation == "pause" && !paused {
		_, err = tx.Exec(ctx, `UPDATE assignments SET admin_paused=true,active=false,suspend_pending=true,suspend_revision=intent_revision+1,intent_revision=intent_revision+1,version=version+1 WHERE id=$1`, in.AssignmentID)
	} else if in.Operation == "archive" && !archived {
		_, err = tx.Exec(ctx, `UPDATE assignments SET admin_paused=false,active=false,retired_at=now(),admin_archived_at=now(),intent_revision=intent_revision+1,version=version+1 WHERE id=$1`, in.AssignmentID)
		if err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO assignment_cleanup(assignment_id,state) VALUES($1,'pending') ON CONFLICT(assignment_id) DO UPDATE SET state='pending',completed_at=NULL`, in.AssignmentID)
		}
	}
	if err != nil {
		return ec.Result{}, err
	}
	if in.Operation != "resume" {
		for _, sql := range []string{
			`UPDATE access_leases SET revoked_at=COALESCE(revoked_at,now()) WHERE assignment_id=$1 AND deregistered_at IS NULL`,
			`DELETE FROM provisioned_packages WHERE assignment_id=$1`,
			`UPDATE api_credentials SET revoked_at=COALESCE(revoked_at,now()) WHERE assignment_id=$1`,
			`UPDATE reset_requests SET status='rejected',failure='管理员已暂停或归档环境',updated_at=now() WHERE assignment_id=$1 AND status='awaiting_approval'`,
		} {
			if _, err = tx.Exec(ctx, sql, in.AssignmentID); err != nil {
				return ec.Result{}, err
			}
		}
	}
	if in.Operation == "archive" {
		if _, err = tx.Exec(ctx, `DELETE FROM match_current_environments WHERE assignment_id=$1`, in.AssignmentID); err != nil {
			return ec.Result{}, err
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO assignment_admin_operations(assignment_id,idempotency_key,operation,reason,actor,expected_generation,expected_version) VALUES($1,$2,$3,$4,$5,$6,$7)`, in.AssignmentID, in.Key, in.Operation, in.Reason, p.SubjectID, in.Generation, in.Version); err != nil {
		return ec.Result{}, err
	}
	if err = appendAssignmentEvent(ctx, tx, reconcile.Event{AssignmentID: in.AssignmentID, OccurredAt: time.Now(), Actor: p.SubjectID, FromPhase: "", ToPhase: "admin_" + in.Operation, Reason: "admin_environment_" + in.Operation, Message: in.Reason}); err != nil {
		return ec.Result{}, err
	}
	return out, tx.Commit(ctx)
}
