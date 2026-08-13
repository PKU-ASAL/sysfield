package core

import (
	"encoding/json"
	"errors"
	"time"
)

var (
	ErrAlreadyExists            = errors.New("already exists")
	ErrConflict                 = errors.New("conflict")
	ErrNotFound                 = errors.New("not found")
	ErrInvalidTransition        = errors.New("invalid sandbox transition")
	ErrQuarantineReasonRequired = errors.New("quarantine reason is required")
	ErrAmbiguousOperation       = errors.New("provider operation outcome is ambiguous")
	ErrInvalidSandbox           = errors.New("invalid sandbox")
	ErrInvalidProviderOperation = errors.New("invalid provider operation")
	ErrInvalidProviderHandle    = errors.New("invalid provider handle")
)

type SandboxState string

const (
	SandboxPending      SandboxState = "pending"
	SandboxProvisioning SandboxState = "provisioning"
	SandboxReady        SandboxState = "ready"
	SandboxQuarantined  SandboxState = "quarantined"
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
	ExternalID string
	Status     OperationStatus
	Handle     ProviderHandle
	Error      string
}

type Sandbox struct {
	ID                string
	RevisionID        string
	Provider          string
	Generation        int64
	State             SandboxState
	ProviderHandle    ProviderHandle
	ProviderOperation ProviderOperation
	QuarantineReason  string
	Version           int64
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

func NewSandbox(id, revisionID, provider string) (Sandbox, error) {
	if id == "" || revisionID == "" || provider == "" {
		return Sandbox{}, ErrInvalidSandbox
	}
	now := time.Now().UTC()
	return Sandbox{
		ID:         id,
		RevisionID: revisionID,
		Provider:   provider,
		Generation: 1,
		State:      SandboxPending,
		CreatedAt:  now,
		UpdatedAt:  now,
	}, nil
}

func (s *Sandbox) MarkProvisioning() error {
	if s.State != SandboxPending {
		return ErrInvalidTransition
	}

	s.transition(SandboxProvisioning)
	return nil
}

func (s *Sandbox) MarkProviderRun(operation ProviderOperation) error {
	if s.State != SandboxProvisioning {
		return ErrInvalidTransition
	}
	if err := validateProviderOperation(operation); err != nil {
		return err
	}
	current := s.ProviderOperation
	if current.ExternalID != "" {
		if operation.ExternalID != current.ExternalID || !validOperationAdvance(current.Status, operation.Status) {
			return ErrInvalidProviderOperation
		}
	}

	s.ProviderOperation = cloneProviderOperation(operation)
	if operation.Handle.Valid() {
		s.ProviderHandle = cloneProviderHandle(operation.Handle)
	}
	s.touch()
	return nil
}

func (s *Sandbox) MarkReady() error {
	if s.State != SandboxProvisioning {
		return ErrInvalidTransition
	}
	if s.ProviderOperation.Status != OperationSucceeded || !s.ProviderOperation.Handle.Valid() {
		return ErrInvalidProviderOperation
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
	if s.State != SandboxPending && s.State != SandboxProvisioning && s.State != SandboxReady {
		return ErrInvalidTransition
	}

	s.QuarantineReason = reason
	s.transition(SandboxQuarantined)
	return nil
}

func (s *Sandbox) transition(state SandboxState) {
	s.State = state
	s.touch()
}

func (s *Sandbox) touch() {
	s.Version++
	s.UpdatedAt = time.Now().UTC()
}
