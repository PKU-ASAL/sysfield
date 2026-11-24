package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationlink"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/subnetinventory"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/sysbox"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/wireguard"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/workerregistry"
	"github.com/stretchr/testify/require"
)

func regEntry(name, host string, state workerregistry.State) workerregistry.Entry {
	return workerregistry.Entry{Name: name, State: state, RuntimeURL: "http://" + host + ":39876", RuntimeToken: "sysbox-token-" + name,
		GatewayID: "gateway-" + name, GatewayURL: "http://" + host + ":39881", GatewayToken: strings.Repeat("g", 40) + name,
		ObservationURL: "http://" + host + ":39883", ObservationToken: strings.Repeat("o", 40) + name, InventoryURL: "http://" + host + ":39892/network-subnets"}
}

// The registry renders four settings that three different parsers read. Whatever the registry says must be
// accepted by every one of them, with capacity and cordon intact: this is the contract that keeps one source of
// truth from drifting from what each consumer enforces.
func TestARenderedRegistryIsAcceptedByEveryConsumersParser(t *testing.T) {
	b := regEntry("worker-b", "10.0.0.3", workerregistry.Cordoned)
	b.Capacity = 3
	snap := workerregistry.Snapshot{Entries: []workerregistry.Entry{regEntry("worker-a", "10.0.0.2", workerregistry.Active), b, regEntry("worker-p", "10.0.0.9", workerregistry.Pending)}}
	workers, err := sysbox.ParseWorkers(snap.RuntimeJSON())
	require.NoError(t, err)
	require.Len(t, workers, 2, "the pending worker is not served")
	require.True(t, workers[1].Cordoned && workers[1].Capacity == 3 && !workers[0].Cordoned)
	_, err = wireguard.NewRegistry(snap.GatewaysJSON(), nil)
	require.NoError(t, err)
	_, err = subnetinventory.New(snap.InventoryJSON())
	require.NoError(t, err)
	links, err := observationlink.ParseWorkers(snap.ObservationJSON())
	require.NoError(t, err)
	require.Len(t, links, 2)
}

type fakeSnapshots struct {
	mu    sync.Mutex
	snap  workerregistry.Snapshot
	err   error
	reads int
}

func (f *fakeSnapshots) Snapshot(context.Context) (workerregistry.Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	return f.snap, f.err
}
func (f *fakeSnapshots) Epoch(context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snap.Epoch, f.err
}
func (f *fakeSnapshots) set(epoch int64, entries ...workerregistry.Entry) {
	f.mu.Lock()
	f.snap = workerregistry.Snapshot{Epoch: epoch, Entries: entries}
	f.mu.Unlock()
}

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestAnEmptyDatabaseKeepsTheEnvironmentVariablesAsTheSource(t *testing.T) {
	got, err := resolveRegistry(t.Context(), &fakeSnapshots{}, envOf(map[string]string{"SYSFIELD_SYSBOX_WORKERS_JSON": `{"w":{}}`, "SYSFIELD_GATEWAYS_JSON": "g", "SYSFIELD_SUBNET_INVENTORY_URLS": "s"}))
	require.NoError(t, err)
	require.Equal(t, registrySettings{sysbox: `{"w":{}}`, gateways: "g", subnets: "s"}, got)
}

func TestADatabaseWithWorkersIsTheOnlySourceAndTheVariablesAreIgnored(t *testing.T) {
	f := &fakeSnapshots{}
	f.set(7, regEntry("worker-a", "10.0.0.2", workerregistry.Active))
	got, err := resolveRegistry(t.Context(), f, envOf(map[string]string{"SYSFIELD_SYSBOX_WORKERS_JSON": `{"stale":{"url":"http://1.1.1.1","token":"x"}}`}))
	require.NoError(t, err)
	require.True(t, got.table)
	require.Equal(t, int64(7), got.epoch)
	require.Contains(t, got.sysbox, "worker-a")
	require.NotContains(t, got.sysbox, "stale")
}

func TestUndecryptableTokensAndAllPendingStopStartupInsteadOfFallingBack(t *testing.T) {
	_, err := peekRegistry(t.Context(), &fakeSnapshots{err: postgres.ErrWorkerSecrets}, envOf(map[string]string{"SYSFIELD_SYSBOX_WORKERS_JSON": `{"w":{}}`}))
	require.ErrorIs(t, err, postgres.ErrWorkerSecrets, "a wrong master key must never silently fall back to stale environment variables")
	f := &fakeSnapshots{}
	f.set(1, regEntry("worker-a", "10.0.0.2", workerregistry.Pending))
	_, err = peekRegistry(t.Context(), f, envOf(nil))
	require.ErrorIs(t, err, errNoServingWorker)
	// An unreadable database (no table yet, or down) is the environment's business before migration.
	got, err := peekRegistry(t.Context(), &fakeSnapshots{err: errors.New("relation workers does not exist")}, envOf(map[string]string{"SYSFIELD_SYSBOX_WORKERS_JSON": "env"}))
	require.NoError(t, err)
	require.Equal(t, "env", got.sysbox)
}

func loaderFor(t *testing.T, f *fakeSnapshots, probe func(sysbox.Worker) error) (*registryLoader, *sysbox.Fleet, *wireguard.Registry, *subnetinventory.Client) {
	t.Helper()
	first := regEntry("worker-a", "10.0.0.2", workerregistry.Active)
	f.set(1, first)
	snap, _ := f.Snapshot(t.Context())
	workers, err := sysbox.ParseWorkers(snap.RuntimeJSON())
	require.NoError(t, err)
	fleet, err := sysbox.NewFleet(workers)
	require.NoError(t, err)
	gateways, err := wireguard.NewRegistry(snap.GatewaysJSON(), nil)
	require.NoError(t, err)
	subnets, err := subnetinventory.New(snap.InventoryJSON())
	require.NoError(t, err)
	l := newRegistryLoader(f, fleet, gateways, subnets, 1, fleet.Names())
	l.probe = func(_ context.Context, w sysbox.Worker) error { return probe(w) }
	return l, fleet, gateways, subnets
}

func TestACordonIsAppliedToTheRunningFleetWithoutARestart(t *testing.T) {
	f := &fakeSnapshots{}
	l, fleet, _, _ := loaderFor(t, f, func(sysbox.Worker) error { return nil })
	require.NoError(t, l.Reload(t.Context()), "no change, nothing to do")
	b := regEntry("worker-b", "10.0.0.3", workerregistry.Active)
	f.set(2, regEntry("worker-a", "10.0.0.2", workerregistry.Cordoned), b)
	require.NoError(t, l.Reload(t.Context()))
	require.Equal(t, []string{"worker-a", "worker-b"}, fleet.Names())
}

func TestANewWorkerThatDoesNotAnswerChangesNothing(t *testing.T) {
	f := &fakeSnapshots{}
	l, fleet, gateways, _ := loaderFor(t, f, func(w sysbox.Worker) error { return errors.New("no answer") })
	f.set(2, regEntry("worker-a", "10.0.0.2", workerregistry.Active), regEntry("worker-b", "10.0.0.3", workerregistry.Active))
	err := l.Reload(t.Context())
	require.ErrorContains(t, err, "worker-b")
	require.Equal(t, []string{"worker-a"}, fleet.Names(), "the old set keeps running")
	_, gerr := gateways.ForWorker("worker-b")
	require.Error(t, gerr, "no half-applied registry: the gateway map was not changed either")
	f.set(2, regEntry("worker-a", "10.0.0.2", workerregistry.Active), regEntry("worker-b", "10.0.0.3", workerregistry.Active))
	l.probe = func(context.Context, sysbox.Worker) error { return nil }
	require.NoError(t, l.Reload(t.Context()), "the same epoch is retried until it applies")
	require.Equal(t, []string{"worker-a", "worker-b"}, fleet.Names())
}

func TestAWorkerIsKnownToAccessAndSubnetsBeforeThePlacementCanUseIt(t *testing.T) {
	f := &fakeSnapshots{}
	var seenGateway bool
	var gateways *wireguard.Registry
	l, fleet, gw, _ := loaderFor(t, f, nil)
	gateways = gw
	l.probe = func(_ context.Context, w sysbox.Worker) error {
		_, err := gateways.ForWorker(w.Name)
		seenGateway = err == nil
		return nil
	}
	f.set(2, regEntry("worker-a", "10.0.0.2", workerregistry.Active), regEntry("worker-b", "10.0.0.3", workerregistry.Active))
	require.NoError(t, l.Reload(t.Context()))
	require.False(t, seenGateway, "the probe runs before anything is replaced")
	_, err := gateways.ForWorker("worker-b")
	require.NoError(t, err)
	require.Contains(t, fleet.Names(), "worker-b")
}

func TestARegistryWithNoServingWorkerIsRefused(t *testing.T) {
	f := &fakeSnapshots{}
	l, fleet, _, _ := loaderFor(t, f, func(sysbox.Worker) error { return nil })
	f.set(2, regEntry("worker-a", "10.0.0.2", workerregistry.Pending))
	require.Error(t, l.Reload(t.Context()))
	require.Equal(t, []string{"worker-a"}, fleet.Names())
}

type fakeAdminStore struct {
	fakeSnapshots
	calls  []string
	failOn string
}

func (f *fakeAdminStore) ImportAll(_ context.Context, e []workerregistry.Entry, actor string) error {
	f.calls = append(f.calls, "import:"+actor+":"+string(rune('0'+len(e))))
	return nil
}
func (f *fakeAdminStore) SetState(_ context.Context, name string, to workerregistry.State, reason, actor string, _ int) error {
	f.calls = append(f.calls, "state:"+name+":"+string(to)+":"+reason+":"+actor)
	return nil
}
func (f *fakeAdminStore) Insert(_ context.Context, e workerregistry.Entry, actor string) error {
	f.calls = append(f.calls, "insert:"+e.Name+":"+string(e.State)+":"+actor)
	return nil
}
func (f *fakeAdminStore) NeededRevisions(context.Context) ([]postgres.Revision, error) {
	return []postgres.Revision{{ID: "sha256:aa", RuntimeRef: "rt-1"}}, nil
}
func (f *fakeAdminStore) Retire(_ context.Context, name, reason, actor string, carry bool) (int, error) {
	f.calls = append(f.calls, fmt.Sprintf("retire:%s:%s:%s:%v", name, reason, actor, carry))
	if carry {
		return 2, nil
	}
	return 0, nil
}
func (f *fakeAdminStore) SetCapacity(_ context.Context, name string, n int, reason, actor string) error {
	f.calls = append(f.calls, "capacity:"+name+":"+reason)
	return nil
}

func TestTheWorkerCommandNeedsAnApprovedAdminAndAReasonAndNeverPrintsTokens(t *testing.T) {
	store := &fakeAdminStore{}
	store.set(3, regEntry("worker-a", "10.0.0.2", workerregistry.Active))
	var out bytes.Buffer
	run := func(args ...string) error {
		out.Reset()
		return workerRegistryCommand(t.Context(), args, store, fakeAdmins{}, envOf(nil), strings.NewReader(""), &out)
	}
	require.NoError(t, run("cordon", "worker-a", "--admin", "ops@example.org", "--reason", "disk replacement"))
	require.Equal(t, []string{"state:worker-a:cordoned:disk replacement:admin:ops@example.org"}, store.calls)
	require.ErrorContains(t, run("cordon", "worker-a", "--admin", "ops"), "--reason is required")
	require.Error(t, run("capacity", "worker-a", "-1", "--admin", "ops", "--reason", "x"))
	require.ErrorContains(t, run("capacity", "worker-a", "many", "--admin", "ops", "--reason", "x"), "non-negative")
	require.NoError(t, run("capacity", "worker-a", "4", "--admin", "ops", "--reason", "x"))
	require.Error(t, run("cordon", "worker-a"))
	err := workerRegistryCommand(t.Context(), []string{"cordon", "worker-a", "--admin", "x", "--reason", "y"}, store, fakeAdmins{err: identity.ErrForbidden}, envOf(nil), strings.NewReader(""), &out)
	require.ErrorContains(t, err, "approved administrator")
	require.NoError(t, run("list", "--admin", "ops"))
	require.Contains(t, out.String(), "worker-a")
	for _, secret := range []string{"sysbox-token-worker-a", strings.Repeat("g", 40), strings.Repeat("o", 40)} {
		require.NotContains(t, out.String(), secret, "list must not print a token")
	}
}

func TestImportReadsTheContainersEnvironmentAndRefusesAnInexactRegistry(t *testing.T) {
	src := workerregistry.Snapshot{Entries: []workerregistry.Entry{regEntry("worker-a", "10.0.0.2", workerregistry.Active)}}
	good := envOf(map[string]string{"SYSFIELD_SYSBOX_WORKERS_JSON": src.RuntimeJSON(), "SYSFIELD_GATEWAYS_JSON": src.GatewaysJSON(),
		"SYSFIELD_OBSERVATION_WORKERS_JSON": src.ObservationJSON(), "SYSFIELD_SUBNET_INVENTORY_URLS": src.InventoryJSON()})
	store := &fakeAdminStore{}
	var out bytes.Buffer
	require.NoError(t, workerRegistryCommand(t.Context(), []string{"import", "--admin", "ops"}, store, fakeAdmins{}, good, strings.NewReader(""), &out))
	require.Equal(t, []string{"import:admin:ops:1"}, store.calls)
	require.Contains(t, out.String(), "recreate api and gateway once")
	store.calls = nil
	err := workerRegistryCommand(t.Context(), []string{"import", "--admin", "ops"}, store, fakeAdmins{}, envOf(nil), strings.NewReader(""), &out)
	require.Error(t, err)
	require.Empty(t, store.calls)
}

func TestAddRegistersAPendingWorkerFromAJoinFileAndActivationNeedsAReason(t *testing.T) {
	join := tmpJoin(t, "worker-n")
	store := &fakeAdminStore{}
	var out bytes.Buffer
	run := func(args ...string) error {
		out.Reset()
		return workerRegistryCommand(t.Context(), args, store, fakeAdmins{}, envOf(nil), strings.NewReader(""), &out)
	}
	require.NoError(t, run("add", "--join-file", join, "--admin", "ops@example.org"))
	require.Equal(t, []string{"insert:worker-n:pending:admin:ops@example.org"}, store.calls, "a new worker is only ever registered pending")
	require.Contains(t, out.String(), "pending")
	require.Error(t, run("add", "--admin", "ops"), "--join-file is required")
	require.ErrorContains(t, run("activate", "worker-n", "--admin", "ops"), "--reason")
	require.NoError(t, run("activate", "worker-n", "--admin", "ops", "--reason", "revisions in place"))
	require.Equal(t, "state:worker-n:active:revisions in place:admin:ops", store.calls[1])
	require.NoError(t, run("revisions", "--admin", "ops"))
	require.JSONEq(t, `{"revision_id":"sha256:aa","runtime_revision":"rt-1"}`, strings.TrimSpace(out.String()))
	for _, secret := range []string{strings.Repeat("a", 48), strings.Repeat("b", 48)} {
		require.NotContains(t, out.String(), secret)
	}
}

func tmpJoin(t *testing.T, name string) string {
	t.Helper()
	body := `{"schema":1,"name":"` + name + `","sysbox":{"url":"http://10.0.0.7:39876","token":"` + strings.Repeat("a", 48) + `"},"gateway":{"id":"gateway-` + name + `","url":"http://10.0.0.7:39881","control_token":"` + strings.Repeat("b", 48) + `"},"inventory_url":"http://10.0.0.7:39892/network-subnets"}`
	path := filepath.Join(t.TempDir(), "join.json")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	return path
}

func TestRetireNeedsAReasonAndSaysWhatWasCarried(t *testing.T) {
	store := &fakeAdminStore{}
	var out bytes.Buffer
	run := func(args ...string) error {
		out.Reset()
		return workerRegistryCommand(t.Context(), args, store, fakeAdmins{}, envOf(nil), strings.NewReader(""), &out)
	}
	require.ErrorContains(t, run("retire", "worker-a", "--admin", "ops"), "--reason is required")
	require.Empty(t, store.calls)
	require.NoError(t, run("retire", "worker-a", "--admin", "ops", "--reason", "decommissioned"))
	require.NotContains(t, out.String(), "carried")
	require.NoError(t, run("retire", "worker-a", "--admin", "ops", "--reason", "lost", "--carry-residue"))
	require.Contains(t, out.String(), "2 acknowledged generations were carried")
	require.Equal(t, []string{"retire:worker-a:decommissioned:admin:ops:false", "retire:worker-a:lost:admin:ops:true"}, store.calls)
}

func databaseMode() func(string) string {
	return envOf(map[string]string{workerregistry.ModeVariable: "database", "SYSFIELD_SYSBOX_WORKERS_JSON": `{"stale":{"url":"http://1.1.1.1","token":"x"}}`})
}

func TestInDatabaseModeAnEmptyOrAllPendingRegistryIsAnEmptyFleetNotAnError(t *testing.T) {
	for name, entries := range map[string][]workerregistry.Entry{
		"no worker":    nil,
		"only pending": {regEntry("worker-a", "10.0.0.2", workerregistry.Pending)},
	} {
		f := &fakeSnapshots{}
		f.set(3, entries...)
		got, err := resolveRegistry(t.Context(), f, databaseMode())
		require.NoError(t, err, name)
		require.Equal(t, registrySettings{epoch: 3, table: true, empty: true}, got, "%s: nothing from the environment variables is used", name)
		peeked, err := peekRegistry(t.Context(), f, databaseMode())
		require.NoError(t, err, name)
		require.Equal(t, got, peeked)
	}
}

func TestInDatabaseModeATableThatCannotBeReadYetIsAnEmptyFleetFromEpochZero(t *testing.T) {
	got, err := peekRegistry(t.Context(), &fakeSnapshots{err: errors.New("relation workers does not exist")}, databaseMode())
	require.NoError(t, err)
	require.Equal(t, registrySettings{table: true, empty: true}, got)
	_, err = peekRegistry(t.Context(), &fakeSnapshots{err: postgres.ErrWorkerSecrets}, databaseMode())
	require.ErrorIs(t, err, postgres.ErrWorkerSecrets, "a wrong master key is still never skipped")
}

func TestWithoutTheModeNothingChanges(t *testing.T) {
	_, err := resolveRegistry(t.Context(), &fakeSnapshots{snap: workerregistry.Snapshot{Entries: []workerregistry.Entry{regEntry("worker-a", "10.0.0.2", workerregistry.Pending)}}}, envOf(nil))
	require.ErrorIs(t, err, errNoServingWorker)
	require.True(t, workerregistry.DatabaseMode(envOf(map[string]string{workerregistry.ModeVariable: " database "})))
	require.False(t, workerregistry.DatabaseMode(envOf(map[string]string{workerregistry.ModeVariable: "env"})))
}

func TestTheFirstWorkerJoinsAnEmptyFleetWithoutARestart(t *testing.T) {
	f := &fakeSnapshots{}
	f.set(1)
	fleet, gateways, subnets := sysbox.NewEmptyFleet(), wireguard.EmptyRegistry(nil), subnetinventory.NewEmpty()
	l := newRegistryLoader(f, fleet, gateways, subnets, 1, fleet.Names())
	l.probe = func(context.Context, sysbox.Worker) error { return nil }
	require.Empty(t, fleet.Names())
	_, err := gateways.ForWorker("worker-a")
	require.Error(t, err)
	require.NoError(t, l.Reload(t.Context()), "nothing changed")

	f.set(2, regEntry("worker-a", "10.0.0.2", workerregistry.Pending))
	require.Error(t, l.Reload(t.Context()), "a pending worker is not served yet")
	require.Empty(t, fleet.Names())

	f.set(3, regEntry("worker-a", "10.0.0.2", workerregistry.Active))
	require.NoError(t, l.Reload(t.Context()))
	require.Equal(t, []string{"worker-a"}, fleet.Names())
	_, err = gateways.ForWorker("worker-a")
	require.NoError(t, err)
	indexes, err := subnets.ExcludedIndexes(context.Background())
	require.Error(t, err, "the new worker's inventory is now a mandatory source (and it does not answer here)")
	require.Nil(t, indexes)
}
