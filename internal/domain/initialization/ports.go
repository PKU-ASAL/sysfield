package initialization

import (
	"context"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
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

type SecretStore interface {
	Put(context.Context, string, []byte) (string, error)
	Get(context.Context, string, string) ([]byte, error)
	Delete(context.Context, string) error
}

type GeneratedValueRepository interface {
	EnsureGeneratedValue(context.Context, GeneratedValueInstance) (GeneratedValueInstance, bool, error)
	GetGeneratedValueByID(context.Context, string) (GeneratedValueInstance, error)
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

type WorkflowStore interface {
	sandbox.SandboxWorkflowStore
	InitializationRepository
	CompleteInitialization(context.Context, Initialization, int64, sandbox.Sandbox, int64, []string, sandbox.EventType, []byte) error
	FailInitialization(context.Context, Initialization, int64, sandbox.Sandbox, int64, sandbox.EventType, []byte) error
	HandoffInitialization(context.Context, Initialization, int64, sandbox.Sandbox, int64, sandbox.EventType, []byte, sandbox.JobIntent) error
}

type InitializationJob struct {
	SandboxID  string `json:"sandbox_id"`
	Generation int64  `json:"generation"`
}

type VerificationJob struct {
	SandboxID  string `json:"sandbox_id"`
	Generation int64  `json:"generation"`
}
