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

type ProviderHandle json.RawMessage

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

func NewSandbox(id, revisionID, provider string) Sandbox {
	now := time.Now().UTC()
	return Sandbox{
		ID:         id,
		RevisionID: revisionID,
		Provider:   provider,
		Generation: 1,
		State:      SandboxPending,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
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

	s.ProviderOperation = operation
	s.touch()
	return nil
}

func (s *Sandbox) MarkReady() error {
	if s.State != SandboxProvisioning {
		return ErrInvalidTransition
	}

	s.transition(SandboxReady)
	return nil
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
