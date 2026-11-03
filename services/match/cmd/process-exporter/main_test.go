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

func TestObserveRecordsExecAndRemovesOnExit(t *testing.T) {
	live := newLiveness()
	key := procKey{topology: "cf-camp-team-a-abcdef12-g0", service: "web-http"}
	cfg := slaConfig{Internal: []internalService{
		{Service: "web-http", Node: "web", Process: process{Binary: "python3", Args: "main.py"}},
	}}
	info := procInfo{Node: "web", ExecID: "exec-1", Binary: "/usr/bin/python3", Arguments: "main.py"}

	// A non-matching event must not touch state.
	live.observe("cf-camp-team-a-abcdef12-g0", slaConfig{}, true, info)
	require.Empty(t, live.alive)

	live.observe("cf-camp-team-a-abcdef12-g0", cfg, true, info)
	require.Equal(t, []procKey{key}, live.alive[processIdentity{"cf-camp-team-a-abcdef12-g0", "exec-1"}])

	live.observe("cf-camp-team-a-abcdef12-g0", cfg, false, info)
	_, ok := live.alive[processIdentity{"cf-camp-team-a-abcdef12-g0", "exec-1"}]
	require.False(t, ok, "exit must remove the recorded exec_id")
}

func TestObserveMasterSurvivesWorkerExit(t *testing.T) {
	live := newLiveness()
	cfg := slaConfig{Internal: []internalService{
		{Service: "postgres", Node: "postgres", Process: process{Binary: "postgres"}},
	}}

	// postmaster exec, then a backend exec and exit; the postmaster is still up.
	live.observe("topo", cfg, true, procInfo{Node: "postgres", ExecID: "postmaster", Binary: "/usr/lib/postgresql/15/bin/postgres"})
	live.observe("topo", cfg, true, procInfo{Node: "postgres", ExecID: "backend-1", Binary: "/usr/lib/postgresql/15/bin/postgres"})
	live.observe("topo", cfg, false, procInfo{Node: "postgres", ExecID: "backend-1", Binary: "/usr/lib/postgresql/15/bin/postgres"})

	// The master's exec_id is still present → the service is alive.
	require.Equal(t, []procKey{{topology: "topo", service: "postgres"}}, live.alive[processIdentity{"topo", "postmaster"}])
}

func TestMetricsRendersProcessAlive(t *testing.T) {
	live := newLiveness()
	live.observe("cf-camp-team-a-abcdef12-g0",
		slaConfig{Internal: []internalService{{Service: "web-http", Node: "web", Process: process{Binary: "python3"}}}},
		true, procInfo{Node: "web", ExecID: "exec-1", Binary: "/usr/bin/python3"})

	rec := httptest.NewRecorder()
	live.metrics(rec, &http.Request{})

	body := rec.Body.String()
	require.Contains(t, body, "# TYPE process_alive gauge")
	require.Contains(t, body, `process_alive{topology="cf-camp-team-a-abcdef12-g0",node="web",service="web-http"} 1`)
}

func TestMetricsReportsZeroAfterAllExits(t *testing.T) {
	live := newLiveness()
	cfg := slaConfig{Internal: []internalService{{Service: "web-http", Node: "web", Process: process{Binary: "python3"}}}}
	live.observe("topo", cfg, true, procInfo{Node: "web", ExecID: "exec-1", Binary: "/usr/bin/python3"})
	live.observe("topo", cfg, false, procInfo{Node: "web", ExecID: "exec-1", Binary: "/usr/bin/python3"})

	rec := httptest.NewRecorder()
	live.metrics(rec, &http.Request{})
	require.Contains(t, rec.Body.String(), `process_alive{topology="topo",node="web",service="web-http"} 0`)
}

func TestTopologyShort(t *testing.T) {
	require.Equal(t, "abcdef12", topologyShort("cf-camp-team-a-abcdef12-g0"))
	require.Equal(t, "", topologyShort("cf-camp-team-a-g0"))
	require.Equal(t, "", topologyShort("sandbox-d517e2f98c1746c8"))
}

func TestObserveIgnoresNonMatchingBinary(t *testing.T) {
	live := newLiveness()
	cfg := slaConfig{Internal: []internalService{{Service: "web-http", Node: "web", Process: process{Binary: "java", Args: "jetty"}}}}

	live.observe("topo", cfg, true, procInfo{ExecID: "e1", Binary: "/usr/bin/python3", Arguments: "main.py"})
	require.Empty(t, live.alive, "a python event must not match a java-declared key process")
	require.Len(t, live.meta, 1, "every declaration is visible even before its process is observed")
}

func TestSameExecIDIsIsolatedAcrossTopologies(t *testing.T) {
	live := newLiveness()
	cfg := slaConfig{Internal: []internalService{{Service: "web", Process: process{Binary: "java"}}}}
	info := procInfo{ExecID: "shared", Binary: "java"}
	live.observe("cf-a", cfg, true, info)
	live.observe("cf-b", cfg, true, info)
	require.Len(t, live.alive, 2)
	live.observe("cf-a", cfg, false, info)
	require.Len(t, live.alive, 1)
	rec := httptest.NewRecorder()
	live.metrics(rec, &http.Request{})
	require.Contains(t, rec.Body.String(), `topology="cf-b",node="",service="web"} 1`)
}
