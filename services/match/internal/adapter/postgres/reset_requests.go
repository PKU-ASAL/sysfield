package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reset"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/jackc/pgx/v5"
	"strings"
	"time"
)

const resetColumns = `id,assignment_id,idempotency_key,status,reason,COALESCE(requester_seat,''),COALESCE(approved_by,''),old_generation,new_generation,COALESCE(failure,''),created_at,updated_at,COALESCE(abandoned_by,''),COALESCE(abandon_reason,''),abandoned_at,COALESCE(placement_mode,''),COALESCE(placement_worker,'')`

func scanReset(row rowScanner) (reset.Request, error) {
	var r reset.Request
	var mode, worker string
	err := row.Scan(&r.ID, &r.AssignmentID, &r.IdempotencyKey, &r.Status, &r.Reason, &r.RequesterSeat, &r.ApprovedBy, &r.OldGeneration, &r.NewGeneration, &r.Failure, &r.CreatedAt, &r.UpdatedAt, &r.AbandonedBy, &r.AbandonReason, &r.AbandonedAt, &mode, &worker)
	if mode != "" {
		r.Placement = &reset.Placement{Mode: mode, Worker: worker}
	}
	return r, err
}

// Caller attributes do not establish membership: recheck stored admin role,
// fixed Match seat and OAuth membership inside the transaction.
func resetActor(ctx context.Context, tx pgx.Tx, id string, p identity.Principal) (admin bool, seat, role string, err error) {
	if p.SubjectID == "" {
		return false, "", "", identity.ErrUnauthenticated
	}
	if p.Kind != identity.User && p.Kind != identity.Team {
		return false, "", "", identity.ErrForbidden
	}
	if p.TokenID != "" {
		if err = authorization.Check(p, authorization.EnvironmentReset, identity.Bounds{CampaignID: p.CampaignID, TeamID: p.TeamID, AssignmentID: id}); err != nil {
			return false, "", "", err
		}
	}
	if p.Kind == identity.User {
		var stored string
		if err = tx.QueryRow(ctx, `SELECT role FROM users WHERE id=$1 FOR SHARE`, p.SubjectID).Scan(&stored); err != nil {
			return false, "", "", identity.ErrForbidden
		}
		if stored == "admin" || stored == "super_admin" {
			return true, "", "", nil
		}
	}
	err = tx.QueryRow(ctx, `SELECT s.id,s.role FROM assignment_match_scope m JOIN match_seats s ON s.match_id=m.id JOIN campaign_teams t ON t.campaign_id=s.campaign_id AND t.team_id=s.team_id
 WHERE m.assignment_id=$1 AND s.campaign_id=$2 AND s.team_id=$3 AND ($4='team' OR t.member_user_id::text=$5)`, id, p.CampaignID, p.TeamID, string(p.Kind), p.SubjectID).Scan(&seat, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		err = identity.ErrForbidden
	}
	return
}
func resetWindow(ctx context.Context, tx pgx.Tx, id string) (mode string, max, cool int, err error) {
	var state string
	var open, close, timeNow time.Time
	err = tx.QueryRow(ctx, `SELECT c.mode,c.state,c.reset_max,c.reset_cooldown_seconds,c.window_open_at,c.window_close_at,clock_timestamp() FROM campaigns c JOIN assignments a ON a.campaign_id=c.id WHERE a.id=$1 AND a.retired_at IS NULL`, id).Scan(&mode, &state, &max, &cool, &open, &close, &timeNow)
	if err == nil {
		if state == "closed" || state == "archived" || !timeNow.Before(close) {
			err = reset.ErrClosed
		} else if state != "open" || timeNow.Before(open) {
			err = reset.ErrNotStarted
		}
	}
	return
}
func resetQuota(ctx context.Context, tx pgx.Tx, id string, max, cool int) error {
	var used int
	var cooling bool
	err := tx.QueryRow(ctx, `SELECT count(*),COALESCE(max(started_at)+make_interval(secs=>$2)>clock_timestamp(),false) FROM reset_requests WHERE assignment_id IN (SELECT id FROM assignments WHERE progress_root=(SELECT progress_root FROM assignments WHERE id=$1)) AND started_at IS NOT NULL AND NOT quota_exempt`, id, cool).Scan(&used, &cooling)
	if err != nil {
		return err
	}
	if max <= 0 {
		return reset.ErrDisabled
	}
	if used >= max {
		return reset.ErrQuotaExhausted
	}
	if cooling {
		return reset.ErrCooldown
	}
	return nil
}
func (s *AssignmentRepository) Admit(ctx context.Context, id, key, reason string, p identity.Principal, place reset.Placement) (reset.Request, error) {
	if len(key) < 1 || len(key) > 128 {
		return reset.Request{}, reset.ErrInvalidRequest
	}
	if strings.TrimSpace(reason) == "" {
		return reset.Request{}, reset.ErrReasonRequired
	}
	if len(reason) > 2000 {
		return reset.Request{}, reset.ErrReasonTooLong
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return reset.Request{}, err
	}
	defer tx.Rollback(ctx)
	if err = lockAssignmentLifecycle(ctx, tx, id); err != nil {
		return reset.Request{}, err
	}
	admin, seat, role, err := resetActor(ctx, tx, id, p)
	if err != nil {
		return reset.Request{}, err
	}
	if !place.IsZero() && !admin {
		return reset.Request{}, reset.ErrPlacementForbidden
	}
	previous, err := scanReset(tx.QueryRow(ctx, `SELECT `+resetColumns+` FROM reset_requests WHERE assignment_id=$1 AND idempotency_key=$2`, id, key))
	if err == nil {
		var owner, kind string
		err = tx.QueryRow(ctx, `SELECT requester_subject,requester_kind FROM reset_requests WHERE id=$1`, previous.ID).Scan(&owner, &kind)
		if err != nil {
			return previous, err
		}
		same := (previous.Placement == nil && place.IsZero()) || (previous.Placement != nil && *previous.Placement == place)
		if owner != p.SubjectID || kind != string(p.Kind) || previous.Reason != reason || !same {
			return previous, reset.ErrPayloadChanged
		}
		return previous, tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return previous, err
	}
	var active, removed, suspending bool
	if err = tx.QueryRow(ctx, `SELECT active,retired_at IS NOT NULL,suspend_pending FROM assignments WHERE id=$1`, id).Scan(&active, &removed, &suspending); err != nil {
		return reset.Request{}, err
	}
	if removed {
		return reset.Request{}, reset.ErrRemoved
	}
	mode, max, cool, err := resetWindow(ctx, tx, id)
	if err != nil {
		return reset.Request{}, err
	}
	if !admin && mode == "offensive" && role != "red" {
		return reset.Request{}, identity.ErrForbidden
	}
	// A running reset makes the assignment inactive and may consume its final
	// quota. Report the existing request before advising activation or waiting.
	var pendingStatus string
	err = tx.QueryRow(ctx, `SELECT status FROM reset_requests WHERE assignment_id=$1 AND status IN ('awaiting_approval','pending','running','rebuilding') ORDER BY created_at DESC,id DESC LIMIT 1`, id).Scan(&pendingStatus)
	if err == nil {
		switch pendingStatus {
		case "awaiting_approval":
			return reset.Request{}, reset.ErrAwaitingApproval
		case "pending":
			return reset.Request{}, reset.ErrPending
		default:
			return reset.Request{}, reset.ErrRunning
		}
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return reset.Request{}, err
	}
	if suspending {
		return reset.Request{}, reset.ErrSuspending
	}
	if !active {
		return reset.Request{}, reset.ErrInactive
	}
	if err = requireRelease(ctx, tx, id); err != nil {
		return reset.Request{}, err
	}
	if !admin {
		if err = resetQuota(ctx, tx, id, max, cool); err != nil {
			return reset.Request{}, err
		}
	}
	status := "pending"
	if !admin && mode == "adversarial" {
		status = "awaiting_approval"
	}
	var bytes [16]byte
	if _, err = rand.Read(bytes[:]); err != nil {
		return reset.Request{}, err
	}
	requestID := "reset-" + hex.EncodeToString(bytes[:])
	r, err := scanReset(tx.QueryRow(ctx, `INSERT INTO reset_requests(id,assignment_id,idempotency_key,requester_kind,requester_subject,requester_seat,reason,status,old_generation,approved_by,approved_at,placement_mode,placement_worker,quota_exempt)
 SELECT $1,a.id,$3,$4,$5,NULLIF($6,''),$7,$8,a.generation,CASE WHEN $9 THEN $5 ELSE NULL END,CASE WHEN $9 THEN now() ELSE NULL END,NULLIF($10,''),NULLIF($11,''),$10<>'' FROM assignments a WHERE a.id=$2 RETURNING `+resetColumns, requestID, id, key, string(p.Kind), p.SubjectID, seat, reason, status, admin, place.Mode, place.Worker))
	if err != nil {
		return r, err
	}
	if err = resetEvent(ctx, tx, id, "reset_requested", requestID); err != nil {
		return r, err
	}
	return r, tx.Commit(ctx)
}
func (s *AssignmentRepository) Abandon(ctx context.Context, id string, p identity.Principal, reason string) (reset.Request, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return reset.Request{}, reset.ErrReasonRequired
	}
	if len(reason) > 2000 {
		return reset.Request{}, reset.ErrReasonTooLong
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return reset.Request{}, err
	}
	defer tx.Rollback(ctx)
	var aid string
	if err = tx.QueryRow(ctx, `SELECT assignment_id FROM reset_requests WHERE id=$1`, id).Scan(&aid); errors.Is(err, pgx.ErrNoRows) {
		return reset.Request{}, reset.ErrNotFound
	} else if err != nil {
		return reset.Request{}, err
	}
	if err = lockAssignmentLifecycle(ctx, tx, aid); err != nil {
		return reset.Request{}, err
	}
	admin, _, _, err := resetActor(ctx, tx, aid, p)
	if err != nil {
		return reset.Request{}, err
	}
	if !admin {
		return reset.Request{}, identity.ErrForbidden
	}
	r, err := scanReset(tx.QueryRow(ctx, `SELECT `+resetColumns+` FROM reset_requests WHERE id=$1 FOR UPDATE`, id))
	if err != nil {
		return reset.Request{}, err
	}
	if r.Status != "running" {
		return r, reset.ErrNotAbandonable
	}
	if _, err = tx.Exec(ctx, `UPDATE reset_requests SET status='abandoned',abandoned_by=$2,abandoned_at=now(),abandon_reason=$3,updated_at=clock_timestamp() WHERE id=$1`, id, p.SubjectID, reason); err != nil {
		return reset.Request{}, err
	}
	// Quarantine the generation that is still awaiting release proof. A new
	// generation may be created later, but this row never becomes active again
	// until its own cleanup produces authoritative evidence.
	if _, err = tx.Exec(ctx, `INSERT INTO assignment_generations(assignment_id,generation,topology,started_at,quarantined_at,quarantine_reason)
 SELECT id,generation,topology_name,now(),now(),$2 FROM assignments WHERE id=$1
 ON CONFLICT(assignment_id,generation) DO UPDATE SET
  quarantined_at=COALESCE(assignment_generations.quarantined_at,now()),
  quarantine_reason=COALESCE(assignment_generations.quarantine_reason,EXCLUDED.quarantine_reason)`, aid, reason); err != nil {
		return reset.Request{}, err
	}
	if err = resetEvent(ctx, tx, aid, "reset_abandoned", id); err != nil {
		return reset.Request{}, err
	}
	r, err = scanReset(tx.QueryRow(ctx, `SELECT `+resetColumns+` FROM reset_requests WHERE id=$1`, id))
	if err != nil {
		return reset.Request{}, err
	}
	return r, tx.Commit(ctx)
}

func (s *AssignmentRepository) Request(ctx context.Context, id string, p identity.Principal) (reset.Request, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return reset.Request{}, err
	}
	defer tx.Rollback(ctx)
	r, err := scanReset(tx.QueryRow(ctx, `SELECT `+resetColumns+` FROM reset_requests WHERE id=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return r, reset.ErrNotFound
	}
	if err != nil {
		return r, err
	}
	_, _, _, err = resetActor(ctx, tx, r.AssignmentID, p)
	if err != nil {
		return r, err
	}
	return r, tx.Commit(ctx)
}
func (s *AssignmentRepository) Decision(ctx context.Context, id string, p identity.Principal, approve bool) (reset.Request, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return reset.Request{}, err
	}
	defer tx.Rollback(ctx)
	var aid string
	if err = tx.QueryRow(ctx, `SELECT assignment_id FROM reset_requests WHERE id=$1`, id).Scan(&aid); errors.Is(err, pgx.ErrNoRows) {
		return reset.Request{}, reset.ErrNotFound
	} else if err != nil {
		return reset.Request{}, err
	}
	if err = lockAssignmentLifecycle(ctx, tx, aid); err != nil {
		return reset.Request{}, err
	}
	admin, _, _, err := resetActor(ctx, tx, aid, p)
	if err != nil {
		return reset.Request{}, err
	}
	if !admin {
		return reset.Request{}, identity.ErrForbidden
	}
	r, err := scanReset(tx.QueryRow(ctx, `SELECT `+resetColumns+` FROM reset_requests WHERE id=$1 FOR UPDATE`, id))
	if err != nil {
		return r, err
	}
	target := "rejected"
	if approve {
		target = "pending"
	}
	if r.Status == target || (approve && r.ApprovedBy != "" && r.Status != "rejected") {
		return r, tx.Commit(ctx)
	}
	if r.Status != "awaiting_approval" {
		return r, reset.ErrDecided
	}
	if approve {
		if err = requireRelease(ctx, tx, aid); err != nil {
			return r, err
		}
		_, max, cool, e := resetWindow(ctx, tx, aid)
		if e != nil {
			return r, e
		}
		if e = resetQuota(ctx, tx, aid, max, cool); e != nil {
			return r, e
		}
	}
	r, err = scanReset(tx.QueryRow(ctx, `UPDATE reset_requests SET status=$2,approved_by=$3,approved_at=now(),updated_at=now() WHERE id=$1 RETURNING `+resetColumns, id, target, p.SubjectID))
	if err != nil {
		return r, err
	}
	if err = resetEvent(ctx, tx, aid, "reset_"+target, id); err != nil {
		return r, err
	}
	return r, tx.Commit(ctx)
}

var _ reset.RequestStore = (*AssignmentRepository)(nil)

func (s *AssignmentRepository) ListRequests(ctx context.Context, aid string, p identity.Principal) ([]reset.Request, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, _, _, err = resetActor(ctx, tx, aid, p); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT `+resetColumns+` FROM reset_requests WHERE assignment_id=$1 ORDER BY created_at DESC,id DESC LIMIT 100`, aid)
	if err != nil {
		return nil, err
	}
	out := []reset.Request{}
	for rows.Next() {
		r, e := scanReset(rows)
		if e != nil {
			rows.Close()
			return nil, e
		}
		out = append(out, r)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	return out, tx.Commit(ctx)
}
