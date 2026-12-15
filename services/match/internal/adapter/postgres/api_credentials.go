package postgres

import (
	"context"
	"slices"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/jackc/pgx/v5"
)

const tokenColumns = `id,name,subject_kind,subject_user_id,subject_external_id,scopes,campaign_id,team_id,assignment_id,generation,created_at,expires_at,revoked_at,COALESCE(source_login_credential,''),COALESCE(parent_credential_id,'')`

func principalColumns(p identity.Principal) (any, any) {
	if p.Kind == identity.User {
		return p.SubjectID, nil
	}
	return nil, p.SubjectID
}

func scanToken(row pgx.Row) (credentials.Token, error) {
	var t credentials.Token
	p := &t.Principal
	b := &p.Bounds
	var userID, externalID *string
	err := row.Scan(&t.ID, &t.Name, &p.Kind, &userID, &externalID, &p.Scopes, &b.CampaignID, &b.TeamID, &b.AssignmentID, &b.Generation, &t.CreatedAt, &t.ExpiresAt, &t.RevokedAt, &p.SourceCredential, &t.ParentCredentialID)
	if err != nil {
		return t, err
	}
	if p.Kind == identity.User {
		p.SubjectID = *userID
	} else {
		p.SubjectID = *externalID
	}
	p.TokenID = t.ID
	p.TokenExpiresAt = t.ExpiresAt
	p.CampaignID = b.CampaignID
	p.TeamID = b.TeamID
	return t, err
}
func (s *SecurityStore) Create(ctx context.Context, issuer identity.Principal, t credentials.Token, hash string) error {
	if issuer.SubjectID == "" {
		return identity.ErrForbidden
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	p := t.Principal
	b := p.Bounds
	parentCredentialID := ""
	// User credentials always inherit their issuer. Only administrators may create services.
	if p.Kind == identity.Service {
		if issuer.TokenID != "" {
			return identity.ErrForbidden
		}
		var role, status string
		if !issuer.IsAdmin() {
			return identity.ErrForbidden
		}
		if err = tx.QueryRow(ctx, `SELECT role,status FROM users WHERE id=$1 FOR SHARE`, issuer.SubjectID).Scan(&role, &status); err != nil {
			return securityErr(err)
		}
		if status != "approved" {
			return identity.ErrForbidden
		}
		if err = identity.ValidateServiceCredential(role, p.SubjectID, b, p.Scopes); err != nil {
			return err
		}
		if b.CampaignID != "" {
			var campaignID string
			if err = tx.QueryRow(ctx, `SELECT id FROM campaigns WHERE id=$1 FOR SHARE`, b.CampaignID).Scan(&campaignID); err != nil {
				return securityErr(err)
			}
		}
		if b.TeamID != "" {
			var teamID string
			if err = tx.QueryRow(ctx, `SELECT team_id FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2 FOR SHARE`, b.CampaignID, b.TeamID).Scan(&teamID); err != nil {
				if err == pgx.ErrNoRows {
					return identity.ErrForbidden
				}
				return err
			}
		}
	} else if b.AssignmentID == "" {
		// 选手端操作凭据: campaign+team bound, deliberately not pinned to one
		// assignment so it can list, switch and download across the team. Only a
		// browser session issues it; a portal credential may not mint another.
		if issuer.TokenID != "" {
			return identity.ErrForbidden
		}
		if p.Kind != issuer.Kind || p.SubjectID != issuer.SubjectID || b.Generation != 0 {
			return identity.ErrForbidden
		}
		if !authorization.ValidContestantPortalScopes(p.Scopes) {
			return identity.ErrForbidden
		}
		if b.CampaignID == "" || b.TeamID == "" || issuer.CampaignID != b.CampaignID || issuer.TeamID != b.TeamID {
			return identity.ErrForbidden
		}
		if issuer.ScopeCampaignID != "" && (issuer.ScopeCampaignID != b.CampaignID || issuer.ScopeTeamID != b.TeamID) {
			return identity.ErrForbidden
		}
		userID, _ := principalColumns(p)
		var valid bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(
			SELECT 1 FROM campaigns c JOIN campaign_teams t ON t.campaign_id=c.id AND t.team_id=$2
			WHERE c.id=$1 AND c.state='open' AND c.window_close_at>now() AND c.window_close_at>=$3
			AND (($4='team' AND t.member_user_id IS NULL) OR (t.member_user_id=$5 AND EXISTS(SELECT 1 FROM users u WHERE u.id=$5 AND u.status='approved'))))`,
			b.CampaignID, b.TeamID, t.ExpiresAt, p.Kind, userID).Scan(&valid); err != nil {
			return err
		}
		if !valid {
			return credentials.ErrInvalidRequest
		}
		if issuer.SourceCredential != "" {
			var active bool
			if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM team_tokens WHERE token_hash=$1 AND campaign_id=$2 AND team_id=$3 AND revoked_at IS NULL AND expires_at>now())`, issuer.SourceCredential, b.CampaignID, b.TeamID).Scan(&active); err != nil {
				return err
			}
			if !active {
				return identity.ErrUnauthenticated
			}
		}
	} else {
		if issuer.TokenID != "" {
			if err = validateDelegatingPortal(ctx, tx, issuer, t); err != nil {
				return err
			}
			parentCredentialID = issuer.TokenID
		}
		if p.Kind != issuer.Kind || p.SubjectID != issuer.SubjectID {
			return identity.ErrForbidden
		}
		if issuer.ScopeCampaignID != "" && (issuer.ScopeCampaignID != b.CampaignID || issuer.ScopeTeamID != b.TeamID) {
			return identity.ErrForbidden
		}
		var state, seatRole string
		var active bool
		var outcome *string
		var closeAt time.Time
		var actual identity.Bounds
		actual.AssignmentID = b.AssignmentID
		if err = lockAssignmentOwnership(ctx, tx, b.AssignmentID); err != nil {
			return securityErr(err)
		}
		err = tx.QueryRow(ctx, `SELECT a.campaign_id,$2::text,a.generation,a.active,a.outcome,c.state,c.window_close_at,
		CASE WHEN EXISTS(SELECT 1 FROM assignment_match_scope m JOIN match_seats seat ON seat.match_id=m.id AND seat.role='red' AND seat.team_id=$2 WHERE m.assignment_id=a.id) THEN 'red'
		WHEN EXISTS(SELECT 1 FROM match_environments e JOIN matches g ON g.id=e.match_id LEFT JOIN match_observers o ON o.match_id=g.id WHERE e.assignment_id=a.id AND COALESCE(o.team_id,g.blue_team_id)=$2) THEN 'blue'
		ELSE '' END
		FROM assignments a JOIN campaigns c ON c.id=a.campaign_id WHERE a.id=$1 AND a.retired_at IS NULL FOR SHARE OF a,c`, b.AssignmentID, b.TeamID).Scan(&actual.CampaignID, &actual.TeamID, &actual.Generation, &active, &outcome, &state, &closeAt, &seatRole)
		if err != nil {
			return securityErr(err)
		}
		if actual != b || seatRole == "" || state != "open" || t.ExpiresAt.After(closeAt) {
			return credentials.ErrInvalidRequest
		}
		if p.Kind == identity.User {
			var member string
			err = tx.QueryRow(ctx, `SELECT t.member_user_id FROM campaign_teams t JOIN users u ON u.id=t.member_user_id WHERE t.campaign_id=$1 AND t.team_id=$2 AND t.member_user_id=$3 AND u.status='approved' FOR SHARE OF t,u`, b.CampaignID, b.TeamID, p.SubjectID).Scan(&member)
			if err != nil {
				return securityErr(err)
			}
		} else if issuer.CampaignID != b.CampaignID || issuer.TeamID != b.TeamID {
			return identity.ErrForbidden
		} else {
			var legacy bool
			if err := tx.QueryRow(ctx, `SELECT member_user_id IS NULL FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2`, b.CampaignID, b.TeamID).Scan(&legacy); err != nil || !legacy {
				return identity.ErrForbidden
			}
		}
		if issuer.SourceCredential != "" {
			var valid bool
			if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM team_tokens WHERE token_hash=$1 AND campaign_id=$2 AND team_id=$3 AND revoked_at IS NULL AND expires_at>now())`, issuer.SourceCredential, b.CampaignID, b.TeamID).Scan(&valid); err != nil {
				return err
			}
			if !valid {
				return identity.ErrUnauthenticated
			}
		}
		for _, scope := range p.Scopes {
			if (seatRole == "red" && scope != authorization.FlagSubmit) || (seatRole == "blue" && scope != authorization.ObservationsRead && scope != authorization.ObservationsExport) {
				return identity.ErrForbidden
			}
		}
		if slices.Contains(p.Scopes, authorization.FlagSubmit) && (!active || outcome == nil || campaign.Outcome(*outcome) != campaign.OutcomeReady) {
			return credentials.ErrNotReady
		}
		if err = requireRelease(ctx, tx, b.AssignmentID); err != nil {
			return err
		}
	}
	subjectUserID, subjectExternalID := principalColumns(p)
	issuerUserID, issuerExternalID := principalColumns(issuer)
	_, err = tx.Exec(ctx, `INSERT INTO api_credentials(id,name,token_hash,subject_kind,subject_user_id,subject_external_id,issuer_kind,issuer_user_id,issuer_external_id,scopes,campaign_id,team_id,assignment_id,generation,created_at,expires_at,source_login_credential,parent_credential_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,NULLIF($17,''),NULLIF($18,''))`, t.ID, t.Name, hash, p.Kind, subjectUserID, subjectExternalID, issuer.Kind, issuerUserID, issuerExternalID, p.Scopes, b.CampaignID, b.TeamID, b.AssignmentID, b.Generation, t.CreatedAt, t.ExpiresAt, issuer.SourceCredential, parentCredentialID)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO security_events(subject_kind,subject_user_id,subject_external_id,credential_id,action) VALUES($1,$2,$3,$4,'credential.create')`, issuer.Kind, issuerUserID, issuerExternalID, t.ID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// validateDelegatingPortal restricts token-to-token issuance to the one case
// the package manager needs: a live 选手端操作凭据 handing out a strictly
// narrower, single-assignment flag credential for the same team.
func validateDelegatingPortal(ctx context.Context, tx pgx.Tx, issuer identity.Principal, t credentials.Token) error {
	var scopes []string
	var campaignID, teamID string
	var revokedAt *time.Time
	var expiresAt time.Time
	if err := tx.QueryRow(ctx, `SELECT scopes,campaign_id,team_id,revoked_at,expires_at FROM api_credentials WHERE id=$1 FOR SHARE`, issuer.TokenID).Scan(&scopes, &campaignID, &teamID, &revokedAt, &expiresAt); err != nil {
		return securityErr(err)
	}
	p := t.Principal
	if revokedAt != nil || !expiresAt.After(time.Now()) ||
		!authorization.ValidContestantPortalScopes(scopes) ||
		campaignID != issuer.CampaignID || teamID != issuer.TeamID ||
		p.Kind != issuer.Kind || p.SubjectID != issuer.SubjectID ||
		len(p.Scopes) != 1 || p.Scopes[0] != authorization.FlagSubmit ||
		p.Bounds.CampaignID != campaignID || p.Bounds.TeamID != teamID ||
		p.Bounds.AssignmentID == "" ||
		t.ExpiresAt.After(expiresAt) {
		return identity.ErrForbidden
	}
	return nil
}

func (s *SecurityStore) Authenticate(ctx context.Context, hash string) (identity.Principal, error) {
	t, err := scanToken(s.pool.QueryRow(ctx, `SELECT `+tokenColumns+` FROM api_credentials WHERE token_hash=$1 AND revoked_at IS NULL AND expires_at>now()`, hash))
	if err != nil {
		return identity.Principal{}, securityErr(err)
	}
	p := t.Principal
	if t.ParentCredentialID != "" {
		// A delegated assignment credential dies with the 选手端操作凭据 that
		// issued it, even if the child's own expiry is later.
		var parentLive bool
		if err = s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM api_credentials WHERE id=$1 AND revoked_at IS NULL AND expires_at>now())`, t.ParentCredentialID).Scan(&parentLive); err != nil {
			return identity.Principal{}, err
		}
		if !parentLive {
			return identity.Principal{}, identity.ErrUnauthenticated
		}
	}
	if p.SourceCredential != "" {
		var valid bool
		if err = s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM team_tokens WHERE token_hash=$1 AND revoked_at IS NULL AND expires_at>now())`, p.SourceCredential).Scan(&valid); err != nil {
			return identity.Principal{}, err
		}
		if !valid {
			return identity.Principal{}, identity.ErrUnauthenticated
		}
	}
	if p.Kind == identity.Service {
		var enabled bool
		err = s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM api_credentials k JOIN users u ON u.id=k.issuer_user_id WHERE k.id=$1 AND u.role IN ('admin','super_admin') AND u.status='approved')`, t.ID).Scan(&enabled)
		if err != nil {
			return identity.Principal{}, err
		}
		if !enabled {
			return identity.Principal{}, identity.ErrUnauthenticated
		}
		return p, nil
	}
	userID, _ := principalColumns(p)
	if p.Bounds.AssignmentID == "" {
		// A 选手端操作凭据 stays valid while its campaign is open and the team
		// still exists. Per-assignment seat checks happen in the handlers.
		var member bool
		err = s.pool.QueryRow(ctx, `SELECT EXISTS(
			SELECT 1 FROM campaigns c JOIN campaign_teams t ON t.campaign_id=c.id AND t.team_id=$2
			WHERE c.id=$1 AND c.state='open' AND c.window_close_at>now()
			AND (($3='team' AND t.member_user_id IS NULL) OR (t.member_user_id=$4 AND EXISTS(SELECT 1 FROM users u WHERE u.id=$4 AND u.status='approved'))))`,
			p.CampaignID, p.TeamID, p.Kind, userID).Scan(&member)
		if err != nil {
			return identity.Principal{}, err
		}
		if !member {
			return identity.Principal{}, identity.ErrUnauthenticated
		}
		return p, nil
	}
	if err = requireRelease(ctx, s.pool, p.Bounds.AssignmentID); err != nil {
		return identity.Principal{}, identity.ErrUnauthenticated
	}
	var member bool
	requiresReady := slices.Contains(p.Scopes, authorization.FlagSubmit)
	err = s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM assignments a JOIN campaigns c ON c.id=a.campaign_id
		JOIN campaign_teams t ON t.campaign_id=a.campaign_id AND t.team_id=$3
		WHERE a.id=$1 AND a.campaign_id=$2 AND a.generation=$4 AND c.window_close_at>now() AND c.state='open' AND a.retired_at IS NULL
		AND (NOT $7 OR (a.active AND a.outcome='ready'))
		AND (($5='team' AND t.member_user_id IS NULL) OR (t.member_user_id=$6 AND EXISTS(SELECT 1 FROM users u WHERE u.id=$6 AND u.status='approved')))
		AND (EXISTS(SELECT 1 FROM assignment_match_scope m JOIN match_seats seat ON seat.match_id=m.id AND seat.role='red' AND seat.team_id=$3 WHERE m.assignment_id=a.id)
		 OR EXISTS(SELECT 1 FROM match_environments e JOIN matches g ON g.id=e.match_id LEFT JOIN match_observers o ON o.match_id=g.id WHERE e.assignment_id=a.id AND COALESCE(o.team_id,g.blue_team_id)=$3)))`, p.Bounds.AssignmentID, p.CampaignID, p.TeamID, p.Bounds.Generation, p.Kind, userID, requiresReady).Scan(&member)
	if err != nil {
		return identity.Principal{}, err
	}
	if !member {
		return identity.Principal{}, identity.ErrUnauthenticated
	}
	return p, nil
}
func (s *SecurityStore) List(ctx context.Context, p identity.Principal, assignment string) ([]credentials.Token, error) {
	userID, externalID := principalColumns(p)
	rows, err := s.pool.Query(ctx, `SELECT `+tokenColumns+` FROM api_credentials WHERE issuer_kind=$1 AND issuer_user_id IS NOT DISTINCT FROM $2 AND issuer_external_id IS NOT DISTINCT FROM $3 AND ($4='' OR assignment_id=$4) AND ($1!='team' OR campaign_id=$5) AND ($6='' OR (campaign_id=$6 AND team_id=$7)) ORDER BY created_at DESC`, p.Kind, userID, externalID, assignment, p.CampaignID, p.ScopeCampaignID, p.ScopeTeamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []credentials.Token{}
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
func (s *SecurityStore) Revoke(ctx context.Context, p identity.Principal, id string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// Credential scope and subject are immutable. Read them without taking the
	// credential lock, then lock the administrator before UPDATE, as management does.
	var kind, campaignID string
	if err = tx.QueryRow(ctx, `SELECT subject_kind,campaign_id FROM api_credentials WHERE id=$1`, id).Scan(&kind, &campaignID); err != nil {
		return securityErr(err)
	}
	if kind == "service" {
		role, roleErr := serviceManagerRole(ctx, tx, p)
		if roleErr != nil {
			return roleErr
		}
		if campaignID == "" && role != "super_admin" {
			return identity.ErrForbidden
		}
	}

	userID, externalID := principalColumns(p)
	tag, err := tx.Exec(ctx, `UPDATE api_credentials SET revoked_at=COALESCE(revoked_at,now()) WHERE id=$1 AND issuer_kind=$2 AND issuer_user_id IS NOT DISTINCT FROM $3 AND issuer_external_id IS NOT DISTINCT FROM $4 AND ($2!='team' OR campaign_id=$5) AND ($6='' OR (campaign_id=$6 AND team_id=$7))`, id, p.Kind, userID, externalID, p.CampaignID, p.ScopeCampaignID, p.ScopeTeamID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return identity.ErrForbidden
	}
	// Revoking a 选手端操作凭据 also revokes the assignment credentials it
	// delegated, so an already-downloaded access package cannot keep submitting
	// flags after the portal credential is revoked.
	if _, err = tx.Exec(ctx, `UPDATE api_credentials SET revoked_at=COALESCE(revoked_at,now()) WHERE parent_credential_id=$1 AND revoked_at IS NULL`, id); err != nil {
		return err
	}
	// The cached package still embeds the plaintext credential. Invalidate it in
	// the same transaction so re-downloading the package mints a fresh token
	// instead of returning a revoked one from encrypted storage.
	if _, err = tx.Exec(ctx, `DELETE FROM provisioned_packages
 WHERE assignment_id IN (
   SELECT assignment_id FROM api_credentials
   WHERE (id=$1 OR parent_credential_id=$1) AND assignment_id <> ''
 )`, id); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO security_events(subject_kind,subject_user_id,subject_external_id,credential_id,action) VALUES($1,$2,$3,$4,'credential.revoke')`, p.Kind, userID, externalID, id)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ApprovedAdmin resolves an operator-supplied reference (user id or e-mail) to
// an approved administrator. Only an approved administrator can issue a
// service credential, and the credential stops authenticating when that
// administrator is no longer approved.
func (s *SecurityStore) ApprovedAdmin(ctx context.Context, ref string) (identity.Principal, error) {
	if ref == "" {
		return identity.Principal{}, identity.ErrForbidden
	}
	rows, err := s.pool.Query(ctx, `SELECT id::text, role FROM users WHERE status='approved' AND role IN ('admin','super_admin') AND (id::text=$1 OR lower(email)=lower($1)) LIMIT 2`, ref)
	if err != nil {
		return identity.Principal{}, err
	}
	defer rows.Close()
	var found []identity.Principal
	for rows.Next() {
		p := identity.Principal{Kind: identity.User}
		if err := rows.Scan(&p.SubjectID, &p.Role); err != nil {
			return identity.Principal{}, err
		}
		found = append(found, p)
	}
	if err := rows.Err(); err != nil {
		return identity.Principal{}, err
	}
	if len(found) != 1 {
		return identity.Principal{}, identity.ErrForbidden
	}
	return found[0], nil
}
