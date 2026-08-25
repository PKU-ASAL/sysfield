package sandbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/scenario"
)

var (
	ErrAlreadyExists             = errors.New("already exists")
	ErrConflict                  = errors.New("conflict")
	ErrNotFound                  = errors.New("not found")
	ErrInvalidTransition         = errors.New("invalid sandbox transition")
	ErrQuarantineReasonRequired  = errors.New("quarantine reason is required")
	ErrAmbiguousOperation        = errors.New("provider operation outcome is ambiguous")
	ErrProviderOperationNotFound = errors.New("provider operation was confirmed absent")
	ErrInvalidSandbox            = errors.New("invalid sandbox")
	ErrInvalidProviderOperation  = errors.New("invalid provider operation")
	ErrInvalidProviderHandle     = errors.New("invalid provider handle")
	ErrUnhealthySandbox          = errors.New("sandbox health is not healthy")
	ErrProviderTransient         = errors.New("transient provider error")
	ErrProviderPermanent         = errors.New("permanent provider error")
	ErrGenerationMismatch        = errors.New("sandbox generation mismatch")
)

type SandboxState string

const (
	SandboxPending       SandboxState = "pending"
	SandboxProvisioning  SandboxState = "provisioning"
	SandboxInitializing  SandboxState = "initializing"
	SandboxVerifying     SandboxState = "verifying"
	SandboxReady         SandboxState = "ready"
	SandboxQuarantined   SandboxState = "quarantined"
	SandboxDestroying    SandboxState = "destroying"
	SandboxDestroyed     SandboxState = "destroyed"
	SandboxDestroyFailed SandboxState = "destroy_failed"
)

type OperationStatus string

const (
	OperationPending   OperationStatus = "pending"
	OperationRunning   OperationStatus = "running"
	OperationSucceeded OperationStatus = "succeeded"
	OperationFailed    OperationStatus = "failed"
)

type ProviderHandle struct {
	raw json.RawMessage
}

func NewProviderHandle(raw json.RawMessage) (ProviderHandle, error) {
	if len(raw) == 0 || !json.Valid(raw) {
		return ProviderHandle{}, ErrInvalidProviderHandle
	}
	return ProviderHandle{raw: append(json.RawMessage(nil), raw...)}, nil
}

func (h ProviderHandle) RawMessage() json.RawMessage {
	return append(json.RawMessage(nil), h.raw...)
}

func (h ProviderHandle) Valid() bool {
	return len(h.raw) > 0 && json.Valid(h.raw)
}

type ProviderOperation struct {
	ExternalID  string
	InstanceKey string
	Status      OperationStatus
	Handle      ProviderHandle
	Error       string
}

type Sandbox struct {
	id                  string
	revisionID          string
	provider            string
	generation          int64
	state               SandboxState
	providerHandle      ProviderHandle
	providerInstanceKey string
	providerOperation   ProviderOperation
	quarantineReason    string
	version             int64
	createdAt           time.Time
	updatedAt           time.Time
}

type SandboxSnapshot struct {
	ID                  string
	RevisionID          string
	Provider            string
	Generation          int64
	State               SandboxState
	ProviderHandle      ProviderHandle
	ProviderInstanceKey string
	ProviderOperation   ProviderOperation
	QuarantineReason    string
	Version             int64
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

func NewSandbox(id, revisionID, provider string) (Sandbox, error) {
	if id == "" || revisionID == "" || provider == "" {
		return Sandbox{}, ErrInvalidSandbox
	}
	now := time.Now().UTC()
	return Sandbox{
		id:         id,
		revisionID: revisionID,
		provider:   provider,
		generation: 1,
		state:      SandboxPending,
		createdAt:  now,
		updatedAt:  now,
	}, nil
}

func NewSandboxForRevision(id string, revision scenario.ScenarioRevision) (Sandbox, error) {
	return NewSandbox(id, revision.ID, revision.Provider)
}

func ValidateSandboxRevision(sandbox Sandbox, revision scenario.ScenarioRevision) error {
	if sandbox.RevisionID() != revision.ID || sandbox.Provider() != revision.Provider {
		return ErrInvalidSandbox
	}
	return nil
}

func RehydrateSandbox(snapshot SandboxSnapshot) (Sandbox, error) {
	if snapshot.ID == "" || snapshot.RevisionID == "" || snapshot.Provider == "" || snapshot.Generation < 1 || snapshot.Version < 0 || snapshot.CreatedAt.IsZero() || snapshot.UpdatedAt.IsZero() {
		return Sandbox{}, ErrInvalidSandbox
	}
	if err := validateSnapshotState(snapshot); err != nil {
		return Sandbox{}, err
	}
	return Sandbox{
		id: snapshot.ID, revisionID: snapshot.RevisionID, provider: snapshot.Provider,
		generation: snapshot.Generation, state: snapshot.State,
		providerHandle: cloneProviderHandle(snapshot.ProviderHandle), providerInstanceKey: snapshot.ProviderInstanceKey, providerOperation: cloneProviderOperation(snapshot.ProviderOperation),
		quarantineReason: snapshot.QuarantineReason, version: snapshot.Version,
		createdAt: snapshot.CreatedAt, updatedAt: snapshot.UpdatedAt,
	}, nil
}

func validateSnapshotState(snapshot SandboxSnapshot) error {
	hasOperation := snapshot.ProviderOperation.ExternalID != ""
	hasHandle := snapshot.ProviderHandle.Valid()
	if hasOperation {
		if err := validateProviderOperation(snapshot.ProviderOperation); err != nil {
			return ErrInvalidSandbox
		}
		if snapshot.ProviderOperation.Handle.Valid() != hasHandle ||
			!bytes.Equal(snapshot.ProviderOperation.Handle.RawMessage(), snapshot.ProviderHandle.RawMessage()) {
			return ErrInvalidSandbox
		}
		if snapshot.ProviderOperation.InstanceKey != snapshot.ProviderInstanceKey {
			return ErrInvalidSandbox
		}
	} else if hasHandle || snapshot.ProviderInstanceKey != "" {
		destroyRetryPending := snapshot.State == SandboxDestroying && hasHandle && snapshot.ProviderInstanceKey != ""
		if !destroyRetryPending {
			return ErrInvalidSandbox
		}
	}
	switch snapshot.State {
	case SandboxPending:
		if snapshot.Version != 0 || hasOperation || hasHandle || snapshot.QuarantineReason != "" {
			return ErrInvalidSandbox
		}
	case SandboxProvisioning:
		if snapshot.Version < 1 || snapshot.QuarantineReason != "" {
			return ErrInvalidSandbox
		}
	case SandboxInitializing, SandboxVerifying, SandboxReady:
		if snapshot.Version < 3 || !hasOperation || snapshot.ProviderOperation.Status != OperationSucceeded || !hasHandle || snapshot.QuarantineReason != "" {
			return ErrInvalidSandbox
		}
	case SandboxQuarantined:
		if snapshot.Version < 1 || snapshot.QuarantineReason == "" {
			return ErrInvalidSandbox
		}
	case SandboxDestroying, SandboxDestroyFailed:
		if snapshot.Version < 1 {
			return ErrInvalidSandbox
		}
	case SandboxDestroyed:
		if snapshot.Version < 1 {
			return ErrInvalidSandbox
		}
	default:
		return ErrInvalidSandbox
	}
	return nil
}

func (s Sandbox) ID() string                     { return s.id }
func (s Sandbox) RevisionID() string             { return s.revisionID }
func (s Sandbox) Provider() string               { return s.provider }
func (s Sandbox) Generation() int64              { return s.generation }
func (s Sandbox) State() SandboxState            { return s.state }
func (s Sandbox) Version() int64                 { return s.version }
func (s Sandbox) QuarantineReason() string       { return s.quarantineReason }
func (s Sandbox) CreatedAt() time.Time           { return s.createdAt }
func (s Sandbox) UpdatedAt() time.Time           { return s.updatedAt }
func (s Sandbox) ProviderHandle() ProviderHandle { return cloneProviderHandle(s.providerHandle) }
func (s Sandbox) ProviderCleanupRequired() bool {
	return s.providerHandle.Valid() || s.providerInstanceKey != "" || s.providerOperation.ExternalID != ""
}
func (s Sandbox) ProviderInstanceKey() string { return s.providerInstanceKey }
func (s Sandbox) ProviderOperation() ProviderOperation {
	return cloneProviderOperation(s.providerOperation)
}

func (s Sandbox) Snapshot() SandboxSnapshot {
	return SandboxSnapshot{
		ID: s.id, RevisionID: s.revisionID, Provider: s.provider, Generation: s.generation,
		State: s.state, ProviderHandle: cloneProviderHandle(s.providerHandle), ProviderInstanceKey: s.providerInstanceKey, ProviderOperation: cloneProviderOperation(s.providerOperation),
		QuarantineReason: s.quarantineReason, Version: s.version, CreatedAt: s.createdAt, UpdatedAt: s.updatedAt,
	}
}

func (s *Sandbox) MarkProvisioning() error {
	if s.state != SandboxPending {
		return ErrInvalidTransition
	}

	s.transition(SandboxProvisioning)
	return nil
}

// BeginProvision atomically crosses the provider boundary in durable state:
// the Sandbox cannot become provisioning without its deterministic identity.
func (s *Sandbox) BeginProvision(operation ProviderOperation) error {
	if s.state != SandboxPending {
		return ErrInvalidTransition
	}
	if err := validateProviderOperation(operation); err != nil || operation.InstanceKey == "" || !operation.Handle.Valid() {
		return ErrInvalidProviderOperation
	}
	s.state = SandboxProvisioning
	s.providerOperation = cloneProviderOperation(operation)
	s.providerInstanceKey = operation.InstanceKey
	s.providerHandle = cloneProviderHandle(operation.Handle)
	s.touch()
	return nil
}

// CancelPending proves no provider boundary was crossed and fences all old work.
func (s *Sandbox) CancelPending() (int64, error) {
	if s.state != SandboxPending || s.ProviderCleanupRequired() {
		return s.generation, ErrInvalidTransition
	}
	s.generation++
	s.transition(SandboxDestroyed)
	return s.generation, nil
}

func (s *Sandbox) MarkProviderRun(operation ProviderOperation) error {
	if s.state != SandboxProvisioning && s.state != SandboxDestroying {
		return ErrInvalidTransition
	}
	if err := validateProviderOperation(operation); err != nil {
		return err
	}
	current := s.providerOperation
	if current.ExternalID != "" && s.state != SandboxDestroying {
		if operation.ExternalID != current.ExternalID || !validOperationAdvance(current.Status, operation.Status) || (s.providerInstanceKey != "" && operation.InstanceKey != s.providerInstanceKey) {
			return ErrInvalidProviderOperation
		}
	}

	s.providerOperation = cloneProviderOperation(operation)
	if operation.InstanceKey != "" {
		s.providerInstanceKey = operation.InstanceKey
	}
	if operation.Handle.Valid() {
		s.providerHandle = cloneProviderHandle(operation.Handle)
	}
	s.touch()
	return nil
}

func (s *Sandbox) ClearPendingProviderOperationForRetry() error {
	if s.state != SandboxProvisioning {
		return ErrInvalidTransition
	}
	if s.providerOperation.ExternalID == "" || s.providerOperation.Status != OperationPending {
		return ErrInvalidProviderOperation
	}
	s.providerOperation = ProviderOperation{}
	s.providerHandle = ProviderHandle{}
	s.providerInstanceKey = ""
	s.touch()
	return nil
}

func (s *Sandbox) MarkInitializing(health HealthObservation, generation int64) error {
	if s.state != SandboxProvisioning {
		return ErrInvalidTransition
	}
	if generation != s.generation {
		return ErrGenerationMismatch
	}
	if s.providerOperation.Status != OperationSucceeded || !s.providerOperation.Handle.Valid() {
		return ErrInvalidProviderOperation
	}
	if health.Status != HealthHealthy {
		return ErrUnhealthySandbox
	}

	s.transition(SandboxInitializing)
	return nil
}

func (s *Sandbox) MarkVerifying(generation int64) error {
	if s.state != SandboxInitializing {
		return ErrInvalidTransition
	}
	if generation != s.generation {
		return ErrGenerationMismatch
	}
	s.transition(SandboxVerifying)
	return nil
}

func (s *Sandbox) MarkReinitializing(generation int64) error {
	if s.state != SandboxVerifying {
		return ErrInvalidTransition
	}
	if generation != s.generation {
		return ErrGenerationMismatch
	}
	s.transition(SandboxInitializing)
	return nil
}

func (s *Sandbox) MarkReady(health HealthObservation, generation int64) error {
	if s.state != SandboxVerifying {
		return ErrInvalidTransition
	}
	if generation != s.generation {
		return ErrGenerationMismatch
	}
	if health.Status != HealthHealthy {
		return ErrUnhealthySandbox
	}
	s.transition(SandboxReady)
	return nil
}

func validateProviderOperation(operation ProviderOperation) error {
	if operation.ExternalID == "" {
		return ErrInvalidProviderOperation
	}
	switch operation.Status {
	case OperationPending, OperationRunning, OperationSucceeded, OperationFailed:
		return nil
	default:
		return ErrInvalidProviderOperation
	}
}

func validOperationAdvance(current, next OperationStatus) bool {
	if current == next {
		return true
	}
	switch current {
	case OperationPending:
		return next == OperationRunning || next == OperationSucceeded || next == OperationFailed
	case OperationRunning:
		return next == OperationSucceeded || next == OperationFailed
	case OperationSucceeded, OperationFailed:
		return false
	default:
		return false
	}
}

func cloneProviderOperation(operation ProviderOperation) ProviderOperation {
	operation.Handle = cloneProviderHandle(operation.Handle)
	return operation
}

func cloneProviderHandle(handle ProviderHandle) ProviderHandle {
	return ProviderHandle{raw: handle.RawMessage()}
}

func (s *Sandbox) Quarantine(reason string) error {
	if reason == "" {
		return ErrQuarantineReasonRequired
	}
	if s.state != SandboxPending && s.state != SandboxProvisioning && s.state != SandboxInitializing && s.state != SandboxVerifying && s.state != SandboxReady {
		return ErrInvalidTransition
	}

	s.quarantineReason = reason
	s.transition(SandboxQuarantined)
	return nil
}

// BeginDestroy fences all previously queued lifecycle work by advancing the
// generation before entering the asynchronous cleanup state.
func (s *Sandbox) BeginDestroy() (int64, error) {
	switch s.state {
	case SandboxPending, SandboxProvisioning, SandboxInitializing, SandboxVerifying, SandboxReady, SandboxQuarantined:
		s.generation++
		s.transition(SandboxDestroying)
		return s.generation, nil
	case SandboxDestroying, SandboxDestroyed, SandboxDestroyFailed:
		return s.generation, ErrInvalidTransition
	default:
		return s.generation, ErrInvalidTransition
	}
}

func (s *Sandbox) RetryDestroy() (int64, error) {
	if s.state != SandboxDestroyFailed {
		return s.generation, ErrInvalidTransition
	}
	if s.providerOperation.Status == OperationFailed {
		s.providerOperation = ProviderOperation{}
	}
	s.generation++
	s.transition(SandboxDestroying)
	return s.generation, nil
}

func (s *Sandbox) MarkDestroyed(generation int64) error {
	if s.state != SandboxDestroying || generation != s.generation {
		if generation != s.generation {
			return ErrGenerationMismatch
		}
		return ErrInvalidTransition
	}
	s.transition(SandboxDestroyed)
	return nil
}

func (s *Sandbox) MarkDestroyFailed(generation int64, reason string) error {
	if generation != s.generation {
		return ErrGenerationMismatch
	}
	if s.state != SandboxDestroying {
		return ErrInvalidTransition
	}
	if reason != "" {
		s.quarantineReason = reason
	}
	s.transition(SandboxDestroyFailed)
	return nil
}

func (s *Sandbox) transition(state SandboxState) {
	s.state = state
	s.touch()
}

func (s *Sandbox) touch() {
	s.version++
	s.updatedAt = time.Now().UTC()
}
