package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/subnetinventory"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/sysbox"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/wireguard"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/workerregistry"
)

// registrySettings is where the four worker settings came from at start-up. When the database holds workers it
// is the only source (and the environment variables are ignored, loudly); an empty database falls back to the
// environment variables exactly as before, so an installation changes nothing until its registry is imported.
type registrySettings struct {
	sysbox, gateways, subnets string
	epoch                     int64
	table                     bool
	empty                     bool // database mode with no serving worker yet
}

func resolveRegistry(ctx context.Context, store workerSnapshots, env func(string) string) (registrySettings, error) {
	snap, err := store.Snapshot(ctx)
	if err != nil {
		if errors.Is(err, postgres.ErrWorkerSecrets) {
			return registrySettings{}, err
		}
		return registrySettings{}, fmt.Errorf("read worker registry: %w", err)
	}
	if len(snap.Entries) == 0 {
		if workerregistry.DatabaseMode(env) {
			return emptyDatabaseRegistry(snap.Epoch), nil
		}
		return registrySettings{sysbox: env("SYSFIELD_SYSBOX_WORKERS_JSON"), gateways: env("SYSFIELD_GATEWAYS_JSON"), subnets: env("SYSFIELD_SUBNET_INVENTORY_URLS")}, nil
	}
	if !snap.HasServing() {
		if workerregistry.DatabaseMode(env) {
			return emptyDatabaseRegistry(snap.Epoch), nil
		}
		return registrySettings{}, errNoServingWorker
	}
	for _, name := range []string{"SYSFIELD_SYSBOX_WORKERS_JSON", "SYSFIELD_GATEWAYS_JSON", "SYSFIELD_SUBNET_INVENTORY_URLS", "SYSFIELD_OBSERVATION_WORKERS_JSON"} {
		if env(name) != "" {
			log.Printf("worker registry: %s is set but ignored: the database registry is the source of truth", name)
		}
	}
	return registrySettings{sysbox: snap.RuntimeJSON(), gateways: snap.GatewaysJSON(), subnets: snap.InventoryNamedJSON(), epoch: snap.Epoch, table: true}, nil
}

// peekRegistry is resolveRegistry before the database is migrated: a database that cannot be read (it may not
// have the table yet, or may be down) means the environment variables, because start-up fails later on its own
// if the database is really unusable. Tokens that cannot be decrypted are never skipped.
func peekRegistry(ctx context.Context, store workerSnapshots, env func(string) string) (registrySettings, error) {
	settings, err := resolveRegistry(ctx, store, env)
	if err == nil {
		return settings, nil
	}
	if errors.Is(err, postgres.ErrWorkerSecrets) || errors.Is(err, errNoServingWorker) {
		return registrySettings{}, err
	}
	if workerregistry.DatabaseMode(env) {
		// The table is not there yet (the api creates it just after this look): an empty fleet, followed from epoch 0.
		return emptyDatabaseRegistry(0), nil
	}
	return registrySettings{sysbox: env("SYSFIELD_SYSBOX_WORKERS_JSON"), gateways: env("SYSFIELD_GATEWAYS_JSON"), subnets: env("SYSFIELD_SUBNET_INVENTORY_URLS")}, nil
}

// emptyDatabaseRegistry is a control plane that starts with no worker to serve: environments wait for one, and the
// registry loader brings the first in when `worker add` activates it.
func emptyDatabaseRegistry(epoch int64) registrySettings {
	return registrySettings{epoch: epoch, table: true, empty: true}
}

var errNoServingWorker = errors.New("the worker registry has workers, but none is serving yet (all are pending)")

type workerSnapshots interface {
	Snapshot(context.Context) (workerregistry.Snapshot, error)
}

type workerEpochs interface {
	workerSnapshots
	Epoch(context.Context) (int64, error)
}

// registryLoader keeps the running control plane in step with the database registry: when the epoch moves it
// rebuilds the sysbox fleet, the gateway map and the subnet inventory from one snapshot. A change that does not
// validate, or that adds a worker which does not answer, is refused as a whole and the old set keeps running.
type registryLoader struct {
	store    workerEpochs
	fleet    *sysbox.Fleet
	gateways *wireguard.Registry
	subnets  *subnetinventory.Client
	epoch    int64
	probe    func(context.Context, sysbox.Worker) error
	known    map[string]bool
}

func newRegistryLoader(store workerEpochs, fleet *sysbox.Fleet, gateways *wireguard.Registry, subnets *subnetinventory.Client, epoch int64, names []string) *registryLoader {
	known := map[string]bool{}
	for _, n := range names {
		known[n] = true
	}
	return &registryLoader{store: store, fleet: fleet, gateways: gateways, subnets: subnets, epoch: epoch, probe: sysbox.Probe, known: known}
}

func (l *registryLoader) Run(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := l.Reload(ctx); err != nil {
				log.Printf("worker registry: keeping the current set: %v", err)
			}
		}
	}
}

// Reload applies the registry if it changed. It returns nil when nothing changed.
func (l *registryLoader) Reload(ctx context.Context) error {
	epoch, err := l.store.Epoch(ctx)
	if err != nil {
		return fmt.Errorf("read epoch: %w", err)
	}
	if epoch == l.epoch {
		return nil
	}
	snap, err := l.store.Snapshot(ctx)
	if err != nil {
		return err
	}
	if !snap.HasServing() {
		return errors.New("the registry has no serving worker")
	}
	workers, err := sysbox.ParseWorkers(snap.RuntimeJSON())
	if err != nil {
		return err
	}
	// Validate every consumer's view before changing any of them.
	if _, err := wireguard.NewRegistry(snap.GatewaysJSON(), nil); err != nil {
		return err
	}
	if _, err := subnetinventory.New(snap.InventoryNamedJSON()); err != nil {
		return err
	}
	for _, w := range workers {
		if l.known[w.Name] {
			continue
		}
		probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := l.probe(probeCtx, w)
		cancel()
		if err != nil {
			return fmt.Errorf("new worker %s does not answer as a runtime: %w", w.Name, err)
		}
	}
	// Gateways and inventory first, so a worker never receives an environment before access and subnets know it.
	if err := l.gateways.Replace(snap.GatewaysJSON()); err != nil {
		return err
	}
	if err := l.subnets.Replace(snap.InventoryNamedJSON()); err != nil {
		return err
	}
	if err := l.fleet.Replace(workers); err != nil {
		return err
	}
	for _, w := range workers {
		l.known[w.Name] = true
	}
	l.epoch = snap.Epoch
	log.Printf("worker registry: applied epoch %d (%d workers)", snap.Epoch, len(workers))
	return nil
}
