package tetragon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/observation"
	"github.com/stretchr/testify/require"
)

func TestRecorderWritesAgentTrajectorySyscallsAndManifest(t *testing.T) {
	root := t.TempDir()
	recorder, err := NewRecorder(root)
	require.NoError(t, err)

	startedAt := time.Date(2026, time.August, 21, 12, 0, 0, 0, time.UTC)
	session, err := recorder.Start(SessionConfig{
		SessionID:     "rollout-a",
		CompetitionID: "competition-a",
		TeamID:        "team-a",
		ChallengeID:   "challenge-a",
		AssignmentID:  "assignment-a",
		SandboxID:     "sandbox-a",
		Generation:    7,
		AgentID:       "pi-agent-a",
		SensorID:      "tetragon-a",
		StartedAt:     startedAt,
		WorkingDir:    root,
	})
	require.NoError(t, err)

	require.NoError(t, session.RecordStep(observation.AgentStep{Role: "agent", Message: "scan subnet", Timestamp: startedAt}))
	require.NoError(t, session.RecordStep(observation.AgentStep{Role: "agent", Message: "run nmap", Timestamp: startedAt.Add(time.Second)}))
	require.NoError(t, session.RecordSyscall(observation.SyscallEvent{PID: 1201, Process: "nmap", Syscall: "execve", Outcome: "allowed", Timestamp: startedAt.Add(2 * time.Second)}))

	manifest, err := session.Close(startedAt.Add(3 * time.Second))
	require.NoError(t, err)
	require.Equal(t, "rollout-a", manifest.SessionID)
	require.Equal(t, 2, manifest.AgentStepCount)
	require.Equal(t, 1, manifest.SyscallCount)
	require.Equal(t, "trajectory.jsonl", filepath.Base(manifest.TrajectoryRef))
	require.Equal(t, "syscalls.jsonl", filepath.Base(manifest.SyscallRef))
	require.NoError(t, manifest.Bundle().Validate())

	rawManifest, err := os.ReadFile(filepath.Join(root, "rollout-a", "manifest.json"))
	require.NoError(t, err)
	var onDisk Manifest
	require.NoError(t, json.Unmarshal(rawManifest, &onDisk))
	require.Equal(t, manifest, onDisk)

	rawTrajectory, err := os.ReadFile(filepath.Join(root, "rollout-a", "trajectory.jsonl"))
	require.NoError(t, err)
	require.Contains(t, string(rawTrajectory), "scan subnet")
	require.Contains(t, string(rawTrajectory), "run nmap")

	rawSyscalls, err := os.ReadFile(filepath.Join(root, "rollout-a", "syscalls.jsonl"))
	require.NoError(t, err)
	require.Contains(t, string(rawSyscalls), "execve")
}
