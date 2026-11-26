package postgres

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/enrollment"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/jackc/pgx/v5"
	"sort"
	"time"
)

func (s *TeamEnrollmentStore) ReissueInvitations(ctx context.Context, campaign, actor string, drafts []enrollment.InvitationDraft) (enrollment.BatchInvitations, error) {
	out := enrollment.BatchInvitations{Issued: []enrollment.IssuedInvitation{}, Skipped: []enrollment.SkippedInvitation{}}
	if len(drafts) == 0 || len(drafts) > enrollment.MaxBatchInvitations {
		return out, enrollment.ErrBatchInvitations
	}
	drafts = append([]enrollment.InvitationDraft(nil), drafts...)
	sort.Slice(drafts, func(i, j int) bool { return drafts[i].TeamID < drafts[j].TeamID })
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SET LOCAL lock_timeout='5s'; SET LOCAL statement_timeout='15s'`); err != nil {
		return out, err
	}
	var role, status string
	if err = tx.QueryRow(ctx, `SELECT role,status FROM users WHERE id=$1 FOR SHARE`, actor).Scan(&role, &status); err != nil {
		return out, identity.ErrForbidden
	}
	if status != "approved" || (role != "admin" && role != "super_admin") {
		return out, identity.ErrForbidden
	}
	var closeAt time.Time
	if err = tx.QueryRow(ctx, `SELECT window_close_at FROM campaigns WHERE id=$1 AND state IN ('committed','open') AND window_close_at>clock_timestamp() FOR SHARE`, campaign).Scan(&closeAt); err != nil {
		return out, enrollment.ErrBatchInvitations
	}
	type team struct{ id, name, email, uid, digest string }
	teams := []team{}
	// Lock and verify ALL target memberships before changing invitations.
	for i, d := range drafts {
		if d.TeamID == "" || (i > 0 && drafts[i-1].TeamID == d.TeamID) {
			return out, enrollment.ErrBatchInvitations
		}
		t := team{id: d.TeamID, digest: d.Digest}
		if err = tx.QueryRow(ctx, `SELECT name,contact_email,COALESCE(member_user_id::text,'') FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2 FOR UPDATE`, campaign, d.TeamID).Scan(&t.name, &t.email, &t.uid); err != nil {
			return out, enrollment.ErrBatchInvitations
		}
		teams = append(teams, t)
	}
	for _, t := range teams {
		// Separate statement after the team lock sees any activation that won the lock.
		var activated bool
		if t.uid == "" {
			return out, enrollment.ErrBatchInvitations
		}
		if err = tx.QueryRow(ctx, `SELECT activated_at IS NOT NULL,status FROM users WHERE id=$1 FOR SHARE`, t.uid).Scan(&activated, &status); err != nil {
			return out, err
		}
		reason := ""
		if activated {
			reason = "activated"
		} else if status != "approved" {
			reason = "account_not_approved"
		}
		var hasToken bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM team_tokens WHERE campaign_id=$1 AND team_id=$2 AND revoked_at IS NULL)`, campaign, t.id).Scan(&hasToken); err != nil {
			return out, err
		}
		if reason == "" && hasToken {
			reason = "existing_credential"
		}
		if reason != "" {
			out.Skipped = append(out.Skipped, enrollment.SkippedInvitation{TeamID: t.id, Reason: reason})
			continue
		}
		if _, err = tx.Exec(ctx, `UPDATE team_invitations SET revoked_at=clock_timestamp() WHERE campaign_id=$1 AND team_id=$2 AND used_at IS NULL AND revoked_at IS NULL`, campaign, t.id); err != nil {
			return out, err
		}
		item := enrollment.IssuedInvitation{TeamID: t.id, Name: t.name, Email: t.email}
		if err = tx.QueryRow(ctx, `INSERT INTO team_invitations(digest,campaign_id,team_id,expires_at)
 SELECT $1,$2,$3,LEAST($4::timestamptz,clock_timestamp()+make_interval(secs => $5)) WHERE $4::timestamptz>clock_timestamp() RETURNING expires_at`, t.digest, campaign, t.id, closeAt, s.invitationSeconds()).Scan(&item.ExpiresAt); err != nil {
			return out, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO team_identity_events(campaign_id,team_id,action,actor) VALUES($1,$2,'reissue_unactivated_invitation',$3)`, campaign, t.id, actor); err != nil {
			return out, err
		}
		out.Issued = append(out.Issued, item)
	}
	return out, tx.Commit(ctx)
}
