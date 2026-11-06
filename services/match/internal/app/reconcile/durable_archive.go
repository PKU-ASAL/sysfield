package reconcile

import (
	"context"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

// ErrApplyAdmissionUnconfirmed refuses mutation without durable admission evidence.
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
		name, err := r.Assignment.TopologyForGeneration(generation)
		if err != nil {
			return err
		}
		old, err := l.runtimeStore.FindUnfinished(ctx, name)
		if err != nil {
			return err
		}
		if old != nil {
			resolved, err := l.resolveAbsentRelease(ctx, *old)
			if err != nil {
				return err
			}
			if resolved {
				old = nil
			}
		}
		if old == nil && l.observer != nil {
			// Sysbox's catalog is the authoritative inventory: it enumerates
			// workspace pointers, committed lifecycles, in-flight runs and
			// placements. A nil status therefore proves there is nothing to
			// release for this generation. Submitting a destroy anyway only asks
			// sysbox to certify the absence it just reported, and sysbox cannot
			// issue a cleanup receipt for a lifecycle that never committed state.
			status, err := l.observer.Observe(ctx, name)
			if err != nil {
				return err
			}
			if status == nil {
				continue
			}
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
	if r.Assignment.Outcome == nil {
		return exec.commitFailed(ctx, r, campaign.Action{Kind: campaign.ActionCommitFailed, FailureClass: campaign.FailureAbandoned, FailureMessage: r.Assignment.AbandonmentMessage()}, nil)
	}
	absent, err := l.releaseReliedOnAbsence(ctx, r)
	if err != nil {
		return err
	}
	return exec.commitDestroyed(ctx, r, absent)
}
