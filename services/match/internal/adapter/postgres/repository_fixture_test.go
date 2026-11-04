package postgres_test

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
)

type readFixture struct {
	*postgres.AssignmentRepository
	*postgres.CampaignRepository
	*postgres.IdentityRepository
}

func newReadFixture(pool *pgxpool.Pool) *readFixture {
	return &readFixture{postgres.NewAssignmentRepository(pool), postgres.NewCampaignRepository(pool), postgres.NewIdentityRepository(pool)}
}
