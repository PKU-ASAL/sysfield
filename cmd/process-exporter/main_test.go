package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMatchBinaryBasenameAndArgs(t *testing.T) {
	py := procInfo{Binary: "/usr/bin/python3", Arguments: "/opt/records/records-api.py"}

	// binary by full path
	require.True(t, match(py, process{Binary: "/usr/bin/python3"}))
	// binary by basename (a JVM path is image-specific, "java" is stable)
	require.True(t, match(py, process{Binary: "python3"}))
	require.False(t, match(py, process{Binary: "node"}), "wrong binary must not match")
	// args discriminates scripts under a shared interpreter
	require.True(t, match(py, process{Binary: "python3", Args: "records-api.py"}))
	require.False(t, match(py, process{Binary: "python3", Args: "main.py"}), "wrong args must not match")
	// empty binary never matches (a declaration must name something)
	require.False(t, match(py, process{Binary: ""}))
}

func TestMatchJavaByArgsDiscriminatesLauncher(t *testing.T) {
	jetty := procInfo{Binary: "/usr/local/openjdk-8/bin/java", Arguments: "-server -classpath ... org.eclipse.jetty.runner ..."}
	mvn := procInfo{Binary: "/usr/local/openjdk-8/bin/java", Arguments: "-classpath ... org.apache.maven ..."}

	require.True(t, match(jetty, process{Binary: "java", Args: "jetty"}))
	require.False(t, match(mvn, process{Binary: "java", Args: "jetty"}), "mvn java must not match the jetty key process")
}

func TestObserveTracksExecThenExit(t *testing.T) {
	live := newLiveness()
	cfg := slaConfig{Internal: []internalService{
		{Service: "web-http", Node: "web", Process: process{Binary: "python3", Args: "main.py"}},
	}}
	info := procInfo{Binary: "/usr/bin/python3", Arguments: "main.py"}

	// Nothing observed yet → no series.
	live.observe("cf-camp-team-a-abcdef12-g0", slaConfig{}, true, info)
	require.Empty(t, live.state)

	live.observe("cf-camp-team-a-abcdef12-g0", cfg, true, info)
	require.Equal(t, true, live.state[procKey{topology: "cf-camp-team-a-abcdef12-g0", service: "web-http"}])

	live.observe("cf-camp-team-a-abcdef12-g0", cfg, false, info)
	require.Equal(t, false, live.state[procKey{topology: "cf-camp-team-a-abcdef12-g0", service: "web-http"}])
}

func TestMetricsRendersProcessAlive(t *testing.T) {
	live := newLiveness()
	live.observe("cf-camp-team-a-abcdef12-g0",
		slaConfig{Internal: []internalService{{Service: "web-http", Node: "web", Process: process{Binary: "python3"}}}},
		true, procInfo{Binary: "/usr/bin/python3"})

	rec := httptest.NewRecorder()
	live.metrics(rec, &http.Request{})

	body := rec.Body.String()
	require.Contains(t, body, "# TYPE process_alive gauge")
	require.Contains(t, body, `process_alive{topology="cf-camp-team-a-abcdef12-g0",node="web",service="web-http"} 1`)
	require.NotContains(t, body, "\n\n", "no blank gap between metric lines")
}

func TestTopologyShort(t *testing.T) {
	require.Equal(t, "abcdef12", topologyShort("cf-camp-team-a-abcdef12-g0"))
	require.Equal(t, "", topologyShort("cf-camp-team-a-g0"))
	require.Equal(t, "", topologyShort("sandbox-d517e2f98c1746c8"))
}

func TestObserveIgnoresNonMatchingBinary(t *testing.T) {
	live := newLiveness()
	cfg := slaConfig{Internal: []internalService{{Service: "web-http", Node: "web", Process: process{Binary: "java", Args: "jetty"}}}}

	live.observe("topo", cfg, true, procInfo{Binary: "/usr/bin/python3", Arguments: "main.py"})
	require.Empty(t, live.state, "a python event must not match a java-declared key process")
}
