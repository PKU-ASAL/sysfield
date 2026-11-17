package main

import (
	"fmt"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/sysbox"
)

// runtimeWorkers is the set of execution hosts. Each runs its own Sysbox. An
// installation without a registry has exactly one: the Sysbox it was already
// configured with.
func runtimeWorkers(registry, localURL, localToken string) ([]sysbox.Worker, error) {
	workers, err := sysbox.ParseWorkers(registry)
	if err != nil {
		return nil, fmt.Errorf("SYSFIELD_SYSBOX_WORKERS_JSON: %w", err)
	}
	if len(workers) == 0 {
		return []sysbox.Worker{{Name: sysbox.LocalWorker, URL: localURL, Token: localToken}}, nil
	}
	return workers, nil
}
