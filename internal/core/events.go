package core

import (
	"encoding/json"
	"time"
)

type EventType string

const (
	EventSandboxProvisionRequested EventType = "SandboxProvisionRequested"
	EventSandboxReady              EventType = "SandboxReady"
	EventSandboxQuarantined        EventType = "SandboxQuarantined"
)

type DomainEvent struct {
	ID            string
	Type          EventType
	AggregateID   string
	AggregateType string
	OccurredAt    time.Time
	Payload       json.RawMessage
}
