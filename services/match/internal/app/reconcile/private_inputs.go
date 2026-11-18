package reconcile

import (
	"context"
	"fmt"
)

// RuntimeInputsProvider supplies administrator-owned inputs pinned to one
// assignment and immutable runtime revision. Implementations must not log values.
type RuntimeInputsProvider interface {
	Inputs(context.Context, string, string) (map[string]string, error)
}

func (l *Loop) WithRuntimeInputs(provider RuntimeInputsProvider) *Loop {
	l.runtimeInputs = provider
	return l
}

// Admission and recovery both use this path, so private inputs participate in
// the durable digest. A changed or missing value cannot replay an accepted Run.
func (l *Loop) applyInputs(ctx context.Context, record AssignmentRecord, index int) (map[string]string, error) {
	inputs := (&executor{masterKey: l.masterKey}).applyInputs(record, index)
	if l.runtimeInputs == nil {
		return inputs, nil
	}
	extra, err := l.runtimeInputs.Inputs(ctx, record.Assignment.ID, record.Assignment.RuntimeRevision)
	if err != nil {
		return nil, fmt.Errorf("private runtime inputs unavailable")
	}
	for key, value := range extra {
		if _, exists := inputs[key]; exists {
			return nil, fmt.Errorf("private runtime input conflicts with a reserved input")
		}
		inputs[key] = value
	}
	return inputs, nil
}
