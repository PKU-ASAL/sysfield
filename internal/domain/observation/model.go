package observation

import (
	"encoding/json"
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
	SourceLLMGateway      SourceType = "llm_gateway"
	SourceSysArmor        SourceType = "sysarmor"
	SourceFalco           SourceType = "falco"
	SourceTetragon        SourceType = "tetragon"
	SourceFlow            SourceType = "flow"
	SourcePCAP            SourceType = "pcap"
	SourceServiceLog      SourceType = "service_log"
	SourceAgentTrajectory SourceType = "agent_trajectory"
	SourceSyscallTrace    SourceType = "syscall_trace"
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
	case SourceLLMGateway, SourceSysArmor, SourceFalco, SourceTetragon, SourceFlow, SourcePCAP, SourceServiceLog, SourceAgentTrajectory, SourceSyscallTrace:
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

type AgentStep struct {
	Index     int       `json:"index"`
	Role      string    `json:"role"`
	Message   string    `json:"message"`
	Action    string    `json:"action,omitempty"`
	Outcome   string    `json:"outcome,omitempty"`
	Timestamp time.Time `json:"timestamp"`
}

type SyscallEvent struct {
	Index      int             `json:"index"`
	SessionID  string          `json:"session_id,omitempty"`
	SandboxID  string          `json:"sandbox_id,omitempty"`
	Generation int64           `json:"generation,omitempty"`
	NodeID     string          `json:"node_id,omitempty"`
	PID        int             `json:"pid,omitempty"`
	Process    string          `json:"process,omitempty"`
	Syscall    string          `json:"syscall"`
	Arguments  []string        `json:"arguments,omitempty"`
	ReturnCode int64           `json:"return_code,omitempty"`
	Outcome    string          `json:"outcome,omitempty"`
	Timestamp  time.Time       `json:"timestamp"`
	Raw        json.RawMessage `json:"raw,omitempty"`
}

type RolloutBundle struct {
	ID                 string    `json:"id"`
	CompetitionID      string    `json:"competition_id"`
	TeamID             string    `json:"team_id"`
	ChallengeID        string    `json:"challenge_id"`
	AssignmentID       string    `json:"assignment_id"`
	SandboxID          string    `json:"sandbox_id"`
	Generation         int64     `json:"generation"`
	AgentID            string    `json:"agent_id"`
	SensorID           string    `json:"sensor_id"`
	AgentSessionID     string    `json:"agent_session_id"`
	SensorSessionID    string    `json:"sensor_session_id"`
	AgentTrajectoryRef string    `json:"agent_trajectory_ref"`
	SensorTraceRef     string    `json:"sensor_trace_ref"`
	StartedAt          time.Time `json:"started_at"`
	FinishedAt         time.Time `json:"finished_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

func (b RolloutBundle) Validate() error {
	if b.ID == "" || b.CompetitionID == "" || b.TeamID == "" || b.ChallengeID == "" || b.AssignmentID == "" || b.SandboxID == "" || b.AgentID == "" || b.SensorID == "" || b.AgentSessionID == "" || b.SensorSessionID == "" || b.AgentTrajectoryRef == "" || b.SensorTraceRef == "" || b.Generation < 1 || b.StartedAt.IsZero() || b.FinishedAt.IsZero() || b.UpdatedAt.IsZero() {
		return ErrInvalidSource
	}
	if b.FinishedAt.Before(b.StartedAt) || b.UpdatedAt.Before(b.StartedAt) {
		return ErrInvalidSource
	}
	return nil
}

func (b RolloutBundle) Sources() []Source {
	updatedAt := b.UpdatedAt.UTC()
	startedAt := b.StartedAt.UTC()
	finishedAt := b.FinishedAt.UTC()
	return []Source{
		{
			ID:            rolloutSourceID(b.AssignmentID, "trajectory", b.AgentSessionID),
			CompetitionID: b.CompetitionID,
			TeamID:        b.TeamID,
			ChallengeID:   b.ChallengeID,
			AssignmentID:  b.AssignmentID,
			SandboxID:     b.SandboxID,
			Generation:    b.Generation,
			NodeID:        b.AgentID,
			Type:          SourceAgentTrajectory,
			Status:        StatusReady,
			CorrelationID: b.AgentSessionID,
			ExternalRef:   b.AgentTrajectoryRef,
			WindowStart:   startedAt,
			WindowEnd:     finishedAt,
			UpdatedAt:     updatedAt,
		},
		{
			ID:            rolloutSourceID(b.AssignmentID, "syscall", b.SensorSessionID),
			CompetitionID: b.CompetitionID,
			TeamID:        b.TeamID,
			ChallengeID:   b.ChallengeID,
			AssignmentID:  b.AssignmentID,
			SandboxID:     b.SandboxID,
			Generation:    b.Generation,
			NodeID:        b.SensorID,
			Type:          SourceSyscallTrace,
			Status:        StatusReady,
			CorrelationID: b.SensorSessionID,
			ExternalRef:   b.SensorTraceRef,
			WindowStart:   startedAt,
			WindowEnd:     finishedAt,
			UpdatedAt:     updatedAt,
		},
	}
}

func rolloutSourceID(assignmentID, kind, correlationID string) string {
	return "rollout:" + assignmentID + ":" + kind + ":" + correlationID
}
