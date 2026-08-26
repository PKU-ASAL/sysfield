package river

import (
	"context"

	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

type insertClient interface {
	Insert(context.Context, river.JobArgs, *river.InsertOpts) (*rivertype.JobInsertResult, error)
}

type RiverInserter struct {
	client insertClient
}

func NewRiverInserter(client insertClient) *RiverInserter {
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

func (i *RiverInserter) EnqueuePreparationItem(ctx context.Context, competitionID, preparationID, itemID string, attempt int, lane competition.PreparationLane) error {
	_, err := i.client.Insert(ctx, PrepareCompetitionArgs{CompetitionID: competitionID, PreparationID: preparationID, ItemID: itemID, Attempt: attempt, Lane: lane}, nil)
	return err
}

func (i *RiverInserter) EnqueuePreparationReplacement(ctx context.Context, competitionID, preparationID, itemID string, attempt int) error {
	_, err := i.client.Insert(ctx, ReplaceCompetitionArgs{CompetitionID: competitionID, PreparationID: preparationID, ItemID: itemID, Attempt: attempt}, nil)
	return err
}

func (i *RiverInserter) EnqueuePreparationAbort(ctx context.Context, competitionID, preparationID, operationID string, operationVersion int64) error {
	_, err := i.client.Insert(ctx, AbortCompetitionArgs{CompetitionID: competitionID, PreparationID: preparationID, OperationID: operationID, OperationVersion: operationVersion}, nil)
	return err
}
