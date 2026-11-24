package main

import (
	"encoding/json"
	"sync"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/slatargets"
	"github.com/stretchr/testify/require"
)

func TestTopologyShortExtractsEightHexBeforeGeneration(t *testing.T) {
	require.Equal(t, "abcdef12", topologyShort("cf-camp-team-a-abcdef12-g0"))
	require.Equal(t, "abcdef12", topologyShort("cf-camp-team-a-abcdef12-g3"))
}

func TestTopologyShortEmptyOnUnparseableName(t *testing.T) {
	require.Equal(t, "", topologyShort("cf-camp-team-a-g0"), "no short segment")
	require.Equal(t, "", topologyShort("sandbox-d517e2f98c1746c8"), "no -g generation suffix")
	require.Equal(t, "", topologyShort("cf-camp-team-a-xyz-g0"), "short must be 8 hex")
}

func TestParseSLAReadsExternalAndInternal(t *testing.T) {
	cfg, err := parseSLA([]byte(`
sla:
  external:
    - service: web-http
      node: web
      probe: {type: http, port: 8080, path: "/"}
  internal:
    - service: web-http
      node: web
      process: {binary: "/usr/bin/python3", args: "main.py"}
`))
	require.NoError(t, err)
	require.Len(t, cfg.External, 1)
	require.Equal(t, "web-http", cfg.External[0].Service)
	require.Equal(t, 8080, cfg.External[0].Probe.Port)

	require.Len(t, cfg.Internal, 1)
	require.Equal(t, "/usr/bin/python3", cfg.Internal[0].Process.Binary)
	require.Equal(t, "main.py", cfg.Internal[0].Process.Args)
}

func TestLoadSLAUsesCache(t *testing.T) {
	cache := &sync.Map{}
	want := slaConfig{External: []externalService{{Service: "web-http", Node: "web"}}}
	cache.Store("deadbeef", want)

	// 命中缓存：即使 sysfieldURL 是无效地址，也不该触发 fetch。
	got, ok := loadSLA("http://127.0.0.1:1", "deadbeef", cache)
	require.True(t, ok)
	require.Equal(t, want, got)
}

func sla(node string, port int) func(string) (slaConfig, bool) {
	return func(string) (slaConfig, bool) {
		return slaConfig{External: []externalService{{Service: "web-http", Node: node, Probe: probe{Type: "http", Port: port}}}}, true
	}
}

func TestEveryTargetCarriesTheWorkerThatHoldsTheEnvironment(t *testing.T) {
	got := collect([]slatargets.Worker{
		{Worker: "worker-a", Topologies: []slatargets.Topology{{Name: "cf-c-t-abcdef12-g0", Nodes: map[string]string{"web": "10.204.1.10"}}}},
		{Worker: "worker-b", Topologies: []slatargets.Topology{{Name: "cf-c-u-abcdef12-g0", Nodes: map[string]string{"web": "10.204.2.10"}}}},
	}, sla("web", 8080))
	require.Len(t, got, 2)
	require.Equal(t, []string{"10.204.1.10:8080"}, got[0].Targets)
	require.Equal(t, "worker-a", got[0].Labels["worker"])
	require.Equal(t, "worker-b", got[1].Labels["worker"])
	require.Equal(t, "cf-c-u-abcdef12-g0", got[1].Labels["topology"])
}

func TestAWorkerThatCouldNotBeAskedDoesNotRemoveTheOthersTargets(t *testing.T) {
	got := collect([]slatargets.Worker{
		{Worker: "worker-a", Error: "list topologies: connection refused", Topologies: []slatargets.Topology{}},
		{Worker: "worker-b", Topologies: []slatargets.Topology{{Name: "cf-c-u-abcdef12-g0", Nodes: map[string]string{"web": "10.204.2.10"}}}},
	}, sla("web", 8080))
	require.Len(t, got, 1)
	require.Equal(t, "worker-b", got[0].Labels["worker"])
}

func TestATopologyWithoutTheDeclaredNodeOrAScenarioIsSkippedAndNoWorkersGivesAnEmptyListNotNull(t *testing.T) {
	require.Empty(t, collect([]slatargets.Worker{{Worker: "worker-a", Topologies: []slatargets.Topology{{Name: "cf-c-t-abcdef12-g0", Nodes: map[string]string{"db": "10.204.1.11"}}}}}, sla("web", 8080)))
	require.Empty(t, collect([]slatargets.Worker{{Worker: "worker-a", Topologies: []slatargets.Topology{{Name: "cf-c-t-abcdef12-g0", Nodes: map[string]string{"web": "10.204.1.10"}}}}},
		func(string) (slaConfig, bool) { return slaConfig{}, false }))
	b, _ := json.Marshal(collect(nil, sla("web", 8080)))
	require.Equal(t, "[]", string(b), "Prometheus reads null as a broken response")
}

func TestTheMetricsNameEveryWorkerAndWhichOnesCouldNotBeAsked(t *testing.T) {
	e := &workerErrors{}
	e.record([]slatargets.Worker{{Worker: "worker-b", Error: "x"}, {Worker: "worker-a"}})
	out := e.render()
	require.Contains(t, out, `sla_collector_worker_error{worker="worker-a"} 0`)
	require.Contains(t, out, `sla_collector_worker_error{worker="worker-b"} 1`)
}

func TestATargetCarriesItsWorkersProbeHostAndAnUnprobedWorkersTargetsAreLeftOut(t *testing.T) {
	cfg := func(string) (slaConfig, bool) {
		return slaConfig{External: []externalService{{Service: "web", Node: "web", Probe: probe{Port: 80}}}}, true
	}
	workers := []slatargets.Worker{
		{Worker: "worker-a", ProbeHost: "10.0.0.2:9115", Topologies: []slatargets.Topology{{Name: "cf-camp-team-1a2b3c4d-g0", Nodes: map[string]string{"web": "10.204.1.10"}}}},
		{Worker: "worker-b", Unprobed: true, Topologies: []slatargets.Topology{{Name: "cf-camp-team-5e6f7a8b-g0", Nodes: map[string]string{"web": "10.204.2.10"}}}},
		{Worker: "local", Topologies: []slatargets.Topology{{Name: "cf-camp-team-9c0d1e2f-g0", Nodes: map[string]string{"web": "10.204.3.10"}}}},
	}
	got := collect(workers, cfg)
	require.Len(t, got, 2, "worker-b cannot be probed from here and is not pretended to be")
	byWorker := map[string]sdTarget{}
	for _, target := range got {
		byWorker[target.Labels["worker"]] = target
	}
	require.Equal(t, "10.0.0.2:9115", byWorker["worker-a"].Labels["__meta_sysfield_probe_host"])
	_, has := byWorker["local"].Labels["__meta_sysfield_probe_host"]
	require.False(t, has, "a single host keeps Prometheus's own default Blackbox")
}

func TestTheMetricsSayWhichWorkersHaveNoProbe(t *testing.T) {
	state := &workerErrors{}
	state.record([]slatargets.Worker{{Worker: "worker-a", ProbeHost: "10.0.0.2:9115"}, {Worker: "worker-b", Unprobed: true}})
	out := state.render()
	require.Contains(t, out, `sla_collector_worker_unprobed{worker="worker-b"} 1`)
	require.Contains(t, out, `sla_collector_worker_unprobed{worker="worker-a"} 0`)
}
