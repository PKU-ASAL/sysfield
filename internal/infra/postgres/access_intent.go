package postgres

import (
	"context"
	"encoding/json"

	"github.com/pku-asal/cyberfield/internal/domain/access"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

func (s *Store) PutAccessIntent(ctx context.Context, job access.AccessJob) error {
	i := job.Intent()
	_, err := s.pool.Exec(ctx, `INSERT INTO job_intents(job_key,job_type,payload,created_at) VALUES($1,$2,$3,now()) ON CONFLICT (job_key) DO NOTHING`, i.Key, i.Type, i.Payload)
	return err
}
func (s *Store) PutAccessRevokeIntent(ctx context.Context, leaseID string) error {
	if leaseID == "" {
		return sandbox.ErrConflict
	}
	p, _ := json.Marshal(access.AccessJob{LeaseID: leaseID})
	_, err := s.pool.Exec(ctx, `INSERT INTO job_intents(job_key,job_type,payload,created_at) VALUES($1,'access_revoke',$2,now())
		ON CONFLICT (job_key) DO UPDATE SET payload=EXCLUDED.payload,created_at=EXCLUDED.created_at,claimed_until=NULL,claim_token=NULL,dispatched_at=NULL,failed_at=NULL,error=NULL`, `access_revoke:`+leaseID, p)
	return err
}

var _ access.AccessIntentWriter = (*Store)(nil)
