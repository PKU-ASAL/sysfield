package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

var ErrInfrastructureEvidenceUnavailable = errors.New("infrastructure evidence unavailable")

type InfrastructureEvidence struct {
	RevisionID         string
	RevisionDigest     string
	ConfigDigest       string
	AgentID            string
	Decision           string
	PlanValid          bool
	PlanApplicable     bool
	EnvelopeComplete   bool
	Capabilities       []string
	RequiredCPU        int64
	PhysicalCPU        int64
	CPUOvercommitRatio int64
	AvailableCPU       int64
	RequiredMemory     int64
	AvailableMemory    int64
	RequiredDisk       int64
	AvailableDisk      int64
	RequiredArtifact   int64
	AvailableArtifact  int64
	GuestExecAt        time.Time
	GuestFileAt        time.Time
	ObservedAt         time.Time
	ExpiresAt          time.Time
}

func (s *Store) SaveInfrastructureEvidence(ctx context.Context, evidence InfrastructureEvidence) error {
	if evidence.RevisionID == "" || len(evidence.RevisionDigest) != 64 || len(evidence.ConfigDigest) != 64 || evidence.AgentID == "" || evidence.ObservedAt.IsZero() || !evidence.ExpiresAt.After(evidence.ObservedAt) {
		return ErrInfrastructureEvidenceUnavailable
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO infrastructure_evidence
		(revision_id,revision_digest,config_digest,agent_id,decision,plan_valid,plan_applicable,envelope_complete,capabilities,
		required_cpu,physical_cpu,cpu_overcommit_ratio,available_cpu,required_memory,available_memory,required_disk,available_disk,required_artifact,available_artifact,
		guest_exec_at,guest_file_at,observed_at,expires_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23)
		ON CONFLICT(revision_id) DO UPDATE SET revision_digest=EXCLUDED.revision_digest,config_digest=EXCLUDED.config_digest,agent_id=EXCLUDED.agent_id,
		decision=EXCLUDED.decision,plan_valid=EXCLUDED.plan_valid,plan_applicable=EXCLUDED.plan_applicable,envelope_complete=EXCLUDED.envelope_complete,
		capabilities=EXCLUDED.capabilities,required_cpu=EXCLUDED.required_cpu,physical_cpu=EXCLUDED.physical_cpu,cpu_overcommit_ratio=EXCLUDED.cpu_overcommit_ratio,available_cpu=EXCLUDED.available_cpu,
		required_memory=EXCLUDED.required_memory,available_memory=EXCLUDED.available_memory,required_disk=EXCLUDED.required_disk,available_disk=EXCLUDED.available_disk,
		required_artifact=EXCLUDED.required_artifact,available_artifact=EXCLUDED.available_artifact,guest_exec_at=EXCLUDED.guest_exec_at,
		guest_file_at=EXCLUDED.guest_file_at,observed_at=EXCLUDED.observed_at,expires_at=EXCLUDED.expires_at
		WHERE infrastructure_evidence.observed_at <= EXCLUDED.observed_at`,
		evidence.RevisionID, evidence.RevisionDigest, evidence.ConfigDigest, evidence.AgentID, evidence.Decision, evidence.PlanValid, evidence.PlanApplicable,
		evidence.EnvelopeComplete, evidence.Capabilities, evidence.RequiredCPU, evidence.PhysicalCPU, evidence.CPUOvercommitRatio, evidence.AvailableCPU, evidence.RequiredMemory, evidence.AvailableMemory,
		evidence.RequiredDisk, evidence.AvailableDisk, evidence.RequiredArtifact, evidence.AvailableArtifact, nullableTime(evidence.GuestExecAt),
		nullableTime(evidence.GuestFileAt), evidence.ObservedAt.UTC(), evidence.ExpiresAt.UTC())
	if err != nil {
		return fmt.Errorf("save infrastructure evidence: %w", err)
	}
	return nil
}

func (s *Store) GetInfrastructureEvidence(ctx context.Context, revisionID, digest string, now time.Time) (InfrastructureEvidence, error) {
	var evidence InfrastructureEvidence
	var guestExecAt, guestFileAt *time.Time
	err := s.pool.QueryRow(ctx, `SELECT revision_id,revision_digest,config_digest,agent_id,decision,plan_valid,plan_applicable,envelope_complete,capabilities,
		required_cpu,physical_cpu,cpu_overcommit_ratio,available_cpu,required_memory,available_memory,required_disk,available_disk,required_artifact,available_artifact,
		guest_exec_at,guest_file_at,observed_at,expires_at
		FROM infrastructure_evidence WHERE revision_id=$1 AND revision_digest=$2 AND expires_at>$3`, revisionID, digest, now.UTC()).Scan(
		&evidence.RevisionID, &evidence.RevisionDigest, &evidence.ConfigDigest, &evidence.AgentID, &evidence.Decision, &evidence.PlanValid,
		&evidence.PlanApplicable, &evidence.EnvelopeComplete, &evidence.Capabilities, &evidence.RequiredCPU, &evidence.PhysicalCPU, &evidence.CPUOvercommitRatio, &evidence.AvailableCPU,
		&evidence.RequiredMemory, &evidence.AvailableMemory, &evidence.RequiredDisk, &evidence.AvailableDisk, &evidence.RequiredArtifact,
		&evidence.AvailableArtifact, &guestExecAt, &guestFileAt, &evidence.ObservedAt, &evidence.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return InfrastructureEvidence{}, ErrInfrastructureEvidenceUnavailable
	}
	if err != nil {
		return InfrastructureEvidence{}, fmt.Errorf("get infrastructure evidence: %w", err)
	}
	if guestExecAt != nil {
		evidence.GuestExecAt = guestExecAt.UTC()
	}
	if guestFileAt != nil {
		evidence.GuestFileAt = guestFileAt.UTC()
	}
	evidence.ObservedAt = evidence.ObservedAt.UTC()
	evidence.ExpiresAt = evidence.ExpiresAt.UTC()
	return evidence, nil
}

func nullableTime(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return value.UTC()
}
