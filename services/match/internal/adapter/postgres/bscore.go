package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	bs "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/adjustedscoring"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type BScoreStore struct{ pool *pgxpool.Pool }

func NewBScoreStore(p *pgxpool.Pool) *BScoreStore { return &BScoreStore{pool: p} }
func (s *BScoreStore) Configure(ctx context.Context, p identity.Principal, cid string, c bs.Config) error {
	if !p.IsAdmin() || p.TokenID != "" {
		return identity.ErrForbidden
	}
	if strings.TrimSpace(c.Publisher) != c.Publisher || c.Publisher == "" || len(c.Publisher) > 80 || !c.AcceptUntil.After(time.Now()) {
		return bs.ErrInvalid
	}
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	if _, e = serviceManagerRole(ctx, tx, p); e != nil {
		return e
	}
	var close time.Time
	var state string
	if e = tx.QueryRow(ctx, `SELECT window_close_at,state FROM campaigns WHERE id=$1 FOR SHARE`, cid).Scan(&close, &state); e != nil {
		return e
	}
	if c.AcceptUntil.Before(close) {
		return bs.ErrInvalid
	}
	// This is an explicitly audited operational B configuration, not an edit to
	// the frozen A scoring policy. Allow delayed analysis after campaign archive.
	_, e = tx.Exec(ctx, `INSERT INTO bscore_campaigns(campaign_id,publisher,accept_until) VALUES($1,$2,$3)
 ON CONFLICT(campaign_id) DO UPDATE SET publisher=excluded.publisher,accept_until=excluded.accept_until`, cid, c.Publisher, c.AcceptUntil)
	if e != nil {
		return e
	}
	raw, _ := json.Marshal(c)
	_, e = tx.Exec(ctx, `INSERT INTO bscore_admin_events(campaign_id,actor,config) VALUES($1,$2,$3)`, cid, p.SubjectID, raw)
	if e != nil {
		return e
	}
	return tx.Commit(ctx)
}
func (s *BScoreStore) Accept(ctx context.Context, p identity.Principal, c bs.Command) (bs.Receipt, error) {
	out := bs.Receipt{RequestID: c.RequestID, RequestVersion: c.Version}
	if p.Kind != identity.Service || p.TokenID == "" || p.Bounds.CampaignID == "" || p.Bounds.AssignmentID != "" || p.Bounds.Generation != 0 {
		return out, identity.ErrForbidden
	}
	if c.RequestID == "" || len(c.RequestID) > 128 || c.AssignmentID == "" || len(c.AssignmentID) > 128 || c.RevisionID == "" || len(c.RevisionID) > 256 || c.Generation < 0 || c.Version < 1 || c.Version > 9007199254740991 || c.BPS == nil || *c.BPS < 0 || *c.BPS > 10000 || len(c.ObjectiveKey) > 128 || (c.UseEnvironmentDefault && c.ObjectiveKey == "") || len(c.Reason) > 500 {
		return out, bs.ErrInvalid
	}
	if c.UseEnvironmentDefault && *c.BPS != 0 {
		return out, bs.ErrInvalid
	}
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return out, e
	}
	defer tx.Rollback(ctx)
	_, e = tx.Exec(ctx, `SET LOCAL lock_timeout='2s'`)
	if e != nil {
		return out, e
	}
	_, e = tx.Exec(ctx, `SET LOCAL statement_timeout='5s'`)
	if e != nil {
		return out, e
	}
	// Match credential-management lock order: administrator, credential. Stored
	// values, not cached caller fields, determine the writing service and scope.
	var issuer string
	if e = tx.QueryRow(ctx, `SELECT issuer_user_id::text FROM api_credentials WHERE id=$1`, p.TokenID).Scan(&issuer); e != nil {
		return out, identity.ErrUnauthenticated
	}
	var role, status string
	if e = tx.QueryRow(ctx, `SELECT role,status FROM users WHERE id=$1 FOR SHARE`, issuer).Scan(&role, &status); e != nil {
		return out, e
	}
	if status != "approved" || (role != "admin" && role != "super_admin") {
		return out, identity.ErrUnauthenticated
	}
	token, e := scanToken(tx.QueryRow(ctx, `SELECT `+tokenColumns+` FROM api_credentials WHERE id=$1 AND revoked_at IS NULL AND expires_at>now() FOR SHARE`, p.TokenID))
	if e != nil {
		return out, identity.ErrUnauthenticated
	}
	stored := token.Principal
	if stored.Kind != identity.Service || stored.SubjectID != p.SubjectID || stored.Bounds != p.Bounds {
		return out, identity.ErrForbidden
	}
	if e = authorization.Check(stored, "scoring:adjustment:write", stored.Bounds); e != nil {
		return out, e
	}
	var publisher string
	var until time.Time
	if e = tx.QueryRow(ctx, `SELECT publisher,accept_until FROM bscore_campaigns WHERE campaign_id=$1 FOR SHARE`, p.Bounds.CampaignID).Scan(&publisher, &until); errors.Is(e, pgx.ErrNoRows) {
		return out, bs.ErrClosed
	} else if e != nil {
		return out, e
	}
	if publisher != p.SubjectID {
		return out, identity.ErrForbidden
	}
	raw, _ := json.Marshal(c)
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	// Shared lifecycle locks serialize generation and eligibility changes with
	// acceptance, including the receipt path. Seat identity itself is immutable.
	var cid string
	if e = tx.QueryRow(ctx, `SELECT campaign_id FROM assignments WHERE id=$1`, c.AssignmentID).Scan(&cid); errors.Is(e, pgx.ErrNoRows) {
		return out, bs.ErrTargetContext
	} else if e != nil {
		return out, e
	}
	if cid != stored.Bounds.CampaignID {
		return out, identity.ErrForbidden
	}
	if e = lockAssignmentOwnership(ctx, tx, c.AssignmentID); e != nil {
		return out, e
	}
	var root, rev, blueTeam string
	var generation int
	var included, canonical bool
	e = tx.QueryRow(ctx, fmt.Sprintf(`SELECT a.progress_root,a.revision_id,a.generation,a.score_included,
	 COALESCE(blue.team_id,''),a.id=(%s)
	 FROM assignments a JOIN assignment_match_scope m ON m.assignment_id=a.id AND m.campaign_id=a.campaign_id
	 LEFT JOIN match_seats blue ON blue.match_id=m.id AND blue.campaign_id=m.campaign_id AND blue.role='blue'
	 WHERE a.id=$1 FOR SHARE OF a`, fmt.Sprintf(canonicalBScoreAssignment, "a.progress_root")), c.AssignmentID).
		Scan(&root, &rev, &generation, &included, &blueTeam, &canonical)
	if e != nil {
		return out, e
	}
	if stored.Bounds.TeamID != "" && stored.Bounds.TeamID != blueTeam {
		return out, identity.ErrForbidden
	}
	if rev != c.RevisionID || generation != c.Generation || !included || !canonical {
		return out, bs.ErrTargetContext
	}
	if c.ObjectiveKey != "" {
		var exists bool
		if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM jsonb_array_elements(canary_variable::jsonb) f WHERE f->>'name'=$2) FROM assignments WHERE id=$1`, c.AssignmentID, c.ObjectiveKey).Scan(&exists); e != nil {
			return out, e
		}
		if !exists {
			return out, bs.ErrInvalid
		}
	}
	if e = s.ensureTarget(ctx, tx, c.AssignmentID); e != nil {
		return out, e
	}
	// Serialize every scope with the worker, including the first override row.
	if e = tx.QueryRow(ctx, `SELECT accepted_version,applied_version FROM bscore_targets WHERE progress_root=$1 FOR UPDATE`, root).Scan(&out.AcceptedVersion, &out.AppliedVersion); e != nil {
		return out, e
	}
	if c.ObjectiveKey != "" {
		_, e = tx.Exec(ctx, `INSERT INTO bscore_objective_adjustments(progress_root,objective_key) VALUES($1,$2) ON CONFLICT DO NOTHING`, root, c.ObjectiveKey)
		if e == nil {
			e = tx.QueryRow(ctx, `SELECT accepted_version,applied_version FROM bscore_objective_adjustments WHERE progress_root=$1 AND objective_key=$2 FOR UPDATE`, root, c.ObjectiveKey).Scan(&out.AcceptedVersion, &out.AppliedVersion)
		}
	}
	if e != nil {
		return out, e
	}
	checkRequestID := func() error {
		var oldDigest, oldCampaign, oldRoot string
		err := tx.QueryRow(ctx, `SELECT payload_digest,campaign_id,progress_root FROM bscore_commands WHERE publisher=$1 AND request_id=$2`, publisher, c.RequestID).
			Scan(&oldDigest, &oldCampaign, &oldRoot)
		if err != nil {
			return err
		}
		if oldCampaign != cid {
			return identity.ErrForbidden
		}
		if oldDigest != digest || oldRoot != root {
			return bs.ErrConflict
		}
		return nil
	}
	if e = checkRequestID(); e == nil {
		return out, tx.Commit(ctx)
	} else if !errors.Is(e, pgx.ErrNoRows) {
		return out, e
	}
	if !time.Now().Before(until) {
		return out, bs.ErrClosed
	}
	if c.Version < out.AcceptedVersion {
		return out, bs.ErrConflict
	}
	if c.Version == out.AcceptedVersion {
		// Compare the accepted instruction at this scoring scope. Request ID and
		// validated assignment context may change after reset or replacement.
		var prior bs.Command
		e = tx.QueryRow(ctx, `SELECT payload FROM bscore_commands WHERE progress_root=$1 AND objective_key=$2 AND version=$3`, root, c.ObjectiveKey, c.Version).Scan(&prior)
		if errors.Is(e, pgx.ErrNoRows) {
			return out, bs.ErrConflict
		}
		if e != nil {
			return out, e
		}
		if prior.BPS == nil || *prior.BPS != *c.BPS || prior.UseEnvironmentDefault != c.UseEnvironmentDefault || prior.Reason != c.Reason {
			return out, bs.ErrConflict
		}
		return out, tx.Commit(ctx)
	}
	tag, e := tx.Exec(ctx, `INSERT INTO bscore_commands(publisher,request_id,progress_root,campaign_id,credential_id,objective_key,version,payload_digest,payload) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)
	 ON CONFLICT (publisher,request_id) DO NOTHING`, publisher, c.RequestID, root, cid, p.TokenID, c.ObjectiveKey, c.Version, digest, raw)
	if e != nil {
		return out, e
	}
	if tag.RowsAffected() == 0 {
		// A different target can claim this publisher-wide ID concurrently.
		if e = checkRequestID(); e != nil {
			return out, e
		}
		return out, tx.Commit(ctx)
	}
	if c.ObjectiveKey == "" {
		_, e = tx.Exec(ctx, `UPDATE bscore_targets SET bps=$2,accepted_version=$3,dirty=true WHERE progress_root=$1`, root, *c.BPS, c.Version)
	} else {
		_, e = tx.Exec(ctx, `UPDATE bscore_objective_adjustments SET bps=$3,use_environment_default=$4,accepted_version=$5,dirty=true WHERE progress_root=$1 AND objective_key=$2`, root, c.ObjectiveKey, *c.BPS, c.UseEnvironmentDefault, c.Version)
	}
	if e != nil {
		return out, e
	}
	if c.ObjectiveKey != "" {
		if _, e = tx.Exec(ctx, `UPDATE bscore_targets SET dirty=true WHERE progress_root=$1`, root); e != nil {
			return out, e
		}
	}
	out.AcceptedVersion = c.Version
	return out, tx.Commit(ctx)
}
func (s *BScoreStore) ensureTarget(ctx context.Context, tx pgx.Tx, id string) error {
	_, e := tx.Exec(ctx, `INSERT INTO bscore_targets(progress_root,campaign_id,assignment_id,revision_id,generation,team_id,match_id,display_name)
 SELECT a.progress_root,a.campaign_id,a.id,a.revision_id,a.generation,seat.team_id,m.id,COALESCE(cs.display_name,a.revision_id)
 FROM assignments a JOIN assignment_match_scope m ON m.assignment_id=a.id
 JOIN match_seats seat ON seat.match_id=m.id AND seat.role='red' AND seat.campaign_id=a.campaign_id
 LEFT JOIN campaign_scenarios cs ON cs.campaign_id=a.campaign_id AND cs.revision_id=a.revision_id
 WHERE a.id=$1 ON CONFLICT(progress_root) DO NOTHING`, id)
	return e
}
