package observation

import (
	"errors"
	"time"
)

type Status string

const (
	StatusReady       Status = "ready"
	StatusDegraded    Status = "degraded"
	StatusFailed      Status = "failed"
	StatusUnsupported Status = "unsupported"
)

type SourceType string

const (
	SourceLLMGateway SourceType = "llm_gateway"
	SourceSysArmor   SourceType = "sysarmor"
	SourceFalco      SourceType = "falco"
	SourceTetragon   SourceType = "tetragon"
	SourceFlow       SourceType = "flow"
	SourcePCAP       SourceType = "pcap"
	SourceServiceLog SourceType = "service_log"
)

var ErrInvalidSource = errors.New("invalid observation source")

type Source struct {
	ID, CompetitionID, TeamID, ChallengeID, AssignmentID string
	SandboxID, NodeID, CorrelationID, ExternalRef        string
	Generation                                           int64
	Type                                                 SourceType
	Status                                               Status
	FailureClass                                         string
	WindowStart, WindowEnd, UpdatedAt                    time.Time
	ArchivedAt, RetainedUntil                            *time.Time
}

func (s Source) Validate() error {
	if s.ID == "" || s.CompetitionID == "" || s.AssignmentID == "" || s.SandboxID == "" || s.Generation < 1 || s.CorrelationID == "" || s.UpdatedAt.IsZero() {
		return ErrInvalidSource
	}
	switch s.Type {
	case SourceLLMGateway, SourceSysArmor, SourceFalco, SourceTetragon, SourceFlow, SourcePCAP, SourceServiceLog:
	default:
		return ErrInvalidSource
	}
	switch s.Status {
	case StatusReady, StatusDegraded, StatusFailed, StatusUnsupported:
	default:
		return ErrInvalidSource
	}
	if s.Status == StatusReady && s.ExternalRef == "" {
		return ErrInvalidSource
	}
	if s.RetainedUntil != nil && (s.ArchivedAt == nil || s.RetainedUntil.Before(*s.ArchivedAt)) {
		return ErrInvalidSource
	}
	return nil
}
