package competition

import (
	"context"
	"errors"
	"time"
)

var ErrInvalidCompetitionResource = errors.New("invalid competition resource")

type AuditMetadata struct {
	ActorType, ActorID, Action, ResourceType, ResourceID string
}

type auditMetadataContextKey struct{}

func WithAuditMetadata(ctx context.Context, metadata AuditMetadata) context.Context {
	return context.WithValue(ctx, auditMetadataContextKey{}, metadata)
}

func AuditMetadataFromContext(ctx context.Context) (AuditMetadata, bool) {
	metadata, ok := ctx.Value(auditMetadataContextKey{}).(AuditMetadata)
	return metadata, ok
}

type Team struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	TokenHash []byte `json:"-"`
}

type Challenge struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	RevisionID string `json:"revision_id"`
}

type Assignment struct {
	ID                string    `json:"id"`
	TeamID            string    `json:"team_id"`
	ChallengeID       string    `json:"challenge_id"`
	SandboxID         string    `json:"sandbox_id"`
	SandboxGeneration int64     `json:"sandbox_generation,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
}
