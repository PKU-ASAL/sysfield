package core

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
	ID          string    `json:"id"`
	TeamID      string    `json:"team_id"`
	ChallengeID string    `json:"challenge_id"`
	SandboxID   string    `json:"sandbox_id"`
	CreatedAt   time.Time `json:"created_at"`
}

type ConnectionState string

const (
	ConnectionConfiguring ConnectionState = "configuring"
	ConnectionActive      ConnectionState = "active"
	ConnectionRotating    ConnectionState = "rotating"
	ConnectionRevoking    ConnectionState = "revoking"
	ConnectionRevoked     ConnectionState = "revoked"
	ConnectionFailed      ConnectionState = "failed"
)

type Connection struct {
	ID, AssignmentID, SandboxID    string
	CurrentLeaseID, PendingLeaseID string
	State                          ConnectionState
	ExpiresAt                      time.Time
	Version                        int64
	CreatedAt, UpdatedAt           time.Time
}

func NewConnection(id string, assignment Assignment, pendingLeaseID string, expiresAt time.Time) (Connection, error) {
	now := time.Now().UTC()
	connection := Connection{ID: id, AssignmentID: assignment.ID, SandboxID: assignment.SandboxID, PendingLeaseID: pendingLeaseID, State: ConnectionConfiguring, ExpiresAt: expiresAt, CreatedAt: now, UpdatedAt: now}
	return RehydrateConnection(connection)
}

func RehydrateConnection(c Connection) (Connection, error) {
	if c.ID == "" || c.AssignmentID == "" || c.SandboxID == "" || c.Version < 0 || c.CreatedAt.IsZero() || c.UpdatedAt.IsZero() || c.ExpiresAt.IsZero() {
		return Connection{}, ErrInvalidCompetitionResource
	}
	switch c.State {
	case ConnectionConfiguring, ConnectionActive, ConnectionRotating, ConnectionRevoking, ConnectionRevoked, ConnectionFailed:
	default:
		return Connection{}, ErrInvalidCompetitionResource
	}
	if (c.State == ConnectionConfiguring || c.State == ConnectionRotating) && c.PendingLeaseID == "" {
		return Connection{}, ErrInvalidCompetitionResource
	}
	if c.State == ConnectionActive && c.CurrentLeaseID == "" {
		return Connection{}, ErrInvalidCompetitionResource
	}
	return c, nil
}

func (c *Connection) BeginRotation(leaseID string, expiresAt time.Time) error {
	if c.State != ConnectionActive || leaseID == "" {
		return ErrInvalidTransition
	}
	c.PendingLeaseID, c.ExpiresAt, c.State = leaseID, expiresAt, ConnectionRotating
	c.bump()
	return nil
}

func (c *Connection) PromotePending() (string, error) {
	if (c.State != ConnectionConfiguring && c.State != ConnectionRotating) || c.PendingLeaseID == "" {
		return "", ErrInvalidTransition
	}
	old := c.CurrentLeaseID
	c.CurrentLeaseID, c.PendingLeaseID, c.State = c.PendingLeaseID, "", ConnectionActive
	c.bump()
	return old, nil
}

func (c *Connection) BeginRevoke() error {
	if c.State == ConnectionRevoked {
		return nil
	}
	if c.CurrentLeaseID == "" && c.PendingLeaseID == "" {
		return ErrInvalidTransition
	}
	c.State = ConnectionRevoking
	c.bump()
	return nil
}

func (c *Connection) MarkRevoked() error {
	if c.State != ConnectionRevoking {
		return ErrInvalidTransition
	}
	c.State = ConnectionRevoked
	c.bump()
	return nil
}

func (c *Connection) MarkFailed() {
	c.State = ConnectionFailed
	c.bump()
}

func (c *Connection) CompensatePendingTimeout(currentExpiresAt time.Time) (string, error) {
	if (c.State != ConnectionConfiguring && c.State != ConnectionRotating) || c.PendingLeaseID == "" {
		return "", ErrInvalidTransition
	}
	pending := c.PendingLeaseID
	if c.State == ConnectionRotating {
		if c.CurrentLeaseID == "" || currentExpiresAt.IsZero() {
			return "", ErrInvalidTransition
		}
		c.PendingLeaseID = ""
		c.State = ConnectionActive
		c.ExpiresAt = currentExpiresAt
		c.bump()
		return pending, nil
	}
	c.MarkFailed()
	return pending, nil
}

func (c Connection) CanRecoverAccessProfile(leaseID string) bool {
	if leaseID == "" {
		return false
	}
	switch c.State {
	case ConnectionConfiguring, ConnectionRotating:
		return c.PendingLeaseID == leaseID
	case ConnectionActive:
		return c.CurrentLeaseID == leaseID
	default:
		return false
	}
}

func (c *Connection) Retry(leaseID string, expiresAt time.Time) (string, error) {
	if c.State != ConnectionFailed || leaseID == "" || expiresAt.IsZero() {
		return "", ErrInvalidTransition
	}
	old := c.PendingLeaseID
	c.PendingLeaseID = leaseID
	c.ExpiresAt = expiresAt
	if c.CurrentLeaseID == "" {
		c.State = ConnectionConfiguring
	} else {
		c.State = ConnectionRotating
	}
	c.bump()
	return old, nil
}

func (c *Connection) bump() { c.Version++; c.UpdatedAt = time.Now().UTC() }
