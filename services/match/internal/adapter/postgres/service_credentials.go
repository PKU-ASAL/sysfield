package postgres

import (
	"context"
	"encoding/json"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/jackc/pgx/v5"
	"strings"
)

// Lock the current administrator before locking a target credential. Never
// promote a cached session role or remove the personal API's issuer predicate.
func serviceManagerRole(ctx context.Context, tx pgx.Tx, p identity.Principal) (string, error) {
	if !p.IsAdmin() || p.TokenID != "" {
		return "", identity.ErrForbidden
	}
	var role, status string
	if err := tx.QueryRow(ctx, `SELECT role,status FROM users WHERE id=$1 FOR SHARE`, p.SubjectID).Scan(&role, &status); err != nil {
		return "", securityErr(err)
	}
	if status != "approved" || (role != "admin" && role != "super_admin") {
		return "", identity.ErrForbidden
	}
	return role, nil
}
func (s *SecurityStore) ListManagedServices(ctx context.Context, p identity.Principal, f credentials.ServiceFilter) (credentials.ServicePage, error) {
	out := credentials.ServicePage{Credentials: []credentials.ManagedService{}}
	if f.Limit < 1 || f.Limit > 100 || len(f.After) > 128 {
		return out, credentials.ErrInvalidRequest
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	role, err := serviceManagerRole(ctx, tx, p)
	if err != nil {
		return out, err
	}
	if role != "super_admin" && f.CampaignID == "" {
		return out, identity.ErrForbidden
	}
	rows, err := tx.Query(ctx, `SELECT k.id,k.name,k.subject_external_id,k.campaign_id,COALESCE(k.issuer_user_id::text,''),k.scopes,k.created_at,k.expires_at,k.revoked_at,
 CASE WHEN k.revoked_at IS NOT NULL THEN 'revoked' WHEN k.expires_at<=now() THEN 'expired'
 WHEN u.id IS NULL OR u.status<>'approved' OR u.role NOT IN ('admin','super_admin') THEN 'issuer_disabled' ELSE 'active' END
 FROM api_credentials k LEFT JOIN users u ON u.id=k.issuer_user_id
 WHERE k.subject_kind='service' AND ($1='' OR k.campaign_id=$1) AND k.id>$2 ORDER BY k.id LIMIT $3`, f.CampaignID, f.After, f.Limit+1)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var c credentials.ManagedService
		if err = rows.Scan(&c.ID, &c.Name, &c.SubjectID, &c.CampaignID, &c.IssuerID, &c.Scopes, &c.CreatedAt, &c.ExpiresAt, &c.RevokedAt, &c.Status); err != nil {
			rows.Close()
			return out, err
		}
		out.Credentials = append(out.Credentials, c)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return out, err
	}
	if len(out.Credentials) > f.Limit {
		out.Credentials = out.Credentials[:f.Limit]
		out.Next = out.Credentials[f.Limit-1].ID
	}
	return out, tx.Commit(ctx)
}
func (s *SecurityStore) RevokeManagedService(ctx context.Context, p identity.Principal, id, reason string) error {
	if id == "" || strings.TrimSpace(reason) == "" || len(reason) > 500 {
		return credentials.ErrInvalidRequest
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	role, err := serviceManagerRole(ctx, tx, p)
	if err != nil {
		return err
	}
	var campaignID string
	var revoked bool
	if err = tx.QueryRow(ctx, `SELECT campaign_id,revoked_at IS NOT NULL FROM api_credentials WHERE id=$1 AND subject_kind='service' FOR UPDATE`, id).Scan(&campaignID, &revoked); err != nil {
		return securityErr(err)
	}
	if campaignID == "" && role != "super_admin" {
		return identity.ErrForbidden
	}
	if revoked {
		return tx.Commit(ctx)
	}
	if _, err = tx.Exec(ctx, `UPDATE api_credentials SET revoked_at=now() WHERE id=$1`, id); err != nil {
		return err
	}
	// security_events metadata carries the operator's reason, not any credential.
	meta, err := json.Marshal(map[string]string{"reason": reason, "campaign_id": campaignID})
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO security_events(subject_kind,subject_user_id,credential_id,action,metadata) VALUES('user',$1,$2,'credential.service.revoke',$3)`, p.SubjectID, id, meta); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
