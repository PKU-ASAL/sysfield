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

	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

var (
	safeSegment      = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	safeOperationKey = regexp.MustCompile(`^[A-Za-z0-9:_-]{1,128}$`)
)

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

func (p *Provider) Provision(ctx context.Context, req sandbox.ProvisionRequest) (sandbox.ProviderOperation, error) {
	op, err := p.PrepareProvision(req)
	if err != nil {
		return sandbox.ProviderOperation{}, err
	}
	h, err := decodeHandle(op.Handle)
	if err != nil {
		return sandbox.ProviderOperation{}, fmt.Errorf("%w: invalid prepared provision identity", ErrPermanent)
	}
	topology := h.Topology
	revision := h.Revision

	var created createTopologyResponse
	err = p.client.request(ctx, http.MethodPost, "/v1/topologies", createTopologyRequest{Name: topology, HCL: string(req.Revision.Content())}, &created, true)
	if err != nil {
		if errors.Is(err, errAmbiguous) {
			return op, fmt.Errorf("%w: create topology %q: %v", sandbox.ErrAmbiguousOperation, topology, err)
		}
		if !isHTTPConflict(err) {
			return sandbox.ProviderOperation{}, fmt.Errorf("create topology %q: %w", topology, err)
		}
		existing, getErr := p.client.getText(ctx, "/v1/topologies/"+topology+"/hcl")
		if getErr != nil {
			return sandbox.ProviderOperation{}, fmt.Errorf("verify topology %q conflict: %w", topology, getErr)
		}
		digest := sha256.Sum256(existing)
		if hex.EncodeToString(digest[:]) != req.Revision.Digest {
			return sandbox.ProviderOperation{}, fmt.Errorf("%w: %w: topology %q has different HCL", ErrPermanent, ErrTopologyConflict, topology)
		}
	}
	if err == nil && created.Name != topology {
		return op, fmt.Errorf("%w: create response topology mismatch", sandbox.ErrAmbiguousOperation)
	}
	handle, _ := newHandle(providerHandle{Topology: topology, Phase: "plan", Digest: req.Revision.Digest, Revision: revision, AgentID: p.agentID})
	op.Handle = handle
	return op, nil
}

func (p *Provider) PrepareProvision(req sandbox.ProvisionRequest) (sandbox.ProviderOperation, error) {
	topology := fmt.Sprintf("cf-%s-g%d", req.SandboxID, req.Generation)
	if req.Generation < 1 || !safeSegment.MatchString(topology) || req.Revision.Provider != "sysbox" || len(req.Revision.Digest) != 64 {
		return sandbox.ProviderOperation{}, fmt.Errorf("%w: invalid provision request or unsafe topology name %q", ErrPermanent, topology)
	}
	revision := req.Revision.Digest[:12]
	handleValue := providerHandle{Topology: topology, Phase: "create", Digest: req.Revision.Digest, Revision: revision, AgentID: p.agentID}
	handle, handleErr := newHandle(handleValue)
	if handleErr != nil {
		return sandbox.ProviderOperation{}, handleErr
	}
	op := sandbox.ProviderOperation{ExternalID: "provision:" + topology, InstanceKey: topology, Status: sandbox.OperationPending, Handle: handle}
	return op, nil
}

func (p *Provider) PrepareDestroy(req sandbox.DestroyRequest) (sandbox.ProviderOperation, error) {
	h, err := decodeHandle(req.ProviderHandle)
	if err != nil || h.Topology == "" || req.Generation < 1 {
		return sandbox.ProviderOperation{}, fmt.Errorf("%w: invalid destroy request", ErrPermanent)
	}
	if providerHandleIsMetadataOnly(h) {
		h.Phase = "destroy_metadata_prepared"
	} else {
		h.Phase = "destroy_prepared"
	}
	h.RunID = ""
	h.PlanID = ""
	h.OperationKey = destroyOperationKey(h.Topology, req.Generation)
	handle, err := newHandle(h)
	if err != nil {
		return sandbox.ProviderOperation{}, err
	}
	return sandbox.ProviderOperation{
		ExternalID:  h.OperationKey,
		InstanceKey: h.Topology,
		Status:      sandbox.OperationPending,
		Handle:      handle,
	}, nil
}

func destroyOperationKey(topology string, generation int64) string {
	readable := fmt.Sprintf("destroy:%s:g%d", topology, generation)
	if len(readable) <= 128 {
		return readable
	}
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d", topology, generation)))
	return "destroy:" + hex.EncodeToString(digest[:])
}

func (p *Provider) Destroy(ctx context.Context, req sandbox.DestroyRequest) (sandbox.ProviderOperation, error) {
	h, err := decodeHandle(req.ProviderHandle)
	if err != nil || h.Topology == "" || req.Generation < 1 {
		return sandbox.ProviderOperation{}, fmt.Errorf("%w: invalid destroy request", ErrPermanent)
	}
	operationKey := h.OperationKey
	if operationKey == "" {
		operationKey = destroyOperationKey(h.Topology, req.Generation)
		h.OperationKey = operationKey
	}
	if !safeOperationKey.MatchString(operationKey) {
		return sandbox.ProviderOperation{}, fmt.Errorf("%w: invalid destroy operation key", ErrPermanent)
	}
	if providerHandleIsMetadataOnly(h) {
		if err := p.deleteTopologyMetadata(ctx, h.Topology); err != nil {
			return sandbox.ProviderOperation{}, err
		}
		h.Phase = "destroy_metadata"
		destroyHandle, _ := newHandle(h)
		return sandbox.ProviderOperation{ExternalID: operationKey, InstanceKey: h.Topology, Status: sandbox.OperationSucceeded, Handle: destroyHandle}, nil
	}
	var response struct {
		RunID string `json:"run_id"`
	}
	headers := http.Header{"Idempotency-Key": []string{operationKey}}
	if err := p.client.requestWithHeaders(ctx, http.MethodPost, "/v1/topologies/"+h.Topology+"/destroy", nil, &response, true, headers); err != nil {
		if errors.Is(err, errAmbiguous) {
			h.Phase = "destroy_ambiguous"
			h.AgentID = p.agentID
			h.RunID = ""
			ambiguousHandle, _ := newHandle(h)
			op := sandbox.ProviderOperation{ExternalID: operationKey, InstanceKey: h.Topology, Status: sandbox.OperationPending, Handle: ambiguousHandle}
			return op, fmt.Errorf("%w: destroy topology %q outcome unknown: %v", sandbox.ErrAmbiguousOperation, h.Topology, err)
		}
		return sandbox.ProviderOperation{}, fmt.Errorf("destroy topology %q: %w", h.Topology, err)
	}
	if response.RunID == "" || !safeSegment.MatchString(response.RunID) {
		return sandbox.ProviderOperation{}, fmt.Errorf("%w: invalid destroy run id", ErrProtocol)
	}
	h.Phase = "destroy"
	h.RunID = response.RunID
	h.AgentID = p.agentID
	destroyHandle, _ := newHandle(h)
	return sandbox.ProviderOperation{ExternalID: operationKey, InstanceKey: h.Topology, Status: sandbox.OperationRunning, Handle: destroyHandle}, nil
}

func providerHandleIsMetadataOnly(handle providerHandle) bool {
	switch handle.Phase {
	case "create", "plan", "plan_ambiguous":
		return true
	default:
		return false
	}
}

func (p *Provider) deleteTopologyMetadata(ctx context.Context, topology string) error {
	err := p.client.request(ctx, http.MethodDelete, "/v1/topologies/"+topology, nil, nil, true)
	if err != nil {
		var responseErr *responseError
		if !errors.As(err, &responseErr) || responseErr.Status != http.StatusNotFound {
			return fmt.Errorf("delete topology metadata %q: %w", topology, err)
		}
	}
	if _, err := p.client.getText(ctx, "/v1/topologies/"+topology+"/hcl"); err == nil {
		return fmt.Errorf("%w: topology metadata %q still exists after delete", ErrTransient, topology)
	} else {
		var responseErr *responseError
		if !errors.As(err, &responseErr) || responseErr.Status != http.StatusNotFound {
			return fmt.Errorf("verify deleted topology %q: %w", topology, err)
		}
	}
	return nil
}

func (p *Provider) ObserveOperation(ctx context.Context, operation sandbox.ProviderOperation) (sandbox.ProviderOperation, error) {
	h, err := decodeHandle(operation.Handle)
	if err != nil || h.Topology == "" || operation.InstanceKey != h.Topology {
		return operation, fmt.Errorf("%w: invalid or mismatched provider handle", ErrPermanent)
	}
	if h.OperationKey != "" && (operation.ExternalID != h.OperationKey || !safeOperationKey.MatchString(h.OperationKey)) {
		return operation, fmt.Errorf("%w: destroy operation identity mismatch", ErrProtocol)
	}
	switch h.Phase {
	case "destroy_metadata_prepared":
		if err := p.deleteTopologyMetadata(ctx, h.Topology); err != nil {
			return operation, err
		}
		h.Phase = "destroy_metadata"
		operation.Handle, _ = newHandle(h)
		operation.Status = sandbox.OperationSucceeded
		return operation, nil
	case "destroy_prepared":
		return p.reconcileAmbiguousDestroy(ctx, operation, h, false)
	case "destroy":
		var run runResponse
		if err := p.client.request(ctx, http.MethodGet, "/v1/runs/"+h.RunID, nil, &run, false); err != nil {
			return operation, err
		}
		if run.ID != h.RunID || run.Topology != h.Topology {
			return operation, fmt.Errorf("%w: destroy run identity mismatch", ErrProtocol)
		}
		mapped, err := mapRun(operation, run)
		if err != nil || mapped.Status != sandbox.OperationSucceeded {
			return mapped, err
		}
		if err := p.deleteTopologyMetadata(ctx, h.Topology); err != nil {
			mapped.Status = operation.Status
			return mapped, err
		}
		return mapped, nil
	case "destroy_ambiguous":
		return p.reconcileAmbiguousDestroy(ctx, operation, h, false)
	case "destroy_ambiguous_confirmed_absent":
		return p.reconcileAmbiguousDestroy(ctx, operation, h, true)
	case "create":
		return p.resolveCreate(ctx, operation, h)
	case "plan":
		if err := p.confirmTopologyPresent(ctx, h.Topology); err != nil {
			return operation, err
		}
		var plan storedPlan
		if err := p.client.request(ctx, http.MethodPost, "/v1/topologies/"+h.Topology+"/plans", nil, &plan, true); err != nil {
			if errors.Is(err, errAmbiguous) {
				h.Phase = "plan_ambiguous"
				operation.Handle, _ = newHandle(h)
				return operation, fmt.Errorf("%w: plan mutation outcome unknown: %v", sandbox.ErrAmbiguousOperation, err)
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
					return operation, fmt.Errorf("%w: apply mutation outcome unknown: %v", sandbox.ErrAmbiguousOperation, err)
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
			operation.Status = sandbox.OperationRunning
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
			return operation, fmt.Errorf("%w: %w: plan lookup found multiple matches", ErrPermanent, sandbox.ErrConflict)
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
			return operation, fmt.Errorf("%w: apply lookup found %d matching runs", sandbox.ErrAmbiguousOperation, len(matches))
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

func (p *Provider) confirmTopologyPresent(ctx context.Context, topology string) error {
	if _, err := p.client.getText(ctx, "/v1/topologies/"+topology+"/hcl"); err != nil {
		var responseErr *responseError
		if errors.As(err, &responseErr) && responseErr.Status == http.StatusNotFound {
			return sandbox.ErrProviderOperationNotFound
		}
		return err
	}
	return nil
}

func (p *Provider) reconcileAmbiguousDestroy(ctx context.Context, operation sandbox.ProviderOperation, h providerHandle, retryConfirmed bool) (sandbox.ProviderOperation, error) {
	var response runsResponse
	if err := p.client.request(ctx, http.MethodGet, "/v1/runs?topology="+h.Topology, nil, &response, false); err != nil {
		return operation, err
	}
	matches := make([]runResponse, 0, 1)
	for _, run := range response.Runs {
		identityMatches := h.OperationKey == "" || run.OperationKey == h.OperationKey
		if run.Topology == h.Topology && (run.Op == "destroy" || run.Operation == "destroy") && (h.AgentID == "" || run.AgentID == h.AgentID) && identityMatches {
			matches = append(matches, run)
		}
	}
	if len(matches) == 0 {
		if retryConfirmed {
			return p.Destroy(ctx, sandbox.DestroyRequest{SandboxID: h.Topology, ProviderHandle: operation.Handle, Generation: 1})
		}
		h.Phase = "destroy_ambiguous_confirmed_absent"
		operation.Handle, _ = newHandle(h)
		return operation, fmt.Errorf("%w: destroy run not visible after ambiguous request", sandbox.ErrProviderTransient)
	}
	if len(matches) != 1 || matches[0].ID == "" || !safeSegment.MatchString(matches[0].ID) {
		return operation, fmt.Errorf("%w: destroy lookup found %d matching runs", sandbox.ErrAmbiguousOperation, len(matches))
	}
	h.RunID, h.Phase = matches[0].ID, "destroy"
	operation.Handle, _ = newHandle(h)
	mapped, err := mapRun(operation, matches[0])
	if err != nil || mapped.Status != sandbox.OperationSucceeded {
		return mapped, err
	}
	if err := p.deleteTopologyMetadata(ctx, h.Topology); err != nil {
		mapped.Status = operation.Status
		return mapped, err
	}
	return mapped, nil
}

func (p *Provider) resolveCreate(ctx context.Context, operation sandbox.ProviderOperation, h providerHandle) (sandbox.ProviderOperation, error) {
	existing, err := p.client.getText(ctx, "/v1/topologies/"+h.Topology+"/hcl")
	if err != nil {
		var responseErr *responseError
		if errors.As(err, &responseErr) && responseErr.Status == http.StatusNotFound {
			return operation, sandbox.ErrProviderOperationNotFound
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

func advancePlan(operation sandbox.ProviderOperation, h providerHandle, plan storedPlan) (sandbox.ProviderOperation, error) {
	if plan.ID == "" || !safeSegment.MatchString(plan.ID) || plan.Revision != h.Revision || plan.Fingerprint.ConfigSHA256 != h.Digest {
		return operation, fmt.Errorf("%w: plan identity mismatch", ErrProtocol)
	}
	h.PlanID, h.Phase = plan.ID, "apply"
	operation.Handle, _ = newHandle(h)
	return operation, nil
}

func mapRun(operation sandbox.ProviderOperation, run runResponse) (sandbox.ProviderOperation, error) {
	switch run.Status {
	case "queued":
		operation.Status = sandbox.OperationPending
	case "assigned", "running":
		operation.Status = sandbox.OperationRunning
	case "done":
		operation.Status = sandbox.OperationSucceeded
	case "failed", "cancelled":
		operation.Status = sandbox.OperationFailed
		operation.Error = run.Error
		if operation.Error == "" {
			operation.Error = "sysbox run " + run.Status
		}
	default:
		return operation, fmt.Errorf("%w: unknown run status %q", ErrProtocol, run.Status)
	}
	return operation, nil
}

func (p *Provider) Health(ctx context.Context, handle sandbox.ProviderHandle) (sandbox.HealthObservation, error) {
	h, err := decodeHandle(handle)
	if err != nil || h.Topology == "" {
		return sandbox.HealthObservation{}, fmt.Errorf("%w: invalid provider handle", ErrPermanent)
	}
	var response healthResponse
	if err := p.client.request(ctx, http.MethodGet, "/v1/topologies/"+h.Topology+"/health", nil, &response, false); err != nil {
		return sandbox.HealthObservation{}, err
	}
	observation := sandbox.HealthObservation{ObservedAt: time.Now().UTC(), Details: response.Status}
	switch response.Status {
	case "healthy":
		observation.Status = sandbox.HealthHealthy
	case "drifted":
		observation.Status = sandbox.HealthUnhealthy
	case "unknown":
		observation.Status = sandbox.HealthUnknown
	default:
		return sandbox.HealthObservation{}, fmt.Errorf("%w: unknown health status %q", ErrProtocol, response.Status)
	}
	return observation, nil
}

func newHandle(value providerHandle) (sandbox.ProviderHandle, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return sandbox.ProviderHandle{}, fmt.Errorf("%w: encode handle: %v", ErrProtocol, err)
	}
	return sandbox.NewProviderHandle(raw)
}

func decodeHandle(handle sandbox.ProviderHandle) (providerHandle, error) {
	var value providerHandle
	if !handle.Valid() || json.Unmarshal(handle.RawMessage(), &value) != nil || !safeSegment.MatchString(value.Topology) {
		return providerHandle{}, sandbox.ErrInvalidProviderHandle
	}
	return value, nil
}

func isHTTPConflict(err error) bool {
	var responseErr *responseError
	return errors.As(err, &responseErr) && responseErr.Status == http.StatusConflict
}

var _ sandbox.SandboxProvider = (*Provider)(nil)
