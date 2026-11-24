package sysbox

import (
	"context"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/placement"
	"sync"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/resourceusage"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

// fakeHost stands for one worker's Sysbox. It records what reached it.
type fakeHost struct {
	mu         sync.Mutex
	calls      []string
	topology   map[string]bool // topologies this host's catalog knows
	managed    []string
	revision   string
	err        error
	probeErr   error
	probes     int
	probeWait  time.Duration
	statuses   map[string]*campaign.TopologyStatus // what Observe reports, by topology
	observeErr map[string]error
}

func (h *fakeHost) record(call string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, call)
	return h.err
}
func (h *fakeHost) SubmitApply(_ context.Context, r reconcile.ApplyRequest) (reconcile.OperationReceipt, error) {
	return reconcile.OperationReceipt{ExternalRef: "run"}, h.record("apply " + r.Topology)
}
func (h *fakeHost) ObserveApply(_ context.Context, ref, topology, key string) (reconcile.OperationObservation, error) {
	return reconcile.OperationObservation{ExternalRef: ref, Topology: topology, OperationKey: key}, h.record("observe-apply " + topology)
}
func (h *fakeHost) SubmitDestroy(_ context.Context, r reconcile.DestroyRequest) (reconcile.OperationReceipt, error) {
	return reconcile.OperationReceipt{ExternalRef: "op"}, h.record("destroy " + r.Topology)
}
func (h *fakeHost) ObserveOperation(_ context.Context, ref, topology, key string) (reconcile.OperationObservation, error) {
	return reconcile.OperationObservation{ExternalRef: ref, Topology: topology, OperationKey: key}, h.record("observe-operation " + topology)
}
func (h *fakeHost) InspectResources(_ context.Context, topology string) ([]reconcile.RuntimeResource, error) {
	return nil, h.record("inspect " + topology)
}
func (h *fakeHost) DeleteMetadata(_ context.Context, topology string) error {
	return h.record("delete-metadata " + topology)
}
func (h *fakeHost) Observe(_ context.Context, topology string) (*campaign.TopologyStatus, error) {
	if err := h.observeErr[topology]; err != nil {
		return nil, err
	}
	if status, ok := h.statuses[topology]; ok {
		return status, h.record("observe " + topology)
	}
	return &campaign.TopologyStatus{}, h.record("observe " + topology)
}
func (h *fakeHost) Resources(_ context.Context, topology string) ([]resourceusage.Resource, error) {
	return nil, h.record("resources " + topology)
}
func (h *fakeHost) ObserveReleaseAbsence(_ context.Context, topology string) (bool, error) {
	return !h.topology[topology], h.record("absence " + topology)
}
func (h *fakeHost) ListManaged(_ context.Context, prefix string) ([]string, error) {
	return h.managed, h.record("list " + prefix)
}
func (h *fakeHost) Publish(_ context.Context, _ map[string][]byte) (string, error) {
	return h.revision, h.record("publish")
}

// capacityHost is a fakeHost whose runtime can also say how much room it has left.
type capacityHost struct {
	*fakeHost
	room placement.Room
	err  error
	asks []string
}

func (h *capacityHost) Capacity(_ context.Context, agent string) (placement.Room, error) {
	h.fakeHost.mu.Lock()
	defer h.fakeHost.mu.Unlock()
	h.asks = append(h.asks, agent)
	return h.room, h.err
}

func (h *fakeHost) CheckRuntimeCapabilities(ctx context.Context) error {
	h.mu.Lock()
	h.probes++
	wait, err := h.probeWait, h.probeErr
	h.mu.Unlock()
	select {
	case <-time.After(wait):
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

type placements map[string]string

func (p placements) Placement(_ context.Context, topology string) (string, time.Time, bool, error) {
	worker, ok := p[topology]
	return worker, time.Unix(1700000000, 0), ok, nil
}

func fleetOf(t *testing.T, placed placements, hosts map[string]*fakeHost) *Fleet {
	t.Helper()
	workers := []Worker{}
	for name, host := range hosts {
		workers = append(workers, Worker{Name: name, runtime: host})
	}
	fleet, err := newFleet(workers)
	require.NoError(t, err)
	return fleet.WithPlacements(placed)
}

// Startup checks every Sysbox before it has a database to read placements from.
func TestBeforePlacementsAreSetOnlyTheCapabilityCheckWorks(t *testing.T) {
	only := &fakeHost{}
	fleet, err := newFleet([]Worker{{Name: LocalWorker, runtime: only}})
	require.NoError(t, err)
	require.NoError(t, fleet.CheckRuntimeCapabilities(context.Background()))
	_, err = fleet.SubmitDestroy(context.Background(), reconcile.DestroyRequest{Topology: "cf-x-g0"})
	require.ErrorContains(t, err, "placement record not configured")
	require.Empty(t, only.calls)
}

func TestEveryOperationOnAPlacedTopologyReachesOnlyItsWorker(t *testing.T) {
	a, b := &fakeHost{}, &fakeHost{}
	fleet := fleetOf(t, placements{"cf-x-g0": "worker-b"}, map[string]*fakeHost{"worker-a": a, "worker-b": b})
	ctx := context.Background()
	_, err := fleet.SubmitApply(ctx, reconcile.ApplyRequest{Topology: "cf-x-g0"})
	require.NoError(t, err)
	_, err = fleet.ObserveApply(ctx, "run", "cf-x-g0", "key")
	require.NoError(t, err)
	_, err = fleet.SubmitDestroy(ctx, reconcile.DestroyRequest{Topology: "cf-x-g0"})
	require.NoError(t, err)
	_, err = fleet.ObserveOperation(ctx, "op", "cf-x-g0", "key")
	require.NoError(t, err)
	_, err = fleet.InspectResources(ctx, "cf-x-g0")
	require.NoError(t, err)
	require.NoError(t, fleet.DeleteMetadata(ctx, "cf-x-g0"))
	status, err := fleet.Observe(ctx, "cf-x-g0")
	require.NoError(t, err)
	require.NotNil(t, status)
	_, err = fleet.Resources(ctx, "cf-x-g0")
	require.NoError(t, err)
	_, err = fleet.ObserveReleaseAbsence(ctx, "cf-x-g0")
	require.NoError(t, err)

	require.Empty(t, a.calls)
	require.Equal(t, []string{"apply cf-x-g0", "observe-apply cf-x-g0", "destroy cf-x-g0", "observe-operation cf-x-g0",
		"inspect cf-x-g0", "delete-metadata cf-x-g0", "observe cf-x-g0", "resources cf-x-g0", "absence cf-x-g0"}, b.calls)
}

func TestATopologyPlacedOnAnUnregisteredWorkerIsAnErrorNotARedirect(t *testing.T) {
	a := &fakeHost{}
	fleet := fleetOf(t, placements{"cf-x-g0": "worker-gone"}, map[string]*fakeHost{"worker-a": a})
	ctx := context.Background()
	_, err := fleet.SubmitDestroy(ctx, reconcile.DestroyRequest{Topology: "cf-x-g0"})
	require.ErrorIs(t, err, ErrWorkerNotRegistered)
	_, err = fleet.Observe(ctx, "cf-x-g0")
	require.ErrorIs(t, err, ErrWorkerNotRegistered)
	_, err = fleet.ObserveReleaseAbsence(ctx, "cf-x-g0")
	require.ErrorIs(t, err, ErrWorkerNotRegistered)
	require.Empty(t, a.calls)
}

// A single-host installation never recorded placements for the topologies it
// already has; with one worker there is no choice to record.
func TestWithOneWorkerAnUnplacedTopologyIsOnThatWorker(t *testing.T) {
	only := &fakeHost{}
	fleet := fleetOf(t, placements{}, map[string]*fakeHost{LocalWorker: only})
	_, err := fleet.SubmitDestroy(context.Background(), reconcile.DestroyRequest{Topology: "cf-legacy-g0"})
	require.NoError(t, err)
	_, err = fleet.Observe(context.Background(), "cf-legacy-g0")
	require.NoError(t, err)
	require.Equal(t, []string{"destroy cf-legacy-g0", "observe cf-legacy-g0"}, only.calls)
}

func TestWithSeveralWorkersAnUnplacedTopologyIsNeverGuessed(t *testing.T) {
	a, b := &fakeHost{}, &fakeHost{}
	fleet := fleetOf(t, placements{}, map[string]*fakeHost{"worker-a": a, "worker-b": b})
	ctx := context.Background()
	_, err := fleet.SubmitApply(ctx, reconcile.ApplyRequest{Topology: "cf-x-g0"})
	require.ErrorIs(t, err, ErrTopologyNotPlaced)
	_, err = fleet.SubmitDestroy(ctx, reconcile.DestroyRequest{Topology: "cf-x-g0"})
	require.ErrorIs(t, err, ErrTopologyNotPlaced)
	_, err = fleet.InspectResources(ctx, "cf-x-g0")
	require.ErrorIs(t, err, ErrTopologyNotPlaced)
	require.ErrorIs(t, fleet.DeleteMetadata(ctx, "cf-x-g0"), ErrTopologyNotPlaced)
	_, err = fleet.Resources(ctx, "cf-x-g0")
	require.ErrorIs(t, err, ErrTopologyNotPlaced)
	// Never submitted anywhere: it does not exist, which is what a missing topology reads as.
	status, err := fleet.Observe(ctx, "cf-x-g0")
	require.NoError(t, err)
	require.Nil(t, status)
	require.Empty(t, a.calls)
	require.Empty(t, b.calls)
}

func TestAnUnplacedTopologyIsAbsentOnlyWhenEveryWorkerSaysSo(t *testing.T) {
	ctx := context.Background()
	a, b := &fakeHost{}, &fakeHost{}
	fleet := fleetOf(t, placements{}, map[string]*fakeHost{"worker-a": a, "worker-b": b})
	absent, err := fleet.ObserveReleaseAbsence(ctx, "cf-x-g0")
	require.NoError(t, err)
	require.True(t, absent)
	require.Equal(t, []string{"absence cf-x-g0"}, a.calls)
	require.Equal(t, []string{"absence cf-x-g0"}, b.calls)

	b.topology = map[string]bool{"cf-x-g0": true}
	absent, err = fleet.ObserveReleaseAbsence(ctx, "cf-x-g0")
	require.NoError(t, err)
	require.False(t, absent)

	b.topology, b.err = nil, errors.New("unreachable")
	absent, err = fleet.ObserveReleaseAbsence(ctx, "cf-x-g0")
	require.Error(t, err)
	require.False(t, absent)
}

func TestManagedTopologiesAreTheUnionAndOneUnreachableWorkerIsAnError(t *testing.T) {
	a, b := &fakeHost{managed: []string{"cf-c-2", "cf-c-1"}}, &fakeHost{managed: []string{"cf-c-3"}}
	fleet := fleetOf(t, placements{}, map[string]*fakeHost{"worker-a": a, "worker-b": b})
	names, err := fleet.ListManaged(context.Background(), "cf-c-")
	require.NoError(t, err)
	require.Equal(t, []string{"cf-c-1", "cf-c-2", "cf-c-3"}, names)

	b.err = errors.New("unreachable")
	_, err = fleet.ListManaged(context.Background(), "cf-c-")
	require.Error(t, err)
}

func TestARevisionIsPublishedToEveryWorkerAndMustHaveOneDigest(t *testing.T) {
	a, b := &fakeHost{revision: "sha256:one"}, &fakeHost{revision: "sha256:one"}
	fleet := fleetOf(t, placements{}, map[string]*fakeHost{"worker-a": a, "worker-b": b})
	revision, err := fleet.Publish(context.Background(), map[string][]byte{"field.sysbox.hcl": []byte("x")})
	require.NoError(t, err)
	require.Equal(t, "sha256:one", revision)
	require.Equal(t, []string{"publish"}, a.calls)
	require.Equal(t, []string{"publish"}, b.calls)

	b.revision = "sha256:other"
	_, err = fleet.Publish(context.Background(), nil)
	require.ErrorContains(t, err, "different revision")

	b.revision, b.err = "sha256:one", errors.New("unreachable")
	_, err = fleet.Publish(context.Background(), nil)
	require.ErrorContains(t, err, "worker-b")
}

func TestStartupRequiresEveryWorkerToSupportTheRuntimeContract(t *testing.T) {
	a, b := &fakeHost{}, &fakeHost{probeErr: errors.New("old sysbox")}
	fleet := fleetOf(t, placements{}, map[string]*fakeHost{"worker-a": a, "worker-b": b})
	require.ErrorContains(t, fleet.CheckRuntimeCapabilities(context.Background()), "worker-b")
	b.probeErr = nil
	require.NoError(t, fleet.CheckRuntimeCapabilities(context.Background()))
}

func TestPlacementCandidatesCarryTheRegistryAndAProbeBoundedInTimeAndRate(t *testing.T) {
	a, b := &fakeHost{}, &fakeHost{probeWait: time.Hour}
	workers := []Worker{{Name: "worker-b", runtime: b, Capacity: 3, Cordoned: true}, {Name: "worker-a", runtime: a}}
	fleet, err := newFleet(workers)
	require.NoError(t, err)
	fleet.WithPlacements(placements{})
	fleet.probeTimeout = 50 * time.Millisecond

	started := time.Now()
	got := fleet.Workers(context.Background())
	require.Less(t, time.Since(started), 2*time.Second)
	require.Len(t, got, 2)
	require.Equal(t, "worker-a", got[0].Name)
	require.True(t, got[0].Available)
	require.Equal(t, "worker-b", got[1].Name)
	require.False(t, got[1].Available)
	require.Equal(t, 3, got[1].Capacity)
	require.True(t, got[1].Cordoned)

	// A burst of placements shares one probe per worker.
	for range 5 {
		fleet.Workers(context.Background())
	}
	require.Equal(t, 1, a.probes)
	fleet.probedAt = time.Time{}
	fleet.Workers(context.Background())
	require.Equal(t, 2, a.probes)
}

func TestTheGatewayRouteOfATopologyIsItsRecordedWorker(t *testing.T) {
	fleet := fleetOf(t, placements{"cf-x-g0": "worker-b"}, map[string]*fakeHost{"worker-a": {}, "worker-b": {}})
	placement, err := fleet.GetPlacement(context.Background(), "cf-x-g0")
	require.NoError(t, err)
	require.Equal(t, "worker-b", placement.Worker)
	require.Equal(t, "cf-x-g0", placement.Topology)
	require.Equal(t, "agent.v1", placement.Protocol)
	require.False(t, placement.BoundAt.IsZero())
	_, err = fleet.GetPlacement(context.Background(), "cf-unplaced-g0")
	require.ErrorIs(t, err, ErrTopologyNotPlaced)
}

func TestWorkerRegistryParsing(t *testing.T) {
	token := "0123456789abcdef0123456789abcdef"
	workers, err := ParseWorkers(`{"worker-b":{"url":"http://10.0.0.3:39876/","token":"` + token + `2","capacity":4,"cordoned":true},"worker-a":{"url":"http://10.0.0.2:39876","token":"` + token + `"}}`)
	require.NoError(t, err)
	require.Len(t, workers, 2)
	require.Equal(t, "worker-a", workers[0].Name)
	require.Equal(t, "http://10.0.0.2:39876", workers[0].URL)
	require.Equal(t, 4, workers[1].Capacity)
	require.True(t, workers[1].Cordoned)

	empty, err := ParseWorkers("  ")
	require.NoError(t, err)
	require.Empty(t, empty)

	for name, raw := range map[string]string{
		"not an object":   `["a"]`,
		"empty object":    `{}`,
		"bad name":        `{"bad name":{"url":"http://h:1","token":"` + token + `"}}`,
		"no token":        `{"w":{"url":"http://h:1","token":""}}`,
		"token space":     `{"w":{"url":"http://h:1","token":"a b"}}`,
		"url credentials": `{"w":{"url":"http://u:p@h:1","token":"` + token + `"}}`,
		"url path":        `{"w":{"url":"http://h:1/v1","token":"` + token + `"}}`,
		"url scheme":      `{"w":{"url":"ftp://h:1","token":"` + token + `"}}`,
		"negative":        `{"w":{"url":"http://h:1","token":"` + token + `","capacity":-1}}`,
		"unknown field":   `{"w":{"url":"http://h:1","token":"` + token + `","weight":2}}`,
		"shared url":      `{"a":{"url":"http://h:1","token":"` + token + `"},"b":{"url":"http://h:1","token":"` + token + `"}}`,
	} {
		_, err := ParseWorkers(raw)
		require.Error(t, err, name)
		require.NotContains(t, err.Error(), token, name)
	}
}

func TestAnEmptyFleetHasNoWorkerUntilTheFirstIsReplacedIn(t *testing.T) {
	f := NewEmptyFleet()
	require.Empty(t, f.Names())
	require.NoError(t, f.CheckRuntimeCapabilities(context.Background()), "nothing to refuse")
	require.Error(t, f.Replace(nil), "an empty set is never swapped in")
	require.NoError(t, f.Replace([]Worker{{Name: "worker-a", URL: "http://10.0.0.2:39876", Token: "t-token"}}))
	require.Equal(t, []string{"worker-a"}, f.Names())
}

func TestPlacementCandidatesCarryTheRoomEachRuntimeReportsAskedUnderTheWorkersOwnName(t *testing.T) {
	a := &capacityHost{fakeHost: &fakeHost{}, room: placement.Room{CPUMillis: 4000, TotalCPUMillis: 8000, MemoryBytes: 2 << 30, TotalMemoryBytes: 8 << 30}}
	b := &capacityHost{fakeHost: &fakeHost{}, err: ErrRoomUnknown}
	c := &fakeHost{} // a runtime that has no capacity reading at all
	fleet, err := newFleet([]Worker{{Name: "worker-a", runtime: a}, {Name: "worker-b", runtime: b}, {Name: "worker-c", runtime: c}})
	require.NoError(t, err)
	got := fleet.Workers(context.Background())
	require.Len(t, got, 3)
	require.NotNil(t, got[0].Room)
	require.Equal(t, int64(4000), got[0].Room.CPUMillis)
	require.Equal(t, []string{"worker-a"}, a.asks, "each runtime is asked about its own agent, which is named like the worker")
	require.Nil(t, got[1].Room, "a runtime that cannot say is unknown, not full")
	require.True(t, got[1].Available, "and not unavailable either")
	require.Nil(t, got[2].Room)
}

func TestAWorkerThatIsNotAvailableIsNotAskedForItsRoomAndAFailedReadingNeverMakesItUnavailable(t *testing.T) {
	down := &capacityHost{fakeHost: &fakeHost{probeErr: errors.New("down")}}
	odd := &capacityHost{fakeHost: &fakeHost{}, err: errors.New("anything at all")}
	fleet, err := newFleet([]Worker{{Name: "worker-a", runtime: down}, {Name: "worker-b", runtime: odd}})
	require.NoError(t, err)
	got := fleet.Workers(context.Background())
	require.False(t, got[0].Available)
	require.Empty(t, down.asks)
	require.True(t, got[1].Available)
	require.Nil(t, got[1].Room)
}
