package access

import (
	"context"
	"encoding/json"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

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

func (j AccessJob) Intent() sandbox.JobIntent {
	payload, _ := json.Marshal(j)
	return sandbox.JobIntent{Key: "access_apply:" + j.LeaseID, Type: "access_apply", Payload: payload}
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

type AccessProfileCleanup struct {
	LeaseID   string
	SecretRef string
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

type AccessIntentWriter interface {
	PutAccessIntent(context.Context, AccessJob) error
	PutAccessRevokeIntent(context.Context, string) error
}

type AccessLeaseRequestStore interface {
	CreateAccessLeaseWithIntent(context.Context, AccessLease, AccessJob) error
}

type AccessProfileMetadata struct {
	TokenHash string
	SecretRef string
	ExpiresAt time.Time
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

type AssignmentTarget struct {
	ID        string
	SandboxID string
}

type ConnectionRepository interface {
	GetAssignmentTarget(context.Context, string) (AssignmentTarget, error)
	CreateConnection(context.Context, Connection) error
	GetConnection(context.Context, string) (Connection, error)
	GetConnectionByAssignment(context.Context, string) (Connection, error)
	UpdateConnection(context.Context, Connection, int64) error
	ListConnections(context.Context) ([]Connection, error)
	AppendAuditEvent(context.Context, string, string, string, string, string) error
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
