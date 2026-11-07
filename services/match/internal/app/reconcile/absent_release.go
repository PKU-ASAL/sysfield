package reconcile

import (
	"context"
	"errors"
	"fmt"
)

var ErrReleaseEvidenceUnconfirmed = errors.New("release evidence is unconfirmed")

// An empty reference means no receipt was recorded, not that submission never
// happened. Only explicit catalog evidence may settle such a release intent;
// an operation with a recorded run remains on the run-confirmation path.
func (l *Loop) resolveAbsentRelease(ctx context.Context, op RuntimeOperation) (bool, error) {
	if op.ExternalRef != "" {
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
	absent, err := l.observeReleaseAbsence(ctx, op.Topology)
	if err != nil {
		return false, err
	}
	if !absent {
		return false, nil
	}
	if err := l.runtimeStore.ResolveAbsentRelease(ctx, op); err != nil {
		return false, err
	}
	return true, nil
}

func (l *Loop) observeReleaseAbsence(ctx context.Context, topology string) (bool, error) {
	observer, ok := l.observer.(ReleaseAbsenceObserver)
	if !ok {
		return false, fmt.Errorf("%w: explicit catalog observer unavailable", ErrReleaseEvidenceUnconfirmed)
	}
	absent, err := observer.ObserveReleaseAbsence(ctx, topology)
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrReleaseEvidenceUnconfirmed, err)
	}
	return absent, nil
}

func isReleaseIntent(intent RuntimeOperationIntent) bool {
	switch intent {
	case RuntimeIntentArchive, RuntimeIntentSuspend, RuntimeIntentDestroy, RuntimeIntentRebuild:
		return true
	default:
		return false
	}
}

// releaseReliedOnAbsence reports whether terminal cleanup needed an
// authoritative absence instead of a provider-confirmed release. A generation
// counts as provider-confirmed only when its newest release operation succeeded
// with a real external reference. Absence-based releases are revalidated for
// every generation; missing or contradictory evidence blocks terminal commits.
func (l *Loop) releaseReliedOnAbsence(ctx context.Context, r AssignmentRecord) (bool, error) {
	reliedOnAbsence := false
	for generation := 0; generation <= r.Assignment.Generation; generation++ {
		name, err := r.Assignment.TopologyForGeneration(generation)
		if err != nil {
			return false, err
		}
		latest, err := l.runtimeStore.FindLatest(ctx, name)
		if err != nil {
			return false, err
		}
		if latest == nil || latest.Status != RuntimeStatusSucceeded || !isReleaseIntent(latest.Intent) {
			return false, fmt.Errorf("%w: generation %d has no completed release", ErrReleaseEvidenceUnconfirmed, generation)
		}
		if latest.ExternalRef != "" {
			continue
		}
		absent, err := l.observeReleaseAbsence(ctx, name)
		if err != nil {
			return false, err
		}
		if !absent {
			return false, fmt.Errorf("%w: generation %d topology is present", ErrReleaseEvidenceUnconfirmed, generation)
		}
		reliedOnAbsence = true
	}
	return reliedOnAbsence, nil
}
