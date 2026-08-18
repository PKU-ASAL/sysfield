package river

import (
	"context"
	"errors"
	"time"

	"github.com/riverqueue/river"
)

// PrepareCompetitionArgs is deliberately an identity-only durable message.
// Workers reload the frozen Competition and Preparation item from PostgreSQL.
type PrepareCompetitionArgs struct {
	CompetitionID string `json:"competition_id" river:"unique"`
	PreparationID string `json:"preparation_id" river:"unique"`
	ItemID        string `json:"item_id" river:"unique"`
}

func (PrepareCompetitionArgs) Kind() string { return "prepare_competition_item" }
func (PrepareCompetitionArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 25, UniqueOpts: river.UniqueOpts{ByArgs: true}}
}

type ReplaceCompetitionArgs struct {
	CompetitionID string `json:"competition_id" river:"unique"`
	PreparationID string `json:"preparation_id" river:"unique"`
	ItemID        string `json:"item_id" river:"unique"`
	Attempt       int    `json:"attempt" river:"unique"`
}

func (ReplaceCompetitionArgs) Kind() string { return "replace_competition_item" }
func (ReplaceCompetitionArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 25, UniqueOpts: river.UniqueOpts{ByArgs: true}}
}

type CompetitionItemWorker struct {
	river.WorkerDefaults[PrepareCompetitionArgs]
	handle func(context.Context, PrepareCompetitionArgs) error
}

func NewCompetitionItemWorker(handle func(context.Context, PrepareCompetitionArgs) error) *CompetitionItemWorker {
	return &CompetitionItemWorker{handle: handle}
}

func (w *CompetitionItemWorker) Work(ctx context.Context, job *river.Job[PrepareCompetitionArgs]) error {
	if w.handle == nil {
		return errors.New("competition item worker handler is required")
	}
	return w.handle(ctx, job.Args)
}

func (w *CompetitionItemWorker) NextRetry(job *river.Job[PrepareCompetitionArgs]) time.Time {
	return time.Now().Add(time.Second * time.Duration(1<<min(job.Attempt-1, 6)))
}
