package core

import (
	"context"
	"encoding/json"
	"time"
)

type GuestExecutionStatus string

const (
	GuestExecutionCompleted GuestExecutionStatus = "completed"
	GuestExecutionFailed    GuestExecutionStatus = "failed"
	GuestExecutionCancelled GuestExecutionStatus = "cancelled"
)

type GuestExecutionRequest struct {
	Argv             []string          `json:"argv"`
	Environment      map[string]string `json:"environment,omitempty"`
	WorkingDirectory string            `json:"working_directory,omitempty"`
	TimeoutSeconds   int               `json:"timeout_seconds,omitempty"`
}

type GuestExecutionResult struct {
	Status    GuestExecutionStatus
	ExitCode  int
	Stdout    []byte
	Stderr    []byte
	Truncated bool
}

type GuestExecutor interface {
	Exec(context.Context, string, string, GuestExecutionRequest) (GuestExecutionResult, error)
}

type AnsibleRunRequest struct {
	BundleDir string
	Playbook  string
	SysboxURL string
	Topology  string
	Nodes     []string
	Values    map[string][]byte
	Timeout   time.Duration
}

type AnsibleRunResult struct {
	ExitCode    int
	Duration    time.Duration
	Diagnostics string
}

type AnsibleExecutor interface {
	Run(context.Context, AnsibleRunRequest) (AnsibleRunResult, error)
}

type ProvisionRequest struct {
	SandboxID  string
	Revision   ScenarioRevision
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
	Provision(context.Context, ProvisionRequest) (ProviderOperation, error)
	ObserveOperation(context.Context, ProviderOperation) (ProviderOperation, error)
	Health(context.Context, ProviderHandle) (HealthObservation, error)
}

type SandboxDestroyer interface {
	Destroy(context.Context, DestroyRequest) (ProviderOperation, error)
}

type ScenarioRepository interface {
	SaveRevision(context.Context, ScenarioRevision) error
	GetRevision(context.Context, string) (ScenarioRevision, error)
	FindRevisionByDigest(context.Context, string, string) (ScenarioRevision, error)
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

type AccessLeaseRepository interface {
	CreateAccessLease(context.Context, AccessLease) error
	GetAccessLease(context.Context, string) (AccessLease, error)
	UpdateAccessLease(context.Context, AccessLease, int64) error
	ListAccessLeasesForSandbox(context.Context, string, int64) ([]AccessLease, error)
	ListExpiredAccessLeases(context.Context, time.Time, time.Time, string, int) ([]AccessLease, error)
}
type ActiveAccessLeaseRepository interface {
	ListActiveAccessLeases(context.Context, string, int) ([]AccessLease, error)
}

type AccessJob struct {
	LeaseID    string `json:"lease_id"`
	SandboxID  string `json:"sandbox_id"`
	Generation int64  `json:"generation"`
}

func (j AccessJob) Intent() JobIntent {
	payload, _ := json.Marshal(j)
	return JobIntent{Key: "access_apply:" + j.LeaseID, Type: "access_apply", Payload: payload}
}

type AccessProfileStore interface {
	PutAccessProfile(context.Context, string, string, string, time.Time) error
	ConsumeAccessProfile(context.Context, string, string, time.Time) (string, error)
	DiscardAccessProfile(context.Context, string) error
}
type StagedAccessProfileStore interface {
	AccessProfileStore
	StageAccessProfile(context.Context, string, string, string) (string, error)
	RecoverAccessProfileToken(context.Context, string, string) (string, error)
	DeleteAccessProfileSecret(context.Context, string) error
}
type AccessProfileRecordStore interface {
	PutAccessProfileRecord(context.Context, string, string, string, time.Time) error
	GetAccessProfileRecord(context.Context, string, string, time.Time) (string, error)
	ConsumeAccessProfileRecordAndQueueCleanup(context.Context, string, string, time.Time) (string, error)
	QueueAccessProfileCleanupsForLease(context.Context, string) error
	QueueAccessProfileCleanup(context.Context, AccessProfileCleanup) error
	QueueDueAccessProfileCleanups(context.Context, time.Time) error
	ListAccessProfileCleanups(context.Context, string, int) ([]AccessProfileCleanup, error)
	CompleteAccessProfileCleanup(context.Context, AccessProfileCleanup) error
}
type AccessProfileCleanup struct {
	LeaseID   string
	SecretRef string
}
type AccessIntentWriter interface {
	PutAccessIntent(context.Context, AccessJob) error
	PutAccessRevokeIntent(context.Context, string) error
}
type AccessLeaseRequestStore interface {
	CreateAccessLeaseWithIntent(context.Context, AccessLease, AccessJob) error
}
type AccessLeaseProfileRequest struct {
	Lease   AccessLease
	Job     AccessJob
	Profile AccessProfileMetadata
}
type AccessLeaseProfileRequestStore interface {
	CreateAccessLeaseProfileWithIntent(context.Context, AccessLeaseProfileRequest) error
	GetAccessLeaseProfile(context.Context, string) (AccessLease, AccessProfileMetadata, bool, error)
}
type AccessLeaseRevokeStore interface {
	RequestAccessLeaseRevoke(context.Context, string) (AccessLease, error)
}

type ConnectionPromotionStore interface {
	PromoteConnectionWithLeaseRevoke(context.Context, Connection, int64, string) error
}

type ConnectionReconcileStore interface {
	ListConnectionsPage(context.Context, string, int) ([]Connection, error)
	CompensateConnectionTimeout(context.Context, Connection, int64, string) error
}

type ConnectionOperationType string

const (
	ConnectionOperationCreate ConnectionOperationType = "create"
	ConnectionOperationRotate ConnectionOperationType = "rotate"
	ConnectionOperationRetry  ConnectionOperationType = "retry"
)

type AccessProfileMetadata struct {
	TokenHash string
	SecretRef string
	ExpiresAt time.Time
}

type ConnectionOperation struct {
	Type               ConnectionOperationType
	AssignmentID       string
	ConnectionID       string
	LeaseID            string
	IdempotencyKeyHash string
}

type ConnectionAccessRequest struct {
	Connection Connection
	Lease      AccessLease
	Job        AccessJob
	Profile    AccessProfileMetadata
	Operation  ConnectionOperation
}

type ConnectionAccessResult struct {
	Connection       Connection
	Lease            AccessLease
	SecretRef        string
	ProfileAvailable bool
}

type ConnectionAccessStore interface {
	CreateConnectionAccess(context.Context, ConnectionAccessRequest) error
	UpdateConnectionAccess(context.Context, ConnectionAccessRequest, int64, string) error
	GetConnectionAccessOperation(context.Context, ConnectionOperationType, string, string, time.Time) (ConnectionAccessResult, error)
}

type CompetitionRepository interface {
	CreateTeam(context.Context, Team) error
	GetTeamByTokenHash(context.Context, []byte) (Team, error)
	CreateChallenge(context.Context, Challenge) error
	CreateAssignment(context.Context, Assignment) error
	GetAssignment(context.Context, string) (Assignment, error)
	ListAssignments(context.Context) ([]Assignment, error)
	CreateConnection(context.Context, Connection) error
	GetConnection(context.Context, string) (Connection, error)
	GetConnectionByAssignment(context.Context, string) (Connection, error)
	UpdateConnection(context.Context, Connection, int64) error
	ListConnections(context.Context) ([]Connection, error)
	AppendAuditEvent(context.Context, string, string, string, string, string) error
}

type SandboxWorkflowStore interface {
	SandboxRepository
	UpdateSandboxWithEvent(context.Context, Sandbox, int64, EventType, []byte) error
	UpdateSandboxWithEventAndJobIntent(context.Context, Sandbox, int64, EventType, []byte, JobIntent) error
	CompleteInitialization(context.Context, Initialization, int64, Sandbox, int64, []string, EventType, []byte) error
	FailInitialization(context.Context, Initialization, int64, Sandbox, int64, EventType, []byte) error
	HandoffInitialization(context.Context, Initialization, int64, Sandbox, int64, EventType, []byte, JobIntent) error
}

type SandboxDestroyRequestStore interface {
	RequestDestroy(context.Context, string, bool) (Sandbox, error)
}

type ProvisionJob struct {
	SandboxID  string
	Generation int64
}

type InitializationJob struct {
	SandboxID  string `json:"sandbox_id"`
	Generation int64  `json:"generation"`
}

type VerificationJob struct {
	SandboxID  string `json:"sandbox_id"`
	Generation int64  `json:"generation"`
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

type SecretStore interface {
	Put(context.Context, string, []byte) (string, error)
	Get(context.Context, string, string) ([]byte, error)
	Delete(context.Context, string) error
}
type GeneratedValueRepository interface {
	EnsureGeneratedValue(context.Context, GeneratedValueInstance) (GeneratedValueInstance, bool, error)
	RetireGeneratedValue(context.Context, string) (GeneratedValueInstance, error)
}
type GeneratedValuePersistenceError struct {
	Err                     error
	CandidateMayBeCommitted bool
}

func (e *GeneratedValuePersistenceError) Error() string { return e.Err.Error() }
func (e *GeneratedValuePersistenceError) Unwrap() error { return e.Err }

type InitializationRepository interface {
	SaveInitialization(context.Context, Initialization) error
	GetInitialization(context.Context, string, int64) (Initialization, error)
	UpdateInitialization(context.Context, Initialization, int64) error
}
