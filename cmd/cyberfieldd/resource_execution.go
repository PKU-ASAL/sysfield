package main

import (
	"context"
	"fmt"
)

func validateReconcileWorkers(workers int) error {
	if workers < 1 || workers > 64 {
		return fmt.Errorf("CYBERFIELD_RECONCILE_WORKERS must be between 1 and 64")
	}
	return nil
}

type runtimeCapabilities interface{ CheckRuntimeCapabilities(context.Context) error }

func verifyRuntimeAdmission(ctx context.Context, client runtimeCapabilities) error {
	if err := client.CheckRuntimeCapabilities(ctx); err != nil {
		return fmt.Errorf("runtime capability admission failed: %w", err)
	}
	return nil
}
