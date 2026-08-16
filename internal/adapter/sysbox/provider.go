package sysbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/pku-asal/cyberfield/internal/core"
)

var safeSegment = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

type Provider struct {
	client  *Client
	agentID string
}

func NewProvider(baseURL string, httpClient *http.Client, agentID string) (*Provider, error) {
	client, err := newClient(baseURL, httpClient)
	if err != nil {
		return nil, err
	}
	if agentID != "" && !safeSegment.MatchString(agentID) {
		return nil, fmt.Errorf("%w: invalid agent ID", ErrPermanent)
	}
	return &Provider{client: client, agentID: agentID}, nil
}

func NewAuthenticatedProvider(baseURL string, httpClient *http.Client, agentID, token string) (*Provider, error) {
	if token == "" || strings.ContainsAny(token, "\r\n") {
		return nil, fmt.Errorf("%w: invalid API token", ErrPermanent)
	}
	provider, err := NewProvider(baseURL, httpClient, agentID)
	if err != nil {
		return nil, err
	}
	provider.client.token = token
	provider.client.user = "cyberfield"
	provider.client.roles = "admin"
	return provider, nil
}

func (p *Provider) Provision(ctx context.Context, req core.ProvisionRequest) (core.ProviderOperation, error) {
	topology := fmt.Sprintf("cf-%s-g%d", req.SandboxID, req.Generation)
	if req.Generation < 1 || !safeSegment.MatchString(topology) || req.Revision.Provider != "sysbox" || len(req.Revision.Digest) != 64 {
		return core.ProviderOperation{}, fmt.Errorf("%w: invalid provision request or unsafe topology name %q", ErrPermanent, topology)
	}
	revision := req.Revision.Digest[:12]
	handleValue := providerHandle{Topology: topology, Phase: "create", Digest: req.Revision.Digest, Revision: revision, AgentID: p.agentID}
	handle, handleErr := newHandle(handleValue)
	if handleErr != nil {
		return core.ProviderOperation{}, handleErr
	}
	op := core.ProviderOperation{ExternalID: "provision:" + topology, InstanceKey: topology, Status: core.OperationPending, Handle: handle}
	var created createTopologyResponse
	err := p.client.request(ctx, http.MethodPost, "/v1/topologies", createTopologyRequest{Name: topology, HCL: string(req.Revision.Content())}, &created, true)
	if err != nil {
		if errors.Is(err, errAmbiguous) {
			return op, fmt.Errorf("%w: create topology %q: %v", core.ErrAmbiguousOperation, topology, err)
		}
		if !isHTTPConflict(err) {
			return core.ProviderOperation{}, fmt.Errorf("create topology %q: %w", topology, err)
		}
		existing, getErr := p.client.getText(ctx, "/v1/topologies/"+topology+"/hcl")
		if getErr != nil {
			return core.ProviderOperation{}, fmt.Errorf("verify topology %q conflict: %w", topology, getErr)
		}
		digest := sha256.Sum256(existing)
		if hex.EncodeToString(digest[:]) != req.Revision.Digest {
			return core.ProviderOperation{}, fmt.Errorf("%w: %w: topology %q has different HCL", ErrPermanent, ErrTopologyConflict, topology)
		}
	}
	if err == nil && created.Name != topology {
		return op, fmt.Errorf("%w: create response topology mismatch", core.ErrAmbiguousOperation)
	}
	handle, _ = newHandle(providerHandle{Topology: topology, Phase: "plan", Digest: req.Revision.Digest, Revision: revision, AgentID: p.agentID})
	op.Handle = handle
	return op, nil
}

func (p *Provider) Destroy(ctx context.Context, req core.DestroyRequest) (core.ProviderOperation, error) {
	h, err := decodeHandle(req.ProviderHandle)
	if err != nil || h.Topology == "" || req.Generation < 1 {
		return core.ProviderOperation{}, fmt.Errorf("%w: invalid destroy request", ErrPermanent)
	}
	var response struct {
		RunID string `json:"run_id"`
	}
	if err := p.client.request(ctx, http.MethodPost, "/v1/topologies/"+h.Topology+"/destroy", nil, &response, true); err != nil {
		return core.ProviderOperation{}, fmt.Errorf("destroy topology %q: %w", h.Topology, err)
	}
	if response.RunID == "" || !safeSegment.MatchString(response.RunID) {
		return core.ProviderOperation{}, fmt.Errorf("%w: invalid destroy run id", ErrProtocol)
	}
	destroyHandle, _ := newHandle(providerHandle{Topology: h.Topology, Phase: "destroy", RunID: response.RunID, AgentID: p.agentID})
	return core.ProviderOperation{ExternalID: "destroy:" + h.Topology, InstanceKey: h.Topology, Status: core.OperationRunning, Handle: destroyHandle}, nil
}

func (p *Provider) ObserveOperation(ctx context.Context, operation core.ProviderOperation) (core.ProviderOperation, error) {
	h, err := decodeHandle(operation.Handle)
	if err != nil || h.Topology == "" || operation.InstanceKey != h.Topology {
		return operation, fmt.Errorf("%w: invalid or mismatched provider handle", ErrPermanent)
	}
	switch h.Phase {
	case "destroy":
		var run runResponse
		if err := p.client.request(ctx, http.MethodGet, "/v1/runs/"+h.RunID, nil, &run, false); err != nil {
			return operation, err
		}
		if run.ID != h.RunID || run.Topology != h.Topology {
			return operation, fmt.Errorf("%w: destroy run identity mismatch", ErrProtocol)
		}
		mapped, err := mapRun(operation, run)
		if err != nil || mapped.Status != core.OperationSucceeded {
			return mapped, err
		}
		if err := p.client.request(ctx, http.MethodDelete, "/v1/topologies/"+h.Topology+"?force=true", nil, nil, true); err != nil {
			return mapped, err
		}
		if _, err := p.client.getText(ctx, "/v1/topologies/"+h.Topology+"/hcl"); err == nil {
			return mapped, fmt.Errorf("%w: topology metadata %q still exists after delete", ErrTransient, h.Topology)
		} else {
			var responseErr *responseError
			if !errors.As(err, &responseErr) || responseErr.Status != http.StatusNotFound {
				return mapped, fmt.Errorf("verify deleted topology %q: %w", h.Topology, err)
			}
		}
		return mapped, nil
	case "create":
		return p.resolveCreate(ctx, operation, h)
	case "plan":
		var plan storedPlan
		if err := p.client.request(ctx, http.MethodPost, "/v1/topologies/"+h.Topology+"/plans", nil, &plan, true); err != nil {
			if errors.Is(err, errAmbiguous) {
				h.Phase = "plan_ambiguous"
				operation.Handle, _ = newHandle(h)
				return operation, fmt.Errorf("%w: plan mutation outcome unknown: %v", core.ErrAmbiguousOperation, err)
			}
			return operation, err
		}
		return advancePlan(operation, h, plan)
	case "apply":
		if h.RunID == "" && h.PlanID != "" {
			var applied applyResponse
			if err := p.client.request(ctx, http.MethodPost, "/v1/topologies/"+h.Topology+"/apply", applyRequest{PlanID: h.PlanID, AgentID: h.AgentID}, &applied, true); err != nil {
				if errors.Is(err, errAmbiguous) {
					h.Phase = "apply_ambiguous"
					operation.Handle, _ = newHandle(h)
					return operation, fmt.Errorf("%w: apply mutation outcome unknown: %v", core.ErrAmbiguousOperation, err)
				}
				return operation, err
			}
			if applied.RunID == "" || !safeSegment.MatchString(applied.RunID) {
				return operation, fmt.Errorf("%w: invalid run id", ErrProtocol)
			}
			if h.AgentID != "" && applied.AgentID != h.AgentID {
				return operation, fmt.Errorf("%w: apply response agent mismatch", ErrProtocol)
			}
			if h.AgentID == "" {
				h.AgentID = applied.AgentID
			}
			h.RunID, h.Phase = applied.RunID, "run"
			operation.Status = core.OperationRunning
			operation.Handle, _ = newHandle(h)
			return operation, nil
		}
	case "plan_ambiguous":
		var response plansResponse
		if err := p.client.request(ctx, http.MethodGet, "/v1/topologies/"+h.Topology+"/plans", nil, &response, false); err != nil {
			return operation, err
		}
		matches := []storedPlan{}
		for _, plan := range response.Plans {
			if plan.Revision == h.Revision && plan.Fingerprint.ConfigSHA256 == h.Digest {
				matches = append(matches, plan)
			}
		}
		if len(matches) == 0 {
			h.Phase = "plan"
			operation.Handle, _ = newHandle(h)
			return operation, nil
		}
		if len(matches) > 1 {
			return operation, fmt.Errorf("%w: %w: plan lookup found multiple matches", ErrPermanent, core.ErrConflict)
		}
		return advancePlan(operation, h, matches[0])
	case "apply_ambiguous":
		if h.PlanID != "" {
			var response runsResponse
			path := "/v1/runs?topology=" + h.Topology
			if getErr := p.client.request(ctx, http.MethodGet, path, nil, &response, false); getErr != nil {
				return operation, getErr
			}
			matches := make([]runResponse, 0, 1)
			for _, run := range response.Runs {
				if run.Topology == h.Topology && run.PlanID == h.PlanID && (h.AgentID == "" || run.AgentID == h.AgentID) {
					matches = append(matches, run)
				}
			}
			if len(matches) == 1 && matches[0].ID != "" && safeSegment.MatchString(matches[0].ID) {
				h.RunID, h.Phase = matches[0].ID, "run"
				if h.AgentID == "" {
					h.AgentID = matches[0].AgentID
				}
				operation.Handle, _ = newHandle(h)
				return mapRun(operation, matches[0])
			}
			return operation, fmt.Errorf("%w: apply lookup found %d matching runs", core.ErrAmbiguousOperation, len(matches))
		}
	case "run", "":
		// Observe the persisted external run below.
	default:
		return operation, fmt.Errorf("%w: unknown phase %q", ErrProtocol, h.Phase)
	}
	var run runResponse
	if err := p.client.request(ctx, http.MethodGet, "/v1/runs/"+h.RunID, nil, &run, false); err != nil {
		return operation, err
	}
	if run.ID != h.RunID || run.Topology != h.Topology {
		return operation, fmt.Errorf("%w: run identity does not match operation scope", ErrProtocol)
	}
	if h.PlanID != "" && run.PlanID != h.PlanID {
		return operation, fmt.Errorf("%w: run plan identity mismatch", ErrProtocol)
	}
	if h.AgentID != "" && run.AgentID != h.AgentID {
		return operation, fmt.Errorf("%w: run agent identity mismatch", ErrProtocol)
	}
	return mapRun(operation, run)
}

func (p *Provider) resolveCreate(ctx context.Context, operation core.ProviderOperation, h providerHandle) (core.ProviderOperation, error) {
	existing, err := p.client.getText(ctx, "/v1/topologies/"+h.Topology+"/hcl")
	if err != nil {
		var responseErr *responseError
		if errors.As(err, &responseErr) && responseErr.Status == http.StatusNotFound {
			h.Phase = "create"
			operation.Handle, _ = newHandle(h)
			return operation, nil
		}
		return operation, err
	}
	digest := sha256.Sum256(existing)
	if hex.EncodeToString(digest[:]) != h.Digest {
		return operation, fmt.Errorf("%w: %w: topology differs", ErrPermanent, ErrTopologyConflict)
	}
	h.Phase = "plan"
	operation.Handle, _ = newHandle(h)
	return operation, nil
}

func advancePlan(operation core.ProviderOperation, h providerHandle, plan storedPlan) (core.ProviderOperation, error) {
	if plan.ID == "" || !safeSegment.MatchString(plan.ID) || plan.Revision != h.Revision || plan.Fingerprint.ConfigSHA256 != h.Digest {
		return operation, fmt.Errorf("%w: plan identity mismatch", ErrProtocol)
	}
	h.PlanID, h.Phase = plan.ID, "apply"
	operation.Handle, _ = newHandle(h)
	return operation, nil
}

func mapRun(operation core.ProviderOperation, run runResponse) (core.ProviderOperation, error) {
	switch run.Status {
	case "queued":
		operation.Status = core.OperationPending
	case "assigned", "running":
		operation.Status = core.OperationRunning
	case "done":
		operation.Status = core.OperationSucceeded
	case "failed", "cancelled":
		operation.Status = core.OperationFailed
		operation.Error = run.Error
		if operation.Error == "" {
			operation.Error = "sysbox run " + run.Status
		}
	default:
		return operation, fmt.Errorf("%w: unknown run status %q", ErrProtocol, run.Status)
	}
	return operation, nil
}

func (p *Provider) Health(ctx context.Context, handle core.ProviderHandle) (core.HealthObservation, error) {
	h, err := decodeHandle(handle)
	if err != nil || h.Topology == "" {
		return core.HealthObservation{}, fmt.Errorf("%w: invalid provider handle", ErrPermanent)
	}
	var response healthResponse
	if err := p.client.request(ctx, http.MethodGet, "/v1/topologies/"+h.Topology+"/health", nil, &response, false); err != nil {
		return core.HealthObservation{}, err
	}
	observation := core.HealthObservation{ObservedAt: time.Now().UTC(), Details: response.Status}
	switch response.Status {
	case "healthy":
		observation.Status = core.HealthHealthy
	case "drifted":
		observation.Status = core.HealthUnhealthy
	case "unknown":
		observation.Status = core.HealthUnknown
	default:
		return core.HealthObservation{}, fmt.Errorf("%w: unknown health status %q", ErrProtocol, response.Status)
	}
	return observation, nil
}

func newHandle(value providerHandle) (core.ProviderHandle, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return core.ProviderHandle{}, fmt.Errorf("%w: encode handle: %v", ErrProtocol, err)
	}
	return core.NewProviderHandle(raw)
}

func decodeHandle(handle core.ProviderHandle) (providerHandle, error) {
	var value providerHandle
	if !handle.Valid() || json.Unmarshal(handle.RawMessage(), &value) != nil || !safeSegment.MatchString(value.Topology) {
		return providerHandle{}, core.ErrInvalidProviderHandle
	}
	return value, nil
}

func isHTTPConflict(err error) bool {
	var responseErr *responseError
	return errors.As(err, &responseErr) && responseErr.Status == http.StatusConflict
}

var _ core.SandboxProvider = (*Provider)(nil)
