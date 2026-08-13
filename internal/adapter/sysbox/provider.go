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
	if agentID == "" || !safeSegment.MatchString(agentID) {
		return nil, fmt.Errorf("%w: invalid agent ID", ErrPermanent)
	}
	return &Provider{client: client, agentID: agentID}, nil
}

func (p *Provider) Provision(ctx context.Context, req core.ProvisionRequest) (core.ProviderOperation, error) {
	topology := fmt.Sprintf("cf-%s-g%d", req.SandboxID, req.Generation)
	handleValue := providerHandle{Topology: topology, Phase: "create", Digest: req.Revision.Digest}
	handle, handleErr := newHandle(handleValue)
	if handleErr != nil {
		return core.ProviderOperation{}, handleErr
	}
	op := core.ProviderOperation{ExternalID: "provision:" + topology, InstanceKey: topology, Status: core.OperationPending, Handle: handle}
	if req.Generation < 1 || !safeSegment.MatchString(topology) || req.Revision.Provider != "sysbox" || req.Revision.Digest == "" {
		return core.ProviderOperation{}, fmt.Errorf("%w: invalid provision request or unsafe topology name %q", ErrPermanent, topology)
	}

	err := p.client.request(ctx, http.MethodPost, "/v1/topologies", createTopologyRequest{Name: topology, HCL: string(req.Revision.Content())}, nil, true)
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

	var plan storedPlan
	if err := p.client.request(ctx, http.MethodPost, "/v1/topologies/"+topology+"/plans", nil, &plan, true); err != nil {
		return ambiguousOrError(op, "plan", req.Revision.Digest, err)
	}
	if plan.ID == "" || !safeSegment.MatchString(plan.ID) {
		return core.ProviderOperation{}, fmt.Errorf("%w: plan response has invalid id", ErrProtocol)
	}

	var applied applyResponse
	if err := p.client.request(ctx, http.MethodPost, "/v1/topologies/"+topology+"/apply", applyRequest{PlanID: plan.ID, AgentID: p.agentID}, &applied, true); err != nil {
		if errors.Is(err, errAmbiguous) {
			h, _ := newHandle(providerHandle{Topology: topology, PlanID: plan.ID, AgentID: p.agentID, Phase: "apply", Digest: req.Revision.Digest})
			op.Handle = h
			return op, fmt.Errorf("%w: apply mutation outcome unknown: %v", core.ErrAmbiguousOperation, err)
		}
		return core.ProviderOperation{}, err
	}
	if applied.RunID == "" || !safeSegment.MatchString(applied.RunID) {
		return core.ProviderOperation{}, fmt.Errorf("%w: apply response has invalid run_id", ErrProtocol)
	}
	handle, err = newHandle(providerHandle{Topology: topology, RunID: applied.RunID, Phase: "apply", Digest: req.Revision.Digest})
	if err != nil {
		return core.ProviderOperation{}, err
	}
	return core.ProviderOperation{ExternalID: applied.RunID, InstanceKey: topology, Status: core.OperationRunning, Handle: handle}, nil
}

func (p *Provider) ObserveOperation(ctx context.Context, operation core.ProviderOperation) (core.ProviderOperation, error) {
	h, err := decodeHandle(operation.Handle)
	if err != nil || h.Topology == "" || operation.InstanceKey != h.Topology {
		return operation, fmt.Errorf("%w: invalid or mismatched provider handle", ErrPermanent)
	}
	if h.RunID == "" {
		if h.Phase == "apply" && h.PlanID != "" {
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
				h.RunID = matches[0].ID
				resolvedHandle, _ := newHandle(h)
				operation.ExternalID = h.RunID
				operation.Handle = resolvedHandle
				return mapRun(operation, matches[0])
			}
			return operation, fmt.Errorf("%w: apply lookup found %d matching runs", core.ErrAmbiguousOperation, len(matches))
		}
		// A mutation without a returned run ID cannot be proven successful. Confirming
		// topology identity makes a subsequent workflow retry safe, but is not success.
		existing, getErr := p.client.getText(ctx, "/v1/topologies/"+h.Topology+"/hcl")
		if getErr != nil {
			return operation, getErr
		}
		digest := sha256.Sum256(existing)
		if hex.EncodeToString(digest[:]) != h.Digest {
			return operation, fmt.Errorf("%w: %w: ambiguous topology differs", ErrPermanent, ErrTopologyConflict)
		}
		return operation, fmt.Errorf("%w: topology exists but %s outcome lacks external run identity", core.ErrAmbiguousOperation, h.Phase)
	}
	if operation.ExternalID != h.RunID {
		return operation, fmt.Errorf("%w: operation ID does not match handle", ErrPermanent)
	}
	var run runResponse
	if err := p.client.request(ctx, http.MethodGet, "/v1/runs/"+h.RunID, nil, &run, false); err != nil {
		return operation, err
	}
	if run.ID != h.RunID || run.Topology != h.Topology {
		return operation, fmt.Errorf("%w: run identity does not match operation scope", ErrProtocol)
	}
	return mapRun(operation, run)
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

func ambiguousOrError(op core.ProviderOperation, phase, digest string, err error) (core.ProviderOperation, error) {
	if !errors.Is(err, errAmbiguous) {
		return core.ProviderOperation{}, err
	}
	h, _ := newHandle(providerHandle{Topology: op.InstanceKey, Phase: phase, Digest: digest})
	op.Handle = h
	return op, fmt.Errorf("%w: %s mutation outcome unknown: %v", core.ErrAmbiguousOperation, phase, err)
}

func isHTTPConflict(err error) bool {
	var responseErr *responseError
	return errors.As(err, &responseErr) && responseErr.Status == http.StatusConflict
}

var _ core.SandboxProvider = (*Provider)(nil)
