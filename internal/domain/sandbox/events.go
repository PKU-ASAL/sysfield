package sandbox

import (
	"encoding/json"
	"time"
)

type EventType string

const (
	EventSandboxProvisionRequested EventType = "SandboxProvisionRequested"
	EventSandboxInitializing       EventType = "SandboxInitializing"
	EventSandboxVerifying          EventType = "SandboxVerifying"
	EventSandboxReady              EventType = "SandboxReady"
	EventSandboxQuarantined        EventType = "SandboxQuarantined"
	EventSandboxDestroyRequested   EventType = "SandboxDestroyRequested"
	EventSandboxDestroyed          EventType = "SandboxDestroyed"
	EventSandboxDestroyFailed      EventType = "SandboxDestroyFailed"
	EventAccessLeaseRequested      EventType = "AccessLeaseRequested"
	EventAccessLeaseActive         EventType = "AccessLeaseActive"
	EventAccessLeaseRevoked        EventType = "AccessLeaseRevoked"
	EventAccessLeaseFailed         EventType = "AccessLeaseFailed"
)

type DomainEvent struct {
	ID            string
	Type          EventType
	AggregateID   string
	AggregateType string
	OccurredAt    time.Time
	payload       json.RawMessage
}

func NewDomainEvent(id string, eventType EventType, aggregateID, aggregateType string, occurredAt time.Time, payload json.RawMessage) DomainEvent {
	return DomainEvent{ID: id, Type: eventType, AggregateID: aggregateID, AggregateType: aggregateType, OccurredAt: occurredAt, payload: append(json.RawMessage(nil), payload...)}
}

func (e DomainEvent) Payload() json.RawMessage {
	return append(json.RawMessage(nil), e.payload...)
}
