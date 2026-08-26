package tetragon

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/observation"
)

type Recorder struct {
	root string
}

type SessionConfig struct {
	SessionID     string
	CompetitionID string
	TeamID        string
	ChallengeID   string
	AssignmentID  string
	SandboxID     string
	Generation    int64
	AgentID       string
	SensorID      string
	StartedAt     time.Time
	WorkingDir    string
}

type Session struct {
	dir            string
	sessionID      string
	competitionID  string
	teamID         string
	challengeID    string
	assignmentID   string
	sandboxID      string
	generation     int64
	agentID        string
	sensorID       string
	startedAt      time.Time
	trajectory     *os.File
	syscalls       *os.File
	manifestPath   string
	stepCount      int
	syscallCount   int
	closed         bool
	closedManifest Manifest
	mu             sync.Mutex
}

type Manifest struct {
	SessionID      string    `json:"session_id"`
	CompetitionID  string    `json:"competition_id"`
	TeamID         string    `json:"team_id"`
	ChallengeID    string    `json:"challenge_id"`
	AssignmentID   string    `json:"assignment_id"`
	SandboxID      string    `json:"sandbox_id"`
	Generation     int64     `json:"generation"`
	AgentID        string    `json:"agent_id"`
	SensorID       string    `json:"sensor_id"`
	StartedAt      time.Time `json:"started_at"`
	FinishedAt     time.Time `json:"finished_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	AgentStepCount int       `json:"agent_step_count"`
	SyscallCount   int       `json:"syscall_count"`
	TrajectoryRef  string    `json:"trajectory_ref"`
	SyscallRef     string    `json:"syscall_ref"`
}

func (m Manifest) Bundle() observation.RolloutBundle {
	return observation.RolloutBundle{
		ID:                 m.SessionID,
		CompetitionID:      m.CompetitionID,
		TeamID:             m.TeamID,
		ChallengeID:        m.ChallengeID,
		AssignmentID:       m.AssignmentID,
		SandboxID:          m.SandboxID,
		Generation:         m.Generation,
		AgentID:            m.AgentID,
		SensorID:           m.SensorID,
		AgentSessionID:     m.SessionID,
		SensorSessionID:    m.SessionID,
		AgentTrajectoryRef: m.TrajectoryRef,
		SensorTraceRef:     m.SyscallRef,
		StartedAt:          m.StartedAt,
		FinishedAt:         m.FinishedAt,
		UpdatedAt:          m.UpdatedAt,
	}
}

func NewRecorder(root string) (*Recorder, error) {
	if root == "" || !filepath.IsAbs(root) {
		return nil, fmt.Errorf("rollout recorder root must be an absolute path")
	}
	return &Recorder{root: filepath.Clean(root)}, nil
}

func (r *Recorder) Start(config SessionConfig) (*Session, error) {
	if r == nil || r.root == "" || config.SessionID == "" || config.CompetitionID == "" || config.TeamID == "" || config.ChallengeID == "" || config.AssignmentID == "" || config.SandboxID == "" || config.Generation < 1 || config.AgentID == "" || config.SensorID == "" || config.StartedAt.IsZero() {
		return nil, fmt.Errorf("invalid rollout session configuration")
	}
	if config.WorkingDir != "" && filepath.Clean(config.WorkingDir) != r.root {
		return nil, fmt.Errorf("rollout session must stay within the recorder root")
	}
	dir := filepath.Join(r.root, config.SessionID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	trajectory, err := os.Create(filepath.Join(dir, "trajectory.jsonl"))
	if err != nil {
		return nil, err
	}
	syscalls, err := os.Create(filepath.Join(dir, "syscalls.jsonl"))
	if err != nil {
		trajectory.Close()
		return nil, err
	}
	return &Session{
		dir:           dir,
		sessionID:     config.SessionID,
		competitionID: config.CompetitionID,
		teamID:        config.TeamID,
		challengeID:   config.ChallengeID,
		assignmentID:  config.AssignmentID,
		sandboxID:     config.SandboxID,
		generation:    config.Generation,
		agentID:       config.AgentID,
		sensorID:      config.SensorID,
		startedAt:     config.StartedAt.UTC(),
		trajectory:    trajectory,
		syscalls:      syscalls,
		manifestPath:  filepath.Join(dir, "manifest.json"),
	}, nil
}

func (s *Session) RecordStep(step observation.AgentStep) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("rollout session already closed")
	}
	if step.Timestamp.IsZero() {
		step.Timestamp = s.startedAt
	}
	if step.Index < 1 {
		s.stepCount++
		step.Index = s.stepCount
	} else {
		s.stepCount = step.Index
	}
	return writeJSONLine(s.trajectory, step)
}

func (s *Session) RecordSyscall(event observation.SyscallEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("rollout session already closed")
	}
	if event.Timestamp.IsZero() {
		event.Timestamp = s.startedAt
	}
	if event.Index < 1 {
		s.syscallCount++
		event.Index = s.syscallCount
	} else {
		s.syscallCount = event.Index
	}
	return writeJSONLine(s.syscalls, event)
}

func (s *Session) Close(finishedAt time.Time) (Manifest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return s.closedManifest, nil
	}
	if finishedAt.IsZero() {
		finishedAt = time.Now().UTC()
	} else {
		finishedAt = finishedAt.UTC()
	}
	manifest := Manifest{
		SessionID:      s.sessionID,
		CompetitionID:  s.competitionID,
		TeamID:         s.teamID,
		ChallengeID:    s.challengeID,
		AssignmentID:   s.assignmentID,
		SandboxID:      s.sandboxID,
		Generation:     s.generation,
		AgentID:        s.agentID,
		SensorID:       s.sensorID,
		StartedAt:      s.startedAt,
		FinishedAt:     finishedAt,
		UpdatedAt:      finishedAt,
		AgentStepCount: s.stepCount,
		SyscallCount:   s.syscallCount,
		TrajectoryRef:  filepath.Join(s.dir, "trajectory.jsonl"),
		SyscallRef:     filepath.Join(s.dir, "syscalls.jsonl"),
	}
	if err := writeJSONFile(s.manifestPath, manifest); err != nil {
		return Manifest{}, err
	}
	if err := s.trajectory.Sync(); err != nil {
		return Manifest{}, err
	}
	if err := s.syscalls.Sync(); err != nil {
		return Manifest{}, err
	}
	if err := s.trajectory.Close(); err != nil {
		return Manifest{}, err
	}
	if err := s.syscalls.Close(); err != nil {
		return Manifest{}, err
	}
	s.closed = true
	s.closedManifest = manifest
	return manifest, nil
}

func writeJSONLine(file *os.File, value any) error {
	if file == nil {
		return errors.New("rollout session file unavailable")
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if _, err := file.Write(append(raw, '\n')); err != nil {
		return err
	}
	return nil
}

func writeJSONFile(path string, value any) error {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o600)
}
