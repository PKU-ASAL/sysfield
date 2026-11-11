package sysbox

import (
	"crypto/sha256"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"github.com/stretchr/testify/require"
	"net/http"
	"testing"
)

func distributedCleanupFixture() (map[string]any, map[string]any) {
	parent := validDestroyRun()
	parent["coordinator"], parent["fence"], parent["agent_id"] = true, 4, ""
	delete(parent, "cleanup")
	fragments, tasks := []any{}, []any{}
	for _, id := range []string{"entry", "internal"} {
		sum := sha256.Sum256([]byte("cf-a"))
		topology, agent, run := fmt.Sprintf("m2f-%x-%s", sum[:6], id), "worker-"+id, "child-"+id
		receipt := validDestroyRun()["cleanup"].(map[string]any)
		receipt["topology"], receipt["agent_id"], receipt["run_id"] = topology, agent, run
		fragments = append(fragments, map[string]any{"id": id, "agent_id": agent})
		tasks = append(tasks, map[string]any{"fragment_id": id, "fragment_topology": topology, "agent_id": agent, "run_id": run, "operation": "destroy", "status": "ready", "cleanup": receipt, "host_completion": map[string]any{"receipt": map[string]any{"receipt_id": "signed-" + id}, "evidence": []byte("authenticated by Sysbox")}})
	}
	op := map[string]any{"id": "run-1", "parent_run_id": "run-1", "topology": "cf-a", "operation": "destroy", "operation_key": "k", "revision": "sha256:revision", "fence": 4, "generation": 1, "version": 8, "status": "destroyed", "created_at": "2026-11-05T00:00:01Z", "completed_at": "2026-11-05T00:02:00Z", "manifest": map[string]any{"schema_version": 1, "fragments": fragments}, "tasks": tasks}
	return parent, op
}

func TestDistributedDestroyRequiresCompleteBoundChildEvidence(t *testing.T) {
	for _, variant := range []string{"valid", "parent", "key", "revision", "fence", "active", "missing child", "duplicate child", "wrong agent", "wrong receipt", "nonempty", "missing proof"} {
		t.Run(variant, func(t *testing.T) {
			parent, op := distributedCleanupFixture()
			tasks := op["tasks"].([]any)
			child := tasks[0].(map[string]any)
			switch variant {
			case "parent":
				op["parent_run_id"] = "old-run"
			case "key":
				op["operation_key"] = "old-key"
			case "revision":
				op["revision"] = "old-revision"
			case "fence":
				op["fence"] = 3
			case "active":
				op["status"] = "running"
			case "missing child":
				op["tasks"] = tasks[:1]
			case "duplicate child":
				op["tasks"] = []any{child, child}
			case "wrong agent":
				child["agent_id"] = "unrelated"
			case "wrong receipt":
				child["cleanup"].(map[string]any)["run_id"] = "old-child"
			case "nonempty":
				child["cleanup"].(map[string]any)["empty"] = false
			case "missing proof":
				delete(child, "host_completion")
			}
			c := protocolClient(t, func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/v1/runs/run-1":
					return protocolResponse(200, jsonBody(t, parent)), nil
				case "/v1/topologies/cf-a/distributed":
					return protocolResponse(200, jsonBody(t, op)), nil
				default:
					return nil, fmt.Errorf("unexpected path %s", r.URL.Path)
				}
			})
			observed, err := c.ObserveOperation(t.Context(), "run-1", "cf-a", "k")
			if variant == "valid" {
				require.NoError(t, err)
				require.Equal(t, reconcile.OperationStateSucceeded, observed.State)
			} else {
				require.Error(t, err)
			}
		})
	}
}

func TestDistributedInspectionRequiresEmptyPlacementAndCurrentParent(t *testing.T) {
	for _, variant := range []string{"valid", "retained placement", "missing placements", "wrong topology", "active parent", "active inspection", "local resource"} {
		t.Run(variant, func(t *testing.T) {
			parent, op := distributedCleanupFixture()
			inspection := validCleanupInspection()
			delete(inspection, "cleanup_receipt")
			inspection["cleanup_receipt_status"] = "missing"
			inspection["state_exists"] = false
			placement := map[string]any{"schema_version": 1, "topology": "cf-a", "placements": []any{}}
			switch variant {
			case "retained placement":
				placement["placements"] = []any{map[string]any{"resource": "sysbox_node.web"}}
			case "missing placements":
				delete(placement, "placements")
			case "wrong topology":
				placement["topology"] = "other"
			case "active parent":
				parent["status"] = "running"
			case "active inspection":
				inspection["active_operations"] = []any{map[string]any{"id": "busy"}}
			case "local resource":
				inspection["resources"] = []any{map[string]any{"name": "retained"}}
			}
			c := protocolClient(t, func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/v1/runs/run-1":
					return protocolResponse(200, jsonBody(t, parent)), nil
				case "/v1/topologies/cf-a/distributed":
					return protocolResponse(200, jsonBody(t, op)), nil
				case "/v1/topologies/cf-a/cleanup-inspection":
					return protocolResponse(200, jsonBody(t, inspection)), nil
				case "/v1/topologies/cf-a/resource-placements":
					return protocolResponse(200, jsonBody(t, placement)), nil
				default:
					return nil, fmt.Errorf("unexpected path %s", r.URL.Path)
				}
			})
			resources, err := c.InspectResources(t.Context(), "cf-a")
			if variant == "valid" {
				require.NoError(t, err)
				require.Empty(t, resources)
			} else {
				require.Error(t, err)
			}
		})
	}
}
