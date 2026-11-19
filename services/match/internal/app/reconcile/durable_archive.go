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
		if old != nil {
			cleanup, err := l.abandonUnadmittedApply(ctx, *old, r.Assignment.IntentRevision)
			if err != nil {
				return err
			}
			if cleanup != nil {
				// The apply was never admitted and the catalog says the
				// topology is absent. Settle the archive intent without a
				// Destroy; stepping it would ask a provider to tear down a
				// workspace-only record and can dead-end in state_conflict.
				resolved, err := l.resolveAbsentRelease(ctx, *cleanup)
				if err != nil {
					return err
				}
				if resolved {
					continue
				}
				return l.stepRuntime(ctx, *cleanup)
			}
			if applyWillNotRun(*old) {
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
		// Journal the release intent before any external observation or
		// request, so a provider outage cannot lose the intent. Explicit catalog
		// absence can settle an intent without a recorded run through CAS; an
		// ordinary missing-topology observation cannot authorize this path.
		op, err := l.runtimeStore.Ensure(ctx, r.Assignment.ID, generation, RuntimeIntentArchive, name, r.Assignment.IntentRevision)
		if err != nil {
			return err
		}
		if op.Status != RuntimeStatusSucceeded {
			resolved, err := l.resolveAbsentRelease(ctx, op)
			if err != nil {
				// The intent stays journaled and is retried once the runtime is
				// reachable again.
				return err
			}
			if resolved {
				continue
			}
			return l.stepRuntime(ctx, op)
		}
	}
	absent, err := l.releaseReliedOnAbsence(ctx, r)
	if err != nil {
		return err
	}
	if r.Assignment.Outcome == nil {
		return exec.commitFailed(ctx, r, campaign.Action{Kind: campaign.ActionCommitFailed, FailureClass: campaign.FailureAbandoned, FailureMessage: r.Assignment.AbandonmentMessage()}, nil)
	}
	return exec.commitDestroyed(ctx, r, absent)
}

// abandonUnadmittedApply closes an apply that no worker ever admitted when the
// worker's trusted catalog proves the topology does not exist. Without this,
// archive would keep resubmitting an Apply that can never produce a Run. A
// recorded external reference always stays on the run-confirmation path; a
// lone 404 or missing reference is not absence evidence.
func (l *Loop) abandonUnadmittedApply(ctx context.Context, op RuntimeOperation, revision int64) (*RuntimeOperation, error) {
	if op.Intent != RuntimeIntentApply || op.Status != RuntimeStatusPending || op.ExternalRef != "" {
		return nil, nil
	}
	absent, err := l.observeReleaseAbsence(ctx, op.Topology)
	if err != nil {
		return nil, err
	}
	if !absent {
		return nil, nil
	}
	if l.applyStore == nil || l.runtimeStore == nil {
		return nil, ErrApplyAdmissionUnconfirmed
	}
	if err := l.runtimeStore.Transition(ctx, op, RuntimeStatusBlocked, "", "apply_not_admitted", ""); err != nil {
		return nil, err
	}
	updated, err := l.runtimeStore.Load(ctx, op.ID)
	if err != nil {
		return nil, err
	}
	cleanup, err := l.applyStore.HandoffFailedApply(ctx, updated, RuntimeIntentArchive, revision)
	if err != nil {
		return nil, err
	}
	return &cleanup, nil
}
