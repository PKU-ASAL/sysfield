package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationlink"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/workerregistry"
	"github.com/stretchr/testify/require"
)

type regStore struct {
	snap workerregistry.Snapshot
	err  error
}

func (r *regStore) Epoch(context.Context) (int64, error) { return r.snap.Epoch, r.err }
func (r *regStore) Snapshot(context.Context) (workerregistry.Snapshot, error) {
	return r.snap, r.err
}

func linkEntry(name string, state workerregistry.State) workerregistry.Entry {
	return workerregistry.Entry{Name: name, State: state, RuntimeURL: "http://" + name + ":39876", RuntimeToken: "t", GatewayID: "g-" + name,
		GatewayURL: "http://" + name + ":39881", GatewayToken: strings.Repeat("c", 40), ObservationURL: "http://" + name + ":39883",
		ObservationToken: strings.Repeat(name[len(name)-1:], 40), InventoryURL: "http://" + name + ":39892/network-subnets"}
}

func TestANewWorkersPushIsRecognisedOnlyAfterTheRegistryHasIt(t *testing.T) {
	live, err := newLiveObservation(nil, nil)
	require.NoError(t, err)
	tokenB := "Bearer " + strings.Repeat("b", 40)
	_, ok := live.Identify(tokenB)
	require.False(t, ok, "an unknown worker is refused")

	store := &regStore{snap: workerregistry.Snapshot{Epoch: 2, Entries: []workerregistry.Entry{linkEntry("worker-a", workerregistry.Active), linkEntry("worker-b", workerregistry.Active)}}}
	epoch, err := reloadObservation(t.Context(), store, live, 1)
	require.NoError(t, err)
	require.Equal(t, int64(2), epoch)
	name, ok := live.Identify(tokenB)
	require.True(t, ok)
	require.Equal(t, "worker-b", name)

	// A pending worker is not recognised yet; once active it is.
	store.snap = workerregistry.Snapshot{Epoch: 3, Entries: []workerregistry.Entry{linkEntry("worker-a", workerregistry.Active), linkEntry("worker-c", workerregistry.Pending)}}
	_, err = reloadObservation(t.Context(), store, live, 2)
	require.NoError(t, err)
	_, ok = live.Identify("Bearer " + strings.Repeat("c", 40))
	require.False(t, ok)
}

func TestAnUnchangedOrBrokenRegistryKeepsTheCurrentLinks(t *testing.T) {
	live, _ := newLiveObservation(nil, []observationlink.Worker{{Name: "worker-a", URL: "http://worker-a:39883", Token: strings.Repeat("a", 40)}})
	store := &regStore{snap: workerregistry.Snapshot{Epoch: 5}}
	epoch, err := reloadObservation(t.Context(), store, live, 5)
	require.NoError(t, err)
	require.Equal(t, int64(5), epoch)
	store.snap.Epoch = 6
	epoch, err = reloadObservation(t.Context(), store, live, 5)
	require.Error(t, err, "no serving worker")
	require.Equal(t, int64(5), epoch, "the epoch only advances when the links were applied")
	_, ok := live.Identify("Bearer " + strings.Repeat("a", 40))
	require.True(t, ok, "the previous links still work")
	store.err = errors.New("database down")
	_, err = reloadObservation(t.Context(), store, live, 5)
	require.Error(t, err)
	_, ok = live.Identify("Bearer " + strings.Repeat("a", 40))
	require.True(t, ok)
}
