package main

import "fmt"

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
		return fmt.Errorf("resource execution is blocked: durable uncertain apply admission and complete runtime protocol verification are required before production enablement")
	default:
		return fmt.Errorf("CYBERFIELD_RESOURCE_EXECUTION must be legacy or enabled")
	}
}
