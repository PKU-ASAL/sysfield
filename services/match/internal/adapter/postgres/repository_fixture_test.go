package postgres_test

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

type readFixture struct {
	*postgres.AssignmentRepository
	*postgres.CampaignRepository
	*postgres.IdentityRepository
}

func newReadFixture(pool *pgxpool.Pool) *readFixture {
	return &readFixture{postgres.NewAssignmentRepository(pool), postgres.NewCampaignRepository(pool), postgres.NewIdentityRepository(pool)}
}
