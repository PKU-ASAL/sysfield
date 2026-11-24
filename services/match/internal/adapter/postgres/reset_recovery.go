package postgres

import (
	"context"
	"errors"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reset"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	release "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenariorelease"
	"github.com/jackc/pgx/v5"
	"time"
)

func resetEvent(ctx context.Context, tx pgx.Tx, id, reason, request string) error {
	event := reconcile.NewRebuildEvent(id, time.Now(), 0)
	event.Reason = reason
	event.Message = request
	return appendAssignmentEvent(ctx, tx, event)
}
func (s *AssignmentRepository) DueRequests(ctx context.Context) ([]reset.Request, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+resetColumns+` FROM reset_requests WHERE status IN ('awaiting_approval','pending','running','rebuilding') ORDER BY last_attempt_at NULLS FIRST,created_at,id LIMIT 64`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []reset.Request
	for rows.Next() {
		r, err := scanReset(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AdvanceRequest never calls Sysbox. Suspension/journal convergence establishes
// the cleanup barrier. Generation, new flags and request checkpoint commit once.
func (s *AssignmentRepository) AdvanceRequest(ctx context.Context, id string, deadline time.Time) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var aid string
	if err = tx.QueryRow(ctx, `SELECT assignment_id FROM reset_requests WHERE id=$1`, id).Scan(&aid); err != nil {
		return err
	}
	if err = lockSubnetAllocations(ctx, tx); err != nil {
		return err
	}
	if err = lockAssignmentLifecycle(ctx, tx, aid); err != nil {
		return err
	}
	r, err := scanReset(tx.QueryRow(ctx, `SELECT `+resetColumns+` FROM reset_requests WHERE id=$1 FOR UPDATE`, id))
	if err != nil {
		return err
	}
	var generation int
	var active, suspend bool
	var outcome *string
	var revision int64
	if err = tx.QueryRow(ctx, `SELECT generation,active,suspend_pending,outcome,intent_revision FROM assignments WHERE id=$1`, aid).Scan(&generation, &active, &suspend, &outcome, &revision); err != nil {
		return err
	}
	finish := func(status, failure string) error {
		if _, e := tx.Exec(ctx, `UPDATE reset_requests SET status=$2,failure=NULLIF($3,''),updated_at=clock_timestamp() WHERE id=$1`, id, status, failure); e != nil {
			return e
		}
		if e := resetEvent(ctx, tx, aid, "reset_"+status, id); e != nil {
			return e
		}
		return tx.Commit(ctx)
	}
	if r.Status != "awaiting_approval" && r.Status != "pending" && r.Status != "running" && r.Status != "rebuilding" {
		return nil
	}
	_, max, cool, windowErr := resetWindow(ctx, tx, aid)
	if windowErr != nil {
		if errors.Is(windowErr, reset.ErrPolicy) {
			return finish("failed", "比赛已结束，重置未完成")
		}
		return windowErr
	}
	if err = requireRelease(ctx, tx, aid); err != nil {
		var locked *release.Locked
		if errors.As(err, &locked) {
			return finish("rejected", "赛题发布策略已关闭访问")
		}
		return err
	}
	if r.Status == "awaiting_approval" {
		return nil
	}
	if r.Status == "pending" {
		var actor identity.Principal
		if err = tx.QueryRow(ctx, `SELECT requester_kind,requester_subject FROM reset_requests WHERE id=$1`, id).Scan(&actor.Kind, &actor.SubjectID); err != nil {
			return err
		}
		if r.RequesterSeat != "" {
			if err = tx.QueryRow(ctx, `SELECT campaign_id,team_id FROM match_seats WHERE id=$1`, r.RequesterSeat).Scan(&actor.CampaignID, &actor.TeamID); err != nil {
				return err
			}
		}
		if _, _, _, err = resetActor(ctx, tx, aid, actor); err != nil {
			if errors.Is(err, identity.ErrForbidden) || errors.Is(err, identity.ErrUnauthenticated) {
				return finish("rejected", "申请人已失去重置权限")
			}
			return err
		}

		if !active {
			return finish("rejected", "环境已休眠，重置申请已取消")
		}
		if generation != r.OldGeneration {
			return finish("failed", "环境已更新，本次重置未执行")
		}
		if r.RequesterSeat != "" {
			if err = resetQuota(ctx, tx, aid, max, cool); err != nil {
				if errors.Is(err, reset.ErrPolicy) {
					return finish("rejected", err.Error())
				}
				return err
			}
		}
		if err = recordResetGeneration(ctx, tx, aid, generation, ""); err != nil {
			return err
		}
		// Retain generation and subnet while teardown proceeds; inactive is the
		// durable admission fence for Apply, grants and package reads.
		_, err = tx.Exec(ctx, `UPDATE assignments SET active=false,suspend_pending=true,suspend_revision=intent_revision+1,intent_revision=intent_revision+1,version=version+1 WHERE id=$1`, aid)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE access_leases SET revoked_at=COALESCE(revoked_at,now()) WHERE assignment_id=$1 AND deregistered_at IS NULL`, aid); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM provisioned_packages WHERE assignment_id=$1`, aid); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE reset_requests SET status='running',started_at=clock_timestamp(),was_active=$2,updated_at=clock_timestamp() WHERE id=$1`, id, active); err != nil {
			return err
		}
		if err = resetEvent(ctx, tx, aid, "reset_cleanup_started", id); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	if r.Status == "rebuilding" {
		if r.NewGeneration == nil || generation < *r.NewGeneration {
			return finish("failed", "重置进度校验失败")
		}
		if outcome != nil {
			if *outcome == "ready" {
				return finish("succeeded", "")
			}
			return finish("failed", "新环境启动失败")
		}
		_, err = tx.Exec(ctx, `UPDATE reset_requests SET updated_at=clock_timestamp() WHERE id=$1`, id)
		if err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	if generation != r.OldGeneration {
		return finish("failed", "清理期间环境已更新，重置未完成")
	}
	// A generation whose residue an administrator has acknowledged is stranded on a worker that cannot be
	// reached. Its own unfinished operation, live peer and missing suspend proof stop being waited for; those
	// of every other generation still are. Nothing about the stranded generation is marked released.
	const forgiven = `EXISTS(SELECT 1 FROM assignment_generations g WHERE g.assignment_id=%s.assignment_id AND g.generation=%s.generation AND g.residue_acknowledged_at IS NOT NULL)`
	var unfinished, peers, cleaned, stranded bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM assignment_runtime_operations o WHERE o.assignment_id=$1 AND o.status NOT IN ('succeeded','handed_off') AND NOT `+fmt.Sprintf(forgiven, "o", "o")+`),
 EXISTS(SELECT 1 FROM access_leases l WHERE l.assignment_id=$1 AND l.deregistered_at IS NULL AND NOT `+fmt.Sprintf(forgiven, "l", "l")+`),
 EXISTS(SELECT 1 FROM assignment_runtime_operations WHERE assignment_id=$1 AND generation=$2 AND intent='suspend' AND intent_revision=$3 AND status='succeeded'),
 EXISTS(SELECT 1 FROM assignment_generations WHERE assignment_id=$1 AND generation=$2 AND residue_acknowledged_at IS NOT NULL)`, aid, generation, revision).Scan(&unfinished, &peers, &cleaned, &stranded); err != nil {
		return err
	}
	if (suspend && !stranded) || unfinished || peers || (!cleaned && !stranded) {
		_, err = tx.Exec(ctx, `UPDATE reset_requests SET updated_at=clock_timestamp() WHERE id=$1`, id)
		if err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	next := generation + 1
	if _, err = tx.Exec(ctx, `UPDATE assignments a SET generation=$2,active=true,suspend_pending=false,intent_revision=a.intent_revision+1,version=a.version+1,outcome=NULL,failure_class=NULL,failure_message=NULL,ready_deadline_at=LEAST(c.window_close_at,$3) FROM campaigns c WHERE a.id=$1 AND c.id=a.campaign_id`, aid, next, deadline); err != nil {
		return err
	}
	if err = s.rotateFlagInstances(ctx, tx, aid, next); err != nil {
		return err
	}
	if _, err = claimSubnet(ctx, tx, aid, next, s.exclusionSource(tx)); err != nil {
		return err
	}
	if err = recordResetGeneration(ctx, tx, aid, next, id); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE reset_requests SET status='rebuilding',new_generation=$2,updated_at=clock_timestamp() WHERE id=$1`, id, next); err != nil {
		return err
	}
	event := reconcile.NewRebuildEvent(aid, time.Now(), next)
	event.Reason = "reset_generation_committed"
	event.Message = id
	if err = appendAssignmentEvent(ctx, tx, event); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func recordResetGeneration(ctx context.Context, tx pgx.Tx, aid string, g int, request string) error {
	var c, t, r string
	if err := tx.QueryRow(ctx, `SELECT campaign_id,team_id,COALESCE(NULLIF(runtime_identity,''),revision_id) FROM assignments WHERE id=$1`, aid).Scan(&c, &t, &r); err != nil {
		return err
	}
	top, err := campaign.DeriveTopologyName(c, t, r, g)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE assignment_generations SET ended_at=COALESCE(ended_at,now()) WHERE assignment_id=$1 AND generation<$2`, aid, g); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO assignment_generations(assignment_id,generation,topology,reset_request_id) VALUES($1,$2,$3,NULLIF($4,'')) ON CONFLICT DO NOTHING`, aid, g, top, request); err != nil {
		return err
	}
	// The administrator's placement request travels with the generation it was made for, in this transaction.
	if _, err = tx.Exec(ctx, `UPDATE assignment_generations g SET placement_mode=r.placement_mode,placement_worker=r.placement_worker FROM reset_requests r WHERE r.id=$3 AND g.assignment_id=$1 AND g.generation=$2 AND r.placement_mode IS NOT NULL`, aid, g, request); err != nil {
		return err
	}
	// Do not send the replacement back to the worker the old generation was stranded on, unless an administrator
	// has said where it goes.
	_, err = tx.Exec(ctx, `UPDATE assignment_generations g SET placement_mode='avoid',placement_worker=p.residue_worker FROM assignment_generations p
 WHERE g.assignment_id=$1 AND g.generation=$2 AND g.placement_mode IS NULL AND p.assignment_id=g.assignment_id AND p.generation=$2-1 AND p.residue_acknowledged_at IS NOT NULL`, aid, g)
	return err
}

func (s *AssignmentRepository) AttemptRequest(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `UPDATE reset_requests SET last_attempt_at=clock_timestamp() WHERE id=$1 AND status IN ('awaiting_approval','pending','running','rebuilding')`, id)
	return err
}
