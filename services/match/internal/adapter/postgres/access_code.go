package postgres

import (
	"context"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/accesscode"
)

func (r *CampaignRepository) ReadAccessCode(ctx context.Context, id string) (accesscode.Code, error) {
	var code accesscode.Code
	err := r.pool.QueryRow(ctx, `SELECT COALESCE(access_code_hash,''),COALESCE(access_code_encrypted,'') FROM campaigns WHERE id=$1`, id).Scan(&code.Hash, &code.Encrypted)
	return code, authErr(err)
}

// Concurrent generation returns the first saved code; only explicit reset replaces it.
func (r *CampaignRepository) SaveAccessCode(ctx context.Context, id, hash, encrypted string, reset bool) (accesscode.Code, error) {
	var code accesscode.Code
	err := r.pool.QueryRow(ctx, `UPDATE campaigns SET access_code_hash=CASE WHEN $4 OR access_code_hash IS NULL THEN $2 ELSE access_code_hash END, access_code_encrypted=CASE WHEN $4 OR access_code_hash IS NULL THEN $3 ELSE access_code_encrypted END WHERE id=$1 RETURNING COALESCE(access_code_hash,''),COALESCE(access_code_encrypted,'')`, id, hash, encrypted, reset).Scan(&code.Hash, &code.Encrypted)
	return code, authErr(err)
}
