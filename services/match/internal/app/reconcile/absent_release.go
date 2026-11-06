package reconcile

import (
	"context"
	"fmt"
)

// resolveAbsentRelease closes a failed archive/suspend/destroy operation that
// never admitted a provider run, once sysbox reports the topology absent. No
// provider effect could have been admitted through an operation with an empty
// external reference, and the authoritative catalog says there is nothing left
// to release. A failed operation that did admit a run may have produced
// effects and is deliberately left for an operator.
func (l *Loop) resolveAbsentRelease(ctx context.Context, op RuntimeOperation) (bool, error) {
	if l.observer == nil || op.ExternalRef != "" {
		return false, nil
	}
	switch op.Status {
	case RuntimeStatusPending, RuntimeStatusFailed:
	default:
		// submitted/running carries a provider run that may have produced
		// effects; succeeded/handed_off/blocked are not release intents to close.
		return false, nil
	}
	switch op.Intent {
	case RuntimeIntentArchive, RuntimeIntentSuspend, RuntimeIntentDestroy:
	default:
		return false, nil
	}
	observed, err := l.observer.Observe(ctx, op.Topology)
	if err != nil {
		return false, fmt.Errorf("observe: %w", err)
	}
	if observed != nil {
		return false, nil
	}
	if err := l.runtimeStore.ResolveAbsentRelease(ctx, op); err != nil {
		return false, err
	}
	return true, nil
}

// releaseReliedOnAbsence reports whether terminal cleanup needed an
// authoritative absence instead of a provider-confirmed release. A generation
// counts as provider-confirmed only when its newest operation succeeded with a
// real external reference; everything else must be explained by a current
// observation of absence.
func (l *Loop) releaseReliedOnAbsence(ctx context.Context, r AssignmentRecord) (bool, error) {
	if l.observer == nil {
		return false, nil
	}
	for generation := 0; generation <= r.Assignment.Generation; generation++ {
		name, err := r.Assignment.TopologyForGeneration(generation)
		if err != nil {
			return false, err
		}
		latest, err := l.runtimeStore.FindLatest(ctx, name)
		if err != nil {
			return false, err
		}
		if latest != nil && latest.Status == RuntimeStatusSucceeded && latest.ExternalRef != "" {
			continue
		}
		observed, err := l.observer.Observe(ctx, name)
		if err != nil {
			return false, fmt.Errorf("observe: %w", err)
		}
		if observed != nil {
			// The topology still exists; cleanup is not terminal and the caller
			// must keep stepping its operation. Do not claim any evidence yet.
			return false, nil
		}
		return true, nil
	}
	return false, nil
}
