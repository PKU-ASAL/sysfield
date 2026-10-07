package main

import (
	"context"
	"fmt"
)

func validateResourceExecution(mode string, workers int) error {
	if workers < 1 || workers > 64 {
		return fmt.Errorf("CYBERFIELD_RECONCILE_WORKERS must be between 1 and 64")
	}
	switch mode {
	case "", "legacy":
		if workers != 1 {
			return fmt.Errorf("legacy resource execution requires one worker")
		}
		return nil
	case "enabled":
		return nil
	default:
		return fmt.Errorf("CYBERFIELD_RESOURCE_EXECUTION must be legacy or enabled")
	}
}

type runtimeJournalState interface {
	HasUnfinishedRuntimeOperations(context.Context) (bool, error)
}

func validateLegacyRuntimeState(ctx context.Context, mode string, journal runtimeJournalState) error {
	if mode == "enabled" {
		return nil
	}
	pending, err := journal.HasUnfinishedRuntimeOperations(ctx)
	if err != nil {
		return fmt.Errorf("cannot verify runtime journal before legacy startup: %w", err)
	}
	if pending {
		return fmt.Errorf("legacy startup refused: unfinished durable runtime operations require modern recovery before rollback")
	}
	return nil
}

type runtimeCapabilities interface{ CheckRuntimeCapabilities(context.Context) error }

func verifyRuntimeAdmission(ctx context.Context, mode string, client runtimeCapabilities) error {
	if mode != "enabled" {
		return nil
	}
	if err := client.CheckRuntimeCapabilities(ctx); err != nil {
		return fmt.Errorf("modern runtime capability admission failed: %w", err)
	}
	return nil
}
