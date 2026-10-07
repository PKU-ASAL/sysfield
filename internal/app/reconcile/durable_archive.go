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
			if old.Intent == RuntimeIntentApply && old.Status == RuntimeStatusApplyFailed {
				if l.applyStore == nil {
					return ErrApplyAdmissionUnconfirmed
				}
				cleanup, err := l.applyStore.HandoffFailedApply(ctx, *old, RuntimeIntentArchive, r.Assignment.IntentRevision)
				if err != nil {
					return err
				}
				return l.stepRuntime(ctx, cleanup)
			}
			return l.stepRuntime(ctx, *old)
		}
		op, err := l.runtimeStore.Ensure(ctx, r.Assignment.ID, generation, RuntimeIntentArchive, name, r.Assignment.IntentRevision)
		if err != nil {
			return err
		}
		if op.Status != RuntimeStatusSucceeded {
			return l.stepRuntime(ctx, op)
		}
	}
	return exec.commitDestroyed(ctx, r)
}
