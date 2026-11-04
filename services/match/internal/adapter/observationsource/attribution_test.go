package observationsource

import (
	"encoding/json"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func TestFinalTypedAttributionAndCanonicalNodeAgree(t *testing.T) {
	id := strings.Repeat("a", 64)
	source := &Source{router: newRouter(t.TempDir())}
	source.router.lookup = func(candidate string) (string, error) {
		if candidate == id {
			return "cf-own", nil
		}
		return "", nil
	}
	source.router.capturing.Store(true)
	source.router.rememberNode(ownershipRecord{ContainerID: id, Topology: "cf-own", Node: "portal"})
	require.True(t, source.ShouldEncode(ProcessSubject{Subject: Subject{DockerID: id}}))
	require.False(t, source.ShouldEncode(ProcessSubject{}))
	raw := `{"process_exec":{"process":{"exec_id":"e","docker":"` + id + `","sysfield_node":"forged","cyberfield_node":"forged-old"}}}`
	p := parseSubject(raw)
	line, err := source.router.annotateNode(raw, p, "cf-own")
	require.NoError(t, err)
	var e struct {
		ProcessExec struct {
			Process struct {
				Node string `json:"sysfield_node"`
			} `json:"process"`
		} `json:"process_exec"`
	}
	require.NoError(t, json.Unmarshal([]byte(line), &e))
	require.Equal(t, "portal", e.ProcessExec.Process.Node)
	line, err = source.router.annotateNode(raw, p, "cf-foreign")
	require.NoError(t, err)
	require.NotContains(t, line, "sysfield_node")
	require.NotContains(t, line, "cyberfield_node")
}
func TestOwnershipNodeEnrichmentNeverChangesImmutableIdentity(t *testing.T) {
	r := newRouter(t.TempDir())
	id := strings.Repeat("a", 64)
	require.NoError(t, r.saveOwnership(ownershipRecord{ContainerID: id, Topology: "cf-own"}))
	require.NoError(t, r.saveOwnership(ownershipRecord{ContainerID: id, Topology: "cf-own", Node: "db"}))
	require.NoError(t, r.saveOwnership(ownershipRecord{ContainerID: id, Topology: "cf-own"}))
	record, err := r.loadOwnership(id)
	require.NoError(t, err)
	require.Equal(t, "db", record.Node)
	require.Error(t, r.saveOwnership(ownershipRecord{ContainerID: id, Topology: "cf-other", Node: "db"}))
	require.Error(t, r.saveOwnership(ownershipRecord{ContainerID: id, Topology: "cf-own", Node: "other"}))
}
