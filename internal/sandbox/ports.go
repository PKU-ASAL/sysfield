package sandbox

import (
	"context"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/scenario"
)

type ProvisionRequest struct {
	SandboxID  string
	Revision   scenario.ScenarioRevision
	Generation int64
}

type DestroyRequest struct {
	SandboxID      string
	ProviderHandle ProviderHandle
	Generation     int64
}

type HealthStatus string

const (
	HealthUnknown   HealthStatus = "unknown"
	HealthHealthy   HealthStatus = "healthy"
	HealthUnhealthy HealthStatus = "unhealthy"
)

type HealthObservation struct {
	Status     HealthStatus
	ObservedAt time.Time
	Details    string
}

type SandboxProvider interface {
	PrepareProvision(ProvisionRequest) (ProviderOperation, error)
	Provision(context.Context, ProvisionRequest) (ProviderOperation, error)
	ObserveOperation(context.Context, ProviderOperation) (ProviderOperation, error)
	Health(context.Context, ProviderHandle) (HealthObservation, error)
}

type SandboxDestroyer interface {
	PrepareDestroy(DestroyRequest) (ProviderOperation, error)
	Destroy(context.Context, DestroyRequest) (ProviderOperation, error)
}

// ProviderMutationLocker serializes provider side effects for one Sandbox
// across worker processes. Implementations must hold the lock for the entire
// callback, including the provider call and its durable handoff.
type ProviderMutationLocker interface {
	WithProviderMutationLock(context.Context, string, func(context.Context) error) error
}

type SandboxRepository interface {
	CreateSandboxes(context.Context, []Sandbox) error
	GetSandbox(context.Context, string) (Sandbox, error)
	ListSandboxes(context.Context) ([]Sandbox, error)
	UpdateSandbox(context.Context, Sandbox, int64) error
}

type NetworkLeaseRepository interface {
	GetNetworkLease(context.Context, string, int64) (NetworkLease, error)
	ReleaseNetworkLease(context.Context, string, int64, time.Time, time.Duration) (NetworkLease, error)
}

type ActiveNetworkLeaseResolver interface {
	ResolveActiveNetworkLeaseGeneration(context.Context, string) (int64, error)
}

type SandboxWorkflowStore interface {
	SandboxRepository
	UpdateSandboxWithEvent(context.Context, Sandbox, int64, EventType, []byte) error
	UpdateSandboxWithEventAndJobIntent(context.Context, Sandbox, int64, EventType, []byte, JobIntent) error
}

type SandboxProviderWorkflowStore interface {
	SandboxWorkflowStore
	ProviderMutationLocker
}

type SandboxDestroyRequestStore interface {
	RequestDestroy(context.Context, string, bool) (Sandbox, error)
}

type ProvisionJob struct {
	SandboxID     string `json:"sandbox_id"`
	Generation    int64  `json:"generation"`
	ExecutionLane string `json:"execution_lane,omitempty"`
}

type DestroyJob struct {
	SandboxID       string `json:"sandbox_id"`
	Generation      int64  `json:"generation"`
	LeaseGeneration int64  `json:"lease_generation"`
}

type JobEnqueuer interface {
	EnqueueProvision(context.Context, ProvisionJob) error
}

type SandboxPreparationStore interface {
	PrepareSandboxes(context.Context, []Sandbox) error
}

type JobIntent struct {
	Key        string
	Type       string
	Payload    []byte
	ClaimToken string
}

type JobIntentStore interface {
	ClaimJobIntents(context.Context, int, time.Duration) ([]JobIntent, error)
	MarkJobIntentDispatched(context.Context, string, string) error
	MarkJobIntentFailed(context.Context, string, string, string) error
}
