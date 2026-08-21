package sysbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type EvaluationResult struct {
	ConfigDigest       string
	Decision           string
	PlanValid          bool
	PlanApplicable     bool
	EnvelopeComplete   bool
	AgentID            string
	CapabilitiesReady  bool
	Capabilities       []string
	RequiredCPU        int64
	PhysicalCPU        int64
	CPUOvercommitRatio int64
	AvailableCPU       int64
	RequiredMemory     int64
	AvailableMemory    int64
	RequiredDisk       int64
	AvailableDisk      int64
	RequiredArtifact   int64
	AvailableArtifact  int64
	GuestExecAt        time.Time
	GuestFileAt        time.Time
}

type EvaluationClient struct {
	client  *Client
	agentID string
}

func NewEvaluationClient(baseURL string, httpClient *http.Client, token, agentID string) (*EvaluationClient, error) {
	if token == "" || strings.ContainsAny(token, "\r\n") || !safeSegment.MatchString(agentID) {
		return nil, fmt.Errorf("%w: invalid evaluation client configuration", ErrProtocol)
	}
	client, err := newClient(baseURL, httpClient)
	if err != nil {
		return nil, err
	}
	client.token = token
	client.user = "cyberfield"
	client.roles = "admin"
	return &EvaluationClient{client: client, agentID: agentID}, nil
}

func (c *EvaluationClient) Evaluate(ctx context.Context, hcl string) (EvaluationResult, error) {
	if c == nil || c.client == nil || hcl == "" {
		return EvaluationResult{}, fmt.Errorf("%w: invalid evaluation request", ErrProtocol)
	}
	digestBytes := sha256.Sum256([]byte(hcl))
	digest := hex.EncodeToString(digestBytes[:])
	request := struct {
		SchemaVersion    int    `json:"schema_version"`
		HCL              string `json:"hcl"`
		ConfigSHA256     string `json:"config_sha256"`
		PreferredAgentID string `json:"preferred_agent_id"`
	}{SchemaVersion: 1, HCL: hcl, ConfigSHA256: digest, PreferredAgentID: c.agentID}
	var response struct {
		SchemaVersion int    `json:"schema_version"`
		ConfigSHA256  string `json:"config_sha256"`
		Decision      string `json:"decision"`
		Plan          struct {
			Valid      bool `json:"valid"`
			Applicable bool `json:"applicable"`
		} `json:"plan"`
		Envelope struct {
			Complete      bool  `json:"complete"`
			VCPU          int64 `json:"vcpu"`
			MemoryBytes   int64 `json:"memory_bytes"`
			ArtifactCount int64 `json:"artifact_count"`
		} `json:"envelope"`
		SelectedAgent *struct {
			ID       string `json:"id"`
			Protocol string `json:"protocol"`
		} `json:"selected_agent"`
		Evidence struct {
			Capabilities []string `json:"capabilities"`
			Resources    struct {
				CPU           int64 `json:"cpu"`
				MemoryBytes   int64 `json:"memory_bytes"`
				DiskBytes     int64 `json:"disk_bytes"`
				ArtifactBytes int64 `json:"artifact_bytes"`
			} `json:"resources"`
			AvailableArtifacts int64     `json:"available_artifacts"`
			CPUOvercommitRatio int64     `json:"cpu_overcommit_ratio"`
			EffectiveCPU       int64     `json:"effective_cpu"`
			GuestExecAt        time.Time `json:"guest_exec_at"`
			GuestFileAt        time.Time `json:"guest_file_at"`
		} `json:"evidence"`
	}
	if err := c.client.request(ctx, http.MethodPost, "/v1/evaluations", request, &response, false); err != nil {
		return EvaluationResult{}, err
	}
	if response.SchemaVersion != 1 || response.ConfigSHA256 != digest {
		return EvaluationResult{}, fmt.Errorf("%w: evaluation identity mismatch", ErrProtocol)
	}
	if response.Decision != "ready" && response.Decision != "indeterminate" && response.Decision != "invalid" {
		return EvaluationResult{}, fmt.Errorf("%w: invalid evaluation decision", ErrProtocol)
	}
	if response.SelectedAgent != nil && (response.SelectedAgent.ID != c.agentID || response.SelectedAgent.Protocol != "agent.v1") {
		return EvaluationResult{}, fmt.Errorf("%w: evaluation identity mismatch", ErrProtocol)
	}
	if response.Decision == "ready" && response.SelectedAgent == nil {
		return EvaluationResult{}, fmt.Errorf("%w: ready evaluation has no selected agent", ErrProtocol)
	}
	agentID := ""
	if response.SelectedAgent != nil {
		agentID = response.SelectedAgent.ID
	}
	ratio := response.Evidence.CPUOvercommitRatio
	if ratio < 1 {
		ratio = 1
	}
	effectiveCPU := response.Evidence.EffectiveCPU
	if effectiveCPU < 1 {
		effectiveCPU = response.Evidence.Resources.CPU
	}
	return EvaluationResult{
		ConfigDigest: digest, Decision: response.Decision, PlanValid: response.Plan.Valid, PlanApplicable: response.Plan.Applicable,
		EnvelopeComplete: response.Envelope.Complete, AgentID: agentID,
		CapabilitiesReady: response.SelectedAgent != nil,
		Capabilities:      append([]string(nil), response.Evidence.Capabilities...),
		RequiredCPU:       response.Envelope.VCPU, PhysicalCPU: response.Evidence.Resources.CPU, CPUOvercommitRatio: ratio, AvailableCPU: effectiveCPU,
		RequiredMemory: response.Envelope.MemoryBytes, AvailableMemory: response.Evidence.Resources.MemoryBytes,
		RequiredDisk: response.Envelope.MemoryBytes, AvailableDisk: response.Evidence.Resources.DiskBytes,
		RequiredArtifact: response.Envelope.ArtifactCount, AvailableArtifact: response.Evidence.AvailableArtifacts,
		GuestExecAt: response.Evidence.GuestExecAt.UTC(), GuestFileAt: response.Evidence.GuestFileAt.UTC(),
	}, nil
}
