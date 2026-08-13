package jobs

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
)

type RiverInserter struct {
	client *river.Client[pgx.Tx]
}

func NewRiverInserter(client *river.Client[pgx.Tx]) *RiverInserter {
	return &RiverInserter{client: client}
}

func (i *RiverInserter) InsertProvision(ctx context.Context, args ProvisionArgs) error {
	_, err := i.client.Insert(ctx, args, nil)
	return err
}
