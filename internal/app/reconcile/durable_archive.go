package reconcile

import (
	"context"
	"errors"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// No automatic apply is allowed in the experimental resource path until its
// admission ambiguity is durable and the runtime protocol can reconcile it.
var ErrApplyAdmissionUnconfirmed = errors.New("apply admission safety is unconfirmed; operator/protocol recovery required")

func (l *Loop) archiveDurable(ctx context.Context, exec *executor, r AssignmentRecord) error {
	if r.CleanupComplete {
		return nil
	}
	if l.accessReleaser != nil {
		if err := l.accessReleaser.RevokeAccess(ctx, r.Assignment.ID); err != nil {
			return err
		}
	}
	for generation := 0; generation <= r.Assignment.Generation; generation++ {
		name, err := campaign.DeriveTopologyName(r.Assignment.CampaignID, r.Assignment.TeamID, r.Assignment.ScenarioRevisionID, generation)
		if err != nil {
			return err
		}
		old, err := l.runtimeStore.FindUnfinished(ctx, name)
		if err != nil {
			return err
		}
		if old != nil {
			return l.runtimeExecutor.Step(ctx, old.ID)
		}
		op, err := l.runtimeStore.Ensure(ctx, r.Assignment.ID, generation, RuntimeIntentArchive, name, r.Assignment.IntentRevision)
		if err != nil {
			return err
		}
		if op.Status != RuntimeStatusSucceeded {
			return l.runtimeExecutor.Step(ctx, op.ID)
		}
	}
	return exec.commitDestroyed(ctx, r)
}
