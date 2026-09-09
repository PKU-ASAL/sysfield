package main

import (
	"sync"
	"testing"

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

	// 命中缓存：即使 cyberfieldURL 是无效地址，也不该触发 fetch。
	got, ok := loadSLA("http://127.0.0.1:1", "deadbeef", cache)
	require.True(t, ok)
	require.Equal(t, want, got)
}
