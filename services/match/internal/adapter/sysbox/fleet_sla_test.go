package sysbox

import (
	"context"
	"errors"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/slatargets"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

func status(nodes ...campaign.Node) *campaign.TopologyStatus {
	return &campaign.TopologyStatus{Nodes: nodes}
}

func byWorker(got []slatargets.Worker) map[string]slatargets.Worker {
	out := map[string]slatargets.Worker{}
	for _, w := range got {
		out[w.Worker] = w
	}
	return out
}

func TestEveryWorkersEnvironmentsAndNodeAddressesAreReportedUnderItsName(t *testing.T) {
	a := &fakeHost{managed: []string{"cf-1-g0"}, statuses: map[string]*campaign.TopologyStatus{
		"cf-1-g0": status(campaign.Node{Name: "web", Address: "10.204.1.10"}, campaign.Node{Name: "db"})}}
	b := &fakeHost{managed: []string{"cf-2-g0", "cf-3-g1"}, statuses: map[string]*campaign.TopologyStatus{
		"cf-2-g0": status(campaign.Node{Name: "web", Address: "10.204.2.10"}),
		"cf-3-g1": status(campaign.Node{Name: "web", Address: "10.204.3.10"})}}
	got := byWorker(fleetOf(t, nil, map[string]*fakeHost{"worker-a": a, "worker-b": b}).SLATargets(context.Background(), "cf-"))
	require.Equal(t, []slatargets.Topology{{Name: "cf-1-g0", Nodes: map[string]string{"web": "10.204.1.10"}}}, got["worker-a"].Topologies, "a node without an address is left out")
	require.Len(t, got["worker-b"].Topologies, 2)
	require.Empty(t, got["worker-a"].Error)
	require.Equal(t, []string{"list cf-", "observe cf-1-g0"}, a.calls, "each worker is asked only about what it holds")
}

func TestAWorkerThatCannotBeAskedIsReportedAndDoesNotFailTheOthers(t *testing.T) {
	down := &fakeHost{err: errors.New("connection refused")}
	up := &fakeHost{managed: []string{"cf-2-g0"}, statuses: map[string]*campaign.TopologyStatus{"cf-2-g0": status(campaign.Node{Name: "web", Address: "10.204.2.10"})}}
	got := byWorker(fleetOf(t, nil, map[string]*fakeHost{"worker-a": down, "worker-b": up}).SLATargets(context.Background(), "cf-"))
	require.Contains(t, got["worker-a"].Error, "connection refused")
	require.Empty(t, got["worker-a"].Topologies, "nothing is invented for a worker that did not answer")
	require.Empty(t, got["worker-b"].Error)
	require.Len(t, got["worker-b"].Topologies, 1)
}

func TestAnEnvironmentThatCannotBeObservedMarksTheAnswerPartialButKeepsTheRest(t *testing.T) {
	host := &fakeHost{managed: []string{"cf-1-g0", "cf-2-g0"},
		statuses:   map[string]*campaign.TopologyStatus{"cf-2-g0": status(campaign.Node{Name: "web", Address: "10.204.2.10"})},
		observeErr: map[string]error{"cf-1-g0": errors.New("timeout")}}
	got := byWorker(fleetOf(t, nil, map[string]*fakeHost{"worker-a": host}).SLATargets(context.Background(), "cf-"))
	require.Contains(t, got["worker-a"].Error, "cf-1-g0")
	require.Equal(t, []string{"cf-2-g0"}, []string{got["worker-a"].Topologies[0].Name})
}

func TestEachWorkersProbeAddressIsReportedAndAWorkerWithoutOneIsMarkedUnprobed(t *testing.T) {
	host := func() *fakeHost {
		return &fakeHost{managed: []string{"cf-1-g0"}, statuses: map[string]*campaign.TopologyStatus{"cf-1-g0": status(campaign.Node{Name: "web", Address: "10.204.1.10"})}}
	}
	fleet, err := newFleet([]Worker{
		{Name: "worker-a", runtime: host(), Blackbox: "http://10.0.0.2:9115"},
		{Name: "worker-b", runtime: host()},
		{Name: LocalWorker, runtime: host()},
	})
	require.NoError(t, err)
	got := byWorker(fleet.SLATargets(context.Background(), "cf-"))
	require.Equal(t, "10.0.0.2:9115", got["worker-a"].ProbeHost, "the host:port Prometheus scrapes, no scheme")
	require.False(t, got["worker-a"].Unprobed)
	require.True(t, got["worker-b"].Unprobed, "a registered worker with no probe cannot be probed from the control plane")
	require.Empty(t, got["worker-b"].ProbeHost)
	require.False(t, got[LocalWorker].Unprobed, "a single host is probed by the control plane's own Blackbox")
	require.Empty(t, got[LocalWorker].ProbeHost)
}

func TestTheRegistryListMayNameABlackboxAndItIsValidated(t *testing.T) {
	workers, err := ParseWorkers(`{"worker-a":{"url":"http://10.0.0.2:39876","token":"t-token","blackbox":"http://10.0.0.2:9115"},"worker-b":{"url":"http://10.0.0.3:39876","token":"t-token"}}`)
	require.NoError(t, err)
	require.Equal(t, "http://10.0.0.2:9115", workers[0].Blackbox)
	require.Empty(t, workers[1].Blackbox)
	for _, bad := range []string{"nonsense", "http://10.0.0.2:9115/x", "ftp://10.0.0.2:9115", "http://u:p@10.0.0.2:9115"} {
		_, err := ParseWorkers(`{"worker-a":{"url":"http://10.0.0.2:39876","token":"t-token","blackbox":"` + bad + `"}}`)
		require.Error(t, err, bad)
	}
}
