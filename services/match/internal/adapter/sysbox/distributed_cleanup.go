package sysbox

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
)

// A coordinator has no owning host. Sysbox authenticates child stop receipts
// before recording them, and retains that journal after deleting child metadata.
// The consumer checks its binding and completeness; DELETE still performs the
// backend's atomic ownership/admission check. A standalone 404 is never proof.
type distributedCleanupOperation struct {
	ID           string    `json:"id"`
	ParentRunID  string    `json:"parent_run_id"`
	Topology     string    `json:"topology"`
	Revision     string    `json:"revision"`
	Operation    string    `json:"operation"`
	OperationKey string    `json:"operation_key"`
	Target       string    `json:"target"`
	Status       string    `json:"status"`
	Error        string    `json:"error"`
	Fence        int64     `json:"fence"`
	Generation   int64     `json:"generation"`
	Version      int64     `json:"version"`
	CreatedAt    time.Time `json:"created_at"`
	CompletedAt  time.Time `json:"completed_at"`
	Manifest     struct {
		SchemaVersion int `json:"schema_version"`
		Fragments     []struct {
			ID      string `json:"id"`
			AgentID string `json:"agent_id"`
		} `json:"fragments"`
	} `json:"manifest"`
	Tasks []struct {
		FragmentID       string          `json:"fragment_id"`
		FragmentTopology string          `json:"fragment_topology"`
		AgentID          string          `json:"agent_id"`
		RunID            string          `json:"run_id"`
		Operation        string          `json:"operation"`
		Status           string          `json:"status"`
		Error            string          `json:"error"`
		Cleanup          *cleanupReceipt `json:"cleanup"`
		HostCompletion   *struct {
			Receipt  json.RawMessage `json:"receipt"`
			Evidence []byte          `json:"evidence"`
		} `json:"host_completion"`
	} `json:"tasks"`
}

func (c *Client) distributedCleanup(ctx context.Context, topology string) (*distributedCleanupOperation, error) {
	var op distributedCleanupOperation
	if err := c.readCleanupEvidence(ctx, "/v1/topologies/"+topology+"/distributed", &op); err != nil {
		return nil, err
	}
	if op.ID == "" || op.ID != op.ParentRunID || op.Topology != topology || op.Revision == "" || !operationKeyPattern.MatchString(op.OperationKey) || op.Operation != "destroy" || op.Status != "destroyed" || op.Target != "" || op.Error != "" || op.Fence <= 0 || op.Generation <= 0 || op.Version <= 0 || op.CreatedAt.IsZero() || op.CompletedAt.IsZero() || op.CompletedAt.Before(op.CreatedAt) || op.Manifest.SchemaVersion != 1 || len(op.Manifest.Fragments) < 2 || len(op.Tasks) != len(op.Manifest.Fragments) {
		return nil, fmt.Errorf("sysbox: distributed cleanup lacks a complete terminal journal")
	}
	owners := map[string]string{}
	for _, f := range op.Manifest.Fragments {
		if f.ID == "" || f.AgentID == "" || owners[f.ID] != "" {
			return nil, fmt.Errorf("sysbox: invalid cleanup fragment ownership")
		}
		owners[f.ID] = f.AgentID
	}
	seen, runs := map[string]bool{}, map[string]bool{}
	sum := sha256.Sum256([]byte(topology))
	for _, task := range op.Tasks {
		receipt := task.Cleanup
		expected := fmt.Sprintf("m2f-%x-%s", sum[:6], task.FragmentID)
		if seen[task.FragmentID] || task.RunID == "" || runs[task.RunID] || owners[task.FragmentID] == "" || owners[task.FragmentID] != task.AgentID || task.FragmentTopology != expected || task.Operation != "destroy" || task.Status != "ready" || task.Error != "" || !receipt.valid(expected) || receipt.RunID != task.RunID || receipt.AgentID != task.AgentID || receipt.ObservedAt.After(op.CompletedAt) || task.HostCompletion == nil || len(task.HostCompletion.Evidence) == 0 || len(task.HostCompletion.Receipt) <= 2 || string(task.HostCompletion.Receipt) == "null" {
			return nil, fmt.Errorf("sysbox: distributed cleanup child evidence does not match ownership")
		}
		seen[task.FragmentID], runs[task.RunID] = true, true
	}
	return &op, nil
}

func (c *Client) readCleanupEvidence(ctx context.Context, path string, out any) error {
	req, err := c.request(ctx, http.MethodGet, &url.URL{Path: path}, nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return c.statusError(resp, "read distributed cleanup evidence")
	}
	return decodeOperation(resp.Body, out)
}

func (c *Client) inspectDistributedCleanup(ctx context.Context, topology string) error {
	op, err := c.distributedCleanup(ctx, topology)
	if err != nil {
		return err
	}
	observed, err := c.ObserveOperation(ctx, op.ParentRunID, topology, op.OperationKey)
	if err != nil {
		return err
	}
	if observed.State != reconcile.OperationStateSucceeded {
		return fmt.Errorf("sysbox: distributed cleanup parent has not succeeded")
	}
	var placements struct {
		SchemaVersion int               `json:"schema_version"`
		Topology      string            `json:"topology"`
		Placements    []json.RawMessage `json:"placements"`
	}
	if err := c.readCleanupEvidence(ctx, "/v1/topologies/"+topology+"/resource-placements", &placements); err != nil {
		return err
	}
	if placements.SchemaVersion != 1 || placements.Topology != topology || placements.Placements == nil || len(placements.Placements) != 0 {
		return fmt.Errorf("sysbox: distributed resource ownership remains or is unknown")
	}
	return nil
}
