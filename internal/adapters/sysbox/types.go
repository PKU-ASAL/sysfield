package sysbox

import (
	"errors"
	"fmt"

	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

var (
	ErrTransient        = sandbox.ErrProviderTransient
	ErrPermanent        = sandbox.ErrProviderPermanent
	ErrProtocol         = fmt.Errorf("%w: invalid sysbox protocol response", sandbox.ErrProviderPermanent)
	ErrTopologyConflict = errors.New("sysbox topology content conflict")
)

type createTopologyRequest struct {
	Name string `json:"name"`
	HCL  string `json:"hcl"`
}
type createTopologyResponse struct {
	Name string `json:"name"`
}

type storedPlan struct {
	ID          string          `json:"id"`
	Revision    string          `json:"revision,omitempty"`
	Status      string          `json:"status,omitempty"`
	Actions     []planAction    `json:"actions"`
	Fingerprint planFingerprint `json:"fingerprint"`
}

type planFingerprint struct {
	ConfigSHA256 string `json:"config_sha256"`
}
type plansResponse struct {
	Plans []storedPlan `json:"plans"`
}

type planAction struct {
	Resource string `json:"resource,omitempty"`
	Action   string `json:"action,omitempty"`
}

type applyRequest struct {
	PlanID  string `json:"plan_id"`
	AgentID string `json:"agent_id,omitempty"`
}

type applyResponse struct {
	RunID   string `json:"run_id"`
	AgentID string `json:"agent_id,omitempty"`
}

type runResponse struct {
	ID           string `json:"id"`
	Topology     string `json:"topology"`
	Status       string `json:"status"`
	Error        string `json:"error,omitempty"`
	PlanID       string `json:"plan_id,omitempty"`
	AgentID      string `json:"agent_id,omitempty"`
	Operation    string `json:"operation,omitempty"`
	Op           string `json:"op,omitempty"`
	OperationKey string `json:"operation_key,omitempty"`
}

type runsResponse struct {
	Runs []runResponse `json:"runs"`
}

type healthResponse struct {
	Status  string `json:"status"`
	Healthy int    `json:"healthy,omitempty"`
	Drifted int    `json:"drifted,omitempty"`
	Unknown int    `json:"unknown,omitempty"`
}

type providerHandle struct {
	Topology     string `json:"topology"`
	RunID        string `json:"run_id,omitempty"`
	PlanID       string `json:"plan_id,omitempty"`
	AgentID      string `json:"agent_id,omitempty"`
	Phase        string `json:"phase,omitempty"`
	Digest       string `json:"digest,omitempty"`
	Revision     string `json:"revision,omitempty"`
	OperationKey string `json:"operation_key,omitempty"`
}
