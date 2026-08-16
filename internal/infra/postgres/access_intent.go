package postgres

import (
	"context"
	"github.com/pku-asal/cyberfield/internal/core"
)

func (s *Store) PutAccessIntent(ctx context.Context, job core.AccessJob) error {
	i := job.Intent()
	_, err := s.pool.Exec(ctx, `INSERT INTO job_intents(job_key,job_type,payload,created_at) VALUES($1,$2,$3,now()) ON CONFLICT (job_key) DO NOTHING`, i.Key, i.Type, i.Payload)
	return err
}

var _ core.AccessIntentWriter = (*Store)(nil)
