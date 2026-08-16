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

func (i *RiverInserter) InsertInitialize(ctx context.Context, args InitializeArgs) error {
	_, err := i.client.Insert(ctx, args, nil)
	return err
}

func (i *RiverInserter) InsertVerify(ctx context.Context, args VerifyArgs) error {
	_, err := i.client.Insert(ctx, args, nil)
	return err
}

func (i *RiverInserter) InsertDestroy(ctx context.Context, args DestroyArgs) error {
	_, err := i.client.Insert(ctx, args, nil)
	return err
}
func (i *RiverInserter) InsertAccessApply(ctx context.Context, args AccessApplyArgs) error {
	_, err := i.client.Insert(ctx, args, nil)
	return err
}
func (i *RiverInserter) InsertAccessRevoke(ctx context.Context, args AccessRevokeArgs) error {
	_, err := i.client.Insert(ctx, args, nil)
	return err
}
