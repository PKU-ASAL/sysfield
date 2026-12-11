package reconcile

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

// WithApplyTTL preserves the provider budget on first admission. Replays use
// the deadline already stored in the immutable operation.
func (l *Loop) WithApplyTTL(ttl time.Duration) *Loop { l.applyTTL = ttl; return l }

// WithApplyOperations derives secret inputs from trusted state on submission.
func (l *Loop) WithApplyOperations(store ApplyOperationStore, runtime ApplyRuntime) *Loop {
	l.applyStore = store
	l.applyExecutor = NewApplyOperationExecutor(store, runtime, l.reconstructApplyInputs).WithPlacement(l.placer)
	return l
}

// WithPlacement records each topology's execution host before its apply is
// first sent. Order relative to WithApplyOperations does not matter.
func (l *Loop) WithPlacement(placer Placer) *Loop {
	l.placer = placer
	if l.applyExecutor != nil {
		l.applyExecutor.WithPlacement(placer)
	}
	return l
}
func (l *Loop) reconstructApplyInputs(ctx context.Context, op RuntimeOperation) (map[string]string, error) {
	record, ok, err := l.store.LoadCandidate(ctx, op.AssignmentID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("apply assignment unavailable")
	}
	a := record.Assignment
	name, err := a.TopologyForGeneration(op.Generation)
	if err != nil {
		return nil, err
	}
	if name != op.Topology || a.RuntimeRevision != op.Revision {
		return nil, errors.New("apply immutable identity mismatch")
	}
	index, err := l.store.ReadSubnet(ctx, a.ID, op.Generation)
	if err != nil {
		return nil, err
	}
	record.Assignment.Generation = op.Generation
	return l.applyInputs(ctx, record, index)
}
func (l *Loop) stepRuntime(ctx context.Context, op RuntimeOperation) error {
	if op.Intent == RuntimeIntentApply {
		if l.applyExecutor == nil {
			return ErrApplyAdmissionUnconfirmed
		}
		return l.applyExecutor.Step(ctx, op.ID)
	}
	return l.runtimeExecutor.Step(ctx, op.ID)
}
func (l *Loop) createDurable(ctx context.Context, exec *executor, r AssignmentRecord, name string) error {
	if l.applyStore == nil || l.applyExecutor == nil {
		return ErrApplyAdmissionUnconfirmed
	}
	key := RuntimeOperationKey(r.Assignment.ID, r.Assignment.Generation, RuntimeIntentApply, r.Assignment.IntentRevision)
	existing, err := l.applyStore.FindByOperationKey(ctx, key)
	if err != nil {
		return err
	}
	if existing != nil {
		if existing.Topology != name || existing.Revision != r.Assignment.RuntimeRevision {
			return ErrRuntimeOperationConflict
		}
		if existing.Status == RuntimeStatusSucceeded {
			return errors.New("completed apply topology is not observable; explicit recovery required")
		}
		return l.applyExecutor.Step(ctx, existing.ID)
	}
	index, err := l.store.ReserveSubnet(ctx, r.Assignment.ID, r.Assignment.Generation)
	if err != nil {
		if errors.Is(err, ErrSubnetExhausted) {
			return exec.commitFailed(ctx, r, campaign.Action{Kind: campaign.ActionCommitFailed, FailureClass: campaign.FailureSubnetExhausted, FailureMessage: "subnet allocation capacity exhausted"}, nil)
		}
		return err
	}
	inputs, err := l.applyInputs(ctx, r, index)
	if err != nil {
		return err
	}
	deadline := r.Assignment.ReadyDeadlineAt
	if l.applyTTL > 0 {
		providerDeadline := l.clock.Now().Add(l.applyTTL)
		if providerDeadline.Before(deadline) {
			deadline = providerDeadline
		}
	}
	op, err := l.applyStore.EnsureApply(ctx, r.Assignment.ID, r.Assignment.Generation, name, r.Assignment.IntentRevision, r.Assignment.RuntimeRevision, ApplyInputDigest(inputs), deadline)
	if err != nil {
		return err
	}
	if op.Status == RuntimeStatusSucceeded {
		// A completed keyed apply cannot be replayed to recreate an absent topology.
		// Wait for authoritative observation or explicit reset instead of inventing
		// a new intent from a possibly transient missing-topology response.
		return errors.New("completed apply topology is not observable; explicit recovery required")
	}
	return l.applyExecutor.Step(ctx, op.ID)
}
func (l *Loop) advanceRebuild(ctx context.Context, exec *executor, r AssignmentRecord) (string, error) {
	next := r.Assignment.Generation + 1
	ok, err := l.store.CommitRebuild(ctx, r.Assignment.ID, r.Version, next, NewRebuildEvent(r.Assignment.ID, l.clock.Now(), next))
	if err != nil {
		if errors.Is(err, ErrSubnetExhausted) {
			return "", exec.commitFailed(ctx, r, campaign.Action{Kind: campaign.ActionCommitFailed, FailureClass: campaign.FailureSubnetExhausted, FailureMessage: "subnet allocation capacity exhausted"}, nil)
		}
		return "", err
	}
	if !ok {
		return "", nil
	}
	return r.Assignment.TopologyForGeneration(next)
}

// CommitRebuild atomically journals old-generation cleanup with the new business intent.
// No external teardown is permitted before the generation CAS wins.
func (l *Loop) rebuildDurable(ctx context.Context, exec *executor, r AssignmentRecord, name string) (string, error) {
	return l.advanceRebuild(ctx, exec, r)
}

// applyWillNotRun reports an apply whose outcome is settled against it: the
// worker reported the run failed, or refused the request as a conflicting
// payload. Either way the apply keeps its topology until a newer intent hands
// it to cleanup, and the environment is decided as failed.
func applyWillNotRun(op RuntimeOperation) bool {
	return op.Intent == RuntimeIntentApply && (op.Status == RuntimeStatusApplyFailed || op.Status == RuntimeStatusBlocked)
}

// recoverPriorOperations also scans retained generations. Reset and archive
// cannot make an unknown external operation disappear by changing generation.
func (l *Loop) recoverPriorOperations(ctx context.Context, exec *executor, r AssignmentRecord) (bool, string, error) {
	stranded, err := l.strandedGenerations(ctx, r.Assignment.ID)
	if err != nil {
		return true, "", err
	}
	for generation := 0; generation <= r.Assignment.Generation; generation++ {
		name, err := r.Assignment.TopologyForGeneration(generation)
		if err != nil {
			return true, "", err
		}
		op, err := l.runtimeStore.FindUnfinished(ctx, name)
		if err != nil {
			return true, name, err
		}
		if op == nil {
			continue
		}
		if stranded[generation] && generation < r.Assignment.Generation && op.Intent != RuntimeIntentApply && op.Intent != RuntimeIntentRebuild {
			// An administrator has acknowledged that this older generation is stranded on a worker that cannot be
			// reached. Its release is still tried, with the journal's own backoff, because the worker may come
			// back and the evidence is what resolves the residue; but it no longer holds up the current generation.
			// The current generation is never excused: a release of it still blocks everything behind it.
			if err := l.releaseStranded(ctx, *op); err != nil {
				log.Printf("reconcile: stranded generation %d of %s is not released yet: %v", generation, r.Assignment.ID, err)
			}
			continue
		}
		if op.Intent != RuntimeIntentApply && op.Intent != RuntimeIntentRebuild {
			resolved, err := l.resolveAbsentRelease(ctx, *op)
			if err != nil {
				return true, name, err
			}
			if resolved {
				continue
			}
		}
		suspendingCurrent := generation == r.Assignment.Generation && r.SuspendPending
		if suspendingCurrent {
			cleanup, err := l.abandonUnadmittedApply(ctx, *op, RuntimeIntentSuspend, r.Assignment.SuspendRevision)
			if err != nil || cleanup != nil {
				// Let the next round verify absence for the new suspension
				// before completing it, without submitting a Destroy.
				return true, name, err
			}
		}
		if applyWillNotRun(*op) {
			if l.applyStore == nil {
				return true, name, ErrApplyAdmissionUnconfirmed
			}
			intent := RuntimeIntentRebuild
			revision := r.Assignment.IntentRevision
			// A retained generation belongs to rebuild cleanup even if the
			// replacement was subsequently suspended. Its topology cannot use
			// the current generation's suspension identity. Archive is handled
			// before this recovery path by processRecord.
			if suspendingCurrent {
				intent = RuntimeIntentSuspend
				revision = r.Assignment.SuspendRevision
			}
			if generation < r.Assignment.Generation || r.SuspendPending {
				cleanup, err := l.applyStore.HandoffFailedApply(ctx, *op, intent, revision)
				if err != nil {
					return true, name, err
				}
				if suspendingCurrent && op.LastError == "apply_not_admitted" {
					// Resume a handoff interrupted after the absence check
					// blocked the Apply, but before the suspension was recorded.
					return true, name, nil
				}
				return true, name, l.stepRuntime(ctx, cleanup)
			}
			if r.Assignment.Outcome != nil {
				return true, name, nil
			}
			observed, err := l.observer.Observe(ctx, name)
			if err != nil {
				return true, name, err
			}
			if observed != nil && observed.AssertionFailed() {
				action := campaign.Action{Kind: campaign.ActionCommitFailed, FailureClass: campaign.FailureAssertionFailed, FailureMessage: observed.AssertionMessage()}
				return true, name, exec.commitFailed(ctx, r, action, observed)
			}
			action := campaign.Decide(campaign.DecisionInput{Assignment: r.Assignment, CampaignState: r.CampaignState, Observed: &campaign.TopologyStatus{Phase: campaign.PhaseFailed}, RebuildBudget: r.RebuildBudget, Now: l.clock.Now()})
			if action.Kind == campaign.ActionRebuild {
				next, err := l.advanceRebuild(ctx, exec, r)
				return true, next, err
			}
			if action.Kind == campaign.ActionCommitFailed {
				return true, name, exec.commitFailed(ctx, r, action, nil)
			}
			return true, name, fmt.Errorf("verified failed apply requires a new lifecycle intent")
		}
		return true, name, l.stepRuntime(ctx, *op)
	}
	return false, "", nil
}

// strandedGenerations asks the journal which generations of the assignment an administrator has acknowledged as
// stranded. A journal that does not keep that record has none.
func (l *Loop) strandedGenerations(ctx context.Context, assignment string) (map[int]bool, error) {
	source, ok := l.runtimeStore.(interface {
		ResidueGenerations(context.Context, string) (map[int]bool, error)
	})
	if !ok {
		return nil, nil
	}
	return source.ResidueGenerations(ctx, assignment)
}

// releaseStranded tries the release of a stranded generation once: by catalog absence first, as for any release,
// then by the executor. Its outcome only ever comes from the worker's own evidence.
func (l *Loop) releaseStranded(ctx context.Context, op RuntimeOperation) error {
	resolved, err := l.resolveAbsentRelease(ctx, op)
	if err != nil || resolved {
		return err
	}
	return l.stepRuntime(ctx, op)
}

func (l *Loop) suspendDurable(ctx context.Context, r AssignmentRecord, name string) error {
	if l.runtimeStore == nil || l.runtimeExecutor == nil {
		return errors.New("durable suspend not configured")
	}
	revision := r.Assignment.SuspendRevision
	if revision < 1 {
		revision = r.Assignment.IntentRevision
	}
	// Journal the suspension before any external observation or request. A
	// rapid A→B→A switch can leave a suspension pending for an assignment whose
	// environment was never created. Explicit catalog absence can settle the
	// intent without a recorded run through CAS. Provider errors leave the
	// intent journaled for the next round.
	op, err := l.runtimeStore.Ensure(ctx, r.Assignment.ID, r.Assignment.Generation, RuntimeIntentSuspend, name, revision)
	if err != nil {
		return err
	}
	if op.Status != RuntimeStatusSucceeded {
		resolved, err := l.resolveAbsentRelease(ctx, op)
		if err != nil {
			return err
		}
		if !resolved {
			if err = l.stepRuntime(ctx, op); err != nil {
				return err
			}
		}
	}
	latest, err := l.runtimeStore.Load(ctx, op.ID)
	if err != nil {
		return err
	}
	if latest.Status == RuntimeStatusSucceeded && r.SuspendPending {
		_, err = l.store.CompleteSuspend(ctx, r.Assignment.ID, r.Version)
	}
	return err
}
