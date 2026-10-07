package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestResourceExecutionReleaseGate(t *testing.T) {
	for _, mode := range []string{"", "legacy"} {
		if err := validateResourceExecution(mode, 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := validateResourceExecution("enabled", 2); err == nil || !strings.Contains(err.Error(), "apply") {
		t.Fatalf("expected apply safety refusal: %v", err)
	}
	for _, workers := range []int{0, 2, 65} {
		if err := validateResourceExecution("legacy", workers); err == nil {
			t.Fatalf("legacy workers=%d accepted", workers)
		}
	}
	if err := validateResourceExecution("typo", 1); err == nil {
		t.Fatal("invalid mode accepted")
	}
}

type pendingRuntimeJournal struct {
	pending bool
	err     error
}

func (j pendingRuntimeJournal) HasUnfinishedRuntimeOperations(context.Context) (bool, error) {
	return j.pending, j.err
}
func TestLegacyRollbackRequiresDrainedRuntimeJournal(t *testing.T) {
	if err := validateLegacyRuntimeState(t.Context(), "legacy", pendingRuntimeJournal{pending: true}); err == nil {
		t.Fatal("pending journal bypassed")
	}
	if err := validateLegacyRuntimeState(t.Context(), "legacy", pendingRuntimeJournal{err: errors.New("database unavailable")}); err == nil {
		t.Fatal("unknown journal treated as empty")
	}
	if err := validateLegacyRuntimeState(t.Context(), "legacy", pendingRuntimeJournal{}); err != nil {
		t.Fatal(err)
	}
	if err := validateLegacyRuntimeState(t.Context(), "enabled", pendingRuntimeJournal{pending: true}); err != nil {
		t.Fatal("modern recovery prevented", err)
	}
}
