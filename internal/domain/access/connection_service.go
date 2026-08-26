package access

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

type Ingress interface {
	PrepareAsync(context.Context, string) (AccessLease, string, error)
	RevokeAsync(context.Context, string) (AccessLease, error)
	GetAccessLease(context.Context, string) (AccessLease, error)
}

type accessProfileManager interface {
	StageAccessProfile(context.Context, string, string, string) (string, error)
	RecoverAccessProfileToken(context.Context, string, string) (string, error)
	DeleteAccessProfileSecret(context.Context, string) error
}

type ConnectionService struct {
	Store          ConnectionRepository
	Profiles       AccessProfileStore
	Ingress        Ingress
	PendingTimeout time.Duration
	Now            func() time.Time
}

type ConnectionResult struct {
	Connection Connection
	Lease      AccessLease
	Token      string
}

func (s *ConnectionService) Create(ctx context.Context, assignmentID, idempotencyKey string) (ConnectionResult, error) {
	accessStore, profiles, err := s.accessDependencies()
	if err != nil {
		return ConnectionResult{}, err
	}
	keyHash, err := idempotencyHash(idempotencyKey)
	if err != nil {
		return ConnectionResult{}, err
	}
	assignment, err := s.Store.GetAssignmentTarget(ctx, assignmentID)
	if err != nil {
		return ConnectionResult{}, err
	}
	if recovered, recoverErr := accessStore.GetConnectionAccessOperation(ctx, ConnectionOperationCreate, assignmentID, keyHash, time.Now().UTC()); recoverErr == nil {
		return s.recoverResult(ctx, profiles, recovered)
	} else if !errors.Is(recoverErr, sandbox.ErrNotFound) {
		return ConnectionResult{}, recoverErr
	}
	if _, err = s.Store.GetConnectionByAssignment(ctx, assignmentID); err == nil {
		return ConnectionResult{}, sandbox.ErrAlreadyExists
	} else if !errors.Is(err, sandbox.ErrNotFound) {
		return ConnectionResult{}, err
	}
	for attempt := 0; attempt < 64; attempt++ {
		lease, profile, token, err := s.prepareLeaseProfile(ctx, assignment.SandboxID)
		if err != nil {
			return ConnectionResult{}, err
		}
		secretRef, err := profiles.StageAccessProfile(ctx, lease.ID(), token, profile)
		if err != nil {
			return ConnectionResult{}, err
		}
		connectionID, err := randomID(8)
		if err != nil {
			_ = profiles.DeleteAccessProfileSecret(ctx, secretRef)
			return ConnectionResult{}, err
		}
		connection, err := NewConnection("conn-"+connectionID, assignment.ID, assignment.SandboxID, lease.ID(), lease.ExpiresAt())
		if err != nil {
			_ = profiles.DeleteAccessProfileSecret(ctx, secretRef)
			return ConnectionResult{}, err
		}
		request := connectionAccessRequest(connection, lease, token, secretRef, ConnectionOperation{Type: ConnectionOperationCreate, AssignmentID: assignment.ID, ConnectionID: connection.ID, LeaseID: lease.ID(), IdempotencyKeyHash: keyHash})
		if err = accessStore.CreateConnectionAccess(ctx, request); err == nil {
			return ConnectionResult{Connection: connection, Lease: lease, Token: token}, nil
		}
		if recovered, handled, recoverErr := s.resolveAccessWrite(ctx, accessStore, profiles, ConnectionOperationCreate, assignmentID, keyHash, secretRef, err); handled {
			return recovered, recoverErr
		}
		if _, existingErr := s.Store.GetConnectionByAssignment(ctx, assignmentID); existingErr == nil {
			return ConnectionResult{}, sandbox.ErrAlreadyExists
		} else if !errors.Is(existingErr, sandbox.ErrNotFound) {
			return ConnectionResult{}, existingErr
		}
		if !errors.Is(err, sandbox.ErrAlreadyExists) {
			return ConnectionResult{}, err
		}
	}
	return ConnectionResult{}, sandbox.ErrConflict
}

func (s *ConnectionService) Rotate(ctx context.Context, connectionID, idempotencyKey string) (ConnectionResult, error) {
	accessStore, profiles, err := s.accessDependencies()
	if err != nil {
		return ConnectionResult{}, err
	}
	keyHash, err := idempotencyHash(idempotencyKey)
	if err != nil {
		return ConnectionResult{}, err
	}
	if recovered, recoverErr := accessStore.GetConnectionAccessOperation(ctx, ConnectionOperationRotate, connectionID, keyHash, time.Now().UTC()); recoverErr == nil {
		return s.recoverResult(ctx, profiles, recovered)
	} else if !errors.Is(recoverErr, sandbox.ErrNotFound) {
		return ConnectionResult{}, recoverErr
	}
	c, err := s.Store.GetConnection(ctx, connectionID)
	if err != nil {
		return ConnectionResult{}, err
	}
	if c.State != ConnectionActive {
		return ConnectionResult{}, sandbox.ErrConflict
	}
	expected := c.Version
	for attempt := 0; attempt < 64; attempt++ {
		lease, profile, token, err := s.prepareLeaseProfile(ctx, c.SandboxID)
		if err != nil {
			return ConnectionResult{}, err
		}
		rotating := c
		if err = rotating.BeginRotation(lease.ID(), lease.ExpiresAt()); err != nil {
			return ConnectionResult{}, err
		}
		secretRef, err := profiles.StageAccessProfile(ctx, lease.ID(), token, profile)
		if err != nil {
			return ConnectionResult{}, err
		}
		request := connectionAccessRequest(rotating, lease, token, secretRef, ConnectionOperation{Type: ConnectionOperationRotate, AssignmentID: c.AssignmentID, ConnectionID: c.ID, LeaseID: lease.ID(), IdempotencyKeyHash: keyHash})
		if err = accessStore.UpdateConnectionAccess(ctx, request, expected, ""); err == nil {
			return ConnectionResult{Connection: rotating, Lease: lease, Token: token}, nil
		}
		if recovered, handled, recoverErr := s.resolveAccessWrite(ctx, accessStore, profiles, ConnectionOperationRotate, connectionID, keyHash, secretRef, err); handled {
			return recovered, recoverErr
		}
		if !errors.Is(err, sandbox.ErrAlreadyExists) {
			return ConnectionResult{}, err
		}
	}
	return ConnectionResult{}, sandbox.ErrConflict
}

func (s *ConnectionService) Retry(ctx context.Context, connectionID, idempotencyKey string) (ConnectionResult, error) {
	accessStore, profiles, err := s.accessDependencies()
	if err != nil {
		return ConnectionResult{}, err
	}
	keyHash, err := idempotencyHash(idempotencyKey)
	if err != nil {
		return ConnectionResult{}, err
	}
	if recovered, recoverErr := accessStore.GetConnectionAccessOperation(ctx, ConnectionOperationRetry, connectionID, keyHash, time.Now().UTC()); recoverErr == nil {
		return s.recoverResult(ctx, profiles, recovered)
	} else if !errors.Is(recoverErr, sandbox.ErrNotFound) {
		return ConnectionResult{}, recoverErr
	}
	c, err := s.Store.GetConnection(ctx, connectionID)
	if err != nil {
		return ConnectionResult{}, err
	}
	if c.State != ConnectionFailed {
		return ConnectionResult{}, sandbox.ErrConflict
	}
	expected := c.Version
	for attempt := 0; attempt < 64; attempt++ {
		lease, profile, token, err := s.prepareLeaseProfile(ctx, c.SandboxID)
		if err != nil {
			return ConnectionResult{}, err
		}
		retrying := c
		oldPending, err := retrying.Retry(lease.ID(), lease.ExpiresAt())
		if err != nil {
			return ConnectionResult{}, err
		}
		secretRef, err := profiles.StageAccessProfile(ctx, lease.ID(), token, profile)
		if err != nil {
			return ConnectionResult{}, err
		}
		request := connectionAccessRequest(retrying, lease, token, secretRef, ConnectionOperation{Type: ConnectionOperationRetry, AssignmentID: c.AssignmentID, ConnectionID: c.ID, LeaseID: lease.ID(), IdempotencyKeyHash: keyHash})
		if err = accessStore.UpdateConnectionAccess(ctx, request, expected, oldPending); err == nil {
			return ConnectionResult{Connection: retrying, Lease: lease, Token: token}, nil
		}
		if recovered, handled, recoverErr := s.resolveAccessWrite(ctx, accessStore, profiles, ConnectionOperationRetry, connectionID, keyHash, secretRef, err); handled {
			return recovered, recoverErr
		}
		if !errors.Is(err, sandbox.ErrAlreadyExists) {
			return ConnectionResult{}, err
		}
	}
	return ConnectionResult{}, sandbox.ErrConflict
}

func (s *ConnectionService) Revoke(ctx context.Context, id string) (Connection, error) {
	c, err := s.Store.GetConnection(ctx, id)
	if err != nil {
		return c, err
	}
	if c.State == ConnectionRevoked {
		return c, nil
	}
	expected := c.Version
	if err = c.BeginRevoke(); err != nil {
		return c, err
	}
	if err = s.Store.UpdateConnection(ctx, c, expected); err != nil {
		return c, err
	}
	for _, leaseID := range []string{c.CurrentLeaseID, c.PendingLeaseID} {
		if leaseID == "" {
			continue
		}
		_ = s.Profiles.DiscardAccessProfile(ctx, leaseID)
		if _, revokeErr := s.Ingress.RevokeAsync(ctx, leaseID); revokeErr != nil && !errors.Is(revokeErr, sandbox.ErrConflict) {
			return c, revokeErr
		}
	}
	return c, err
}

func (s *ConnectionService) Reconcile(ctx context.Context) (int, error) {
	store, ok := s.Store.(ConnectionReconcileStore)
	if !ok {
		return 0, errors.New("connection store does not support durable reconciliation")
	}
	now := time.Now().UTC()
	if s.Now != nil {
		now = s.Now().UTC()
	}
	const pageSize = 1000
	afterID := ""
	count := 0
	var reconcileErrors []error
	for {
		connections, err := store.ListConnectionsPage(ctx, afterID, pageSize)
		if err != nil {
			return count, errors.Join(append(reconcileErrors, err)...)
		}
		if len(connections) == 0 {
			return count, errors.Join(reconcileErrors...)
		}
		nextCursor := connections[len(connections)-1].ID
		if nextCursor <= afterID {
			return count, errors.Join(append(reconcileErrors, fmt.Errorf("connection cursor did not advance: after %q, got %q", afterID, nextCursor))...)
		}
		for _, c := range connections {
			changed, reconcileErr := s.reconcileConnection(ctx, store, c, now)
			if reconcileErr != nil {
				if !errors.Is(reconcileErr, sandbox.ErrConflict) {
					reconcileErrors = append(reconcileErrors, fmt.Errorf("reconcile connection %q: %w", c.ID, reconcileErr))
				}
				continue
			}
			if changed {
				count++
			}
		}
		if len(connections) < pageSize {
			return count, errors.Join(reconcileErrors...)
		}
		afterID = nextCursor
	}
}

func (s *ConnectionService) reconcileConnection(ctx context.Context, store ConnectionReconcileStore, c Connection, now time.Time) (bool, error) {
	switch c.State {
	case ConnectionActive:
		lease, err := s.Ingress.GetAccessLease(ctx, c.CurrentLeaseID)
		if err == nil && lease.State() == AccessActive && lease.ExpiresAt().After(now) {
			return false, nil
		}
		if err != nil && !errors.Is(err, sandbox.ErrNotFound) {
			return false, err
		}
		expected := c.Version
		c.MarkFailed()
		if err = s.Store.UpdateConnection(ctx, c, expected); err != nil {
			return false, err
		}
		_ = s.Profiles.DiscardAccessProfile(ctx, c.CurrentLeaseID)
		return true, nil
	case ConnectionConfiguring, ConnectionRotating:
		pendingID := c.PendingLeaseID
		lease, err := s.Ingress.GetAccessLease(ctx, pendingID)
		if err != nil {
			return false, err
		}
		if lease.State() == AccessActive {
			expected := c.Version
			old, promoteErr := c.PromotePending()
			if promoteErr != nil {
				return false, promoteErr
			}
			if old == "" {
				err = s.Store.UpdateConnection(ctx, c, expected)
			} else if promotionStore, ok := s.Store.(ConnectionPromotionStore); ok {
				err = promotionStore.PromoteConnectionWithLeaseRevoke(ctx, c, expected, old)
			} else {
				err = errors.New("connection store does not support durable promotion")
			}
			if err != nil {
				return false, err
			}
			if old != "" {
				_ = s.Profiles.DiscardAccessProfile(ctx, old)
			}
			return true, nil
		}
		if lease.State() == AccessFailed || lease.State() == AccessRevoked {
			return s.compensatePending(ctx, store, c, pendingID, now)
		}
		if !s.pendingTimedOut(c, now) {
			return false, nil
		}
		return s.compensatePending(ctx, store, c, pendingID, now)
	case ConnectionRevoking:
		allRevoked := true
		for _, leaseID := range []string{c.CurrentLeaseID, c.PendingLeaseID} {
			if leaseID == "" {
				continue
			}
			lease, err := s.Ingress.GetAccessLease(ctx, leaseID)
			if err != nil {
				return false, err
			}
			if lease.State() != AccessRevoked {
				allRevoked = false
				if _, err = s.Ingress.RevokeAsync(ctx, leaseID); err != nil && !errors.Is(err, sandbox.ErrConflict) {
					return false, err
				}
			}
		}
		if !allRevoked {
			return false, nil
		}
		expected := c.Version
		if err := c.MarkRevoked(); err != nil {
			return false, err
		}
		if err := s.Store.UpdateConnection(ctx, c, expected); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
}

func (s *ConnectionService) compensatePending(ctx context.Context, store ConnectionReconcileStore, c Connection, pendingID string, now time.Time) (bool, error) {
	expected := c.Version
	if c.State == ConnectionRotating {
		current, err := s.Ingress.GetAccessLease(ctx, c.CurrentLeaseID)
		if err != nil {
			return false, err
		}
		if current.State() == AccessActive && current.ExpiresAt().After(now) {
			if _, err = c.CompensatePendingTimeout(current.ExpiresAt()); err != nil {
				return false, err
			}
		} else {
			c.MarkFailed()
		}
	} else {
		c.MarkFailed()
	}
	if err := store.CompensateConnectionTimeout(ctx, c, expected, pendingID); err != nil {
		return false, err
	}
	if err := s.Profiles.DiscardAccessProfile(ctx, pendingID); err != nil {
		return true, err
	}
	return true, nil
}

func (s *ConnectionService) pendingTimedOut(c Connection, now time.Time) bool {
	timeout := s.PendingTimeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	return !c.UpdatedAt.After(now.Add(-timeout))
}

func (s *ConnectionService) prepareLeaseProfile(ctx context.Context, sandboxID string) (AccessLease, string, string, error) {
	if s.Store == nil || s.Profiles == nil || s.Ingress == nil {
		return AccessLease{}, "", "", errors.New("connection service unavailable")
	}
	lease, profile, err := s.Ingress.PrepareAsync(ctx, sandboxID)
	if err != nil {
		return lease, "", "", err
	}
	token, err := randomID(24)
	return lease, profile, token, err
}

func (s *ConnectionService) accessDependencies() (ConnectionAccessStore, accessProfileManager, error) {
	store, storeOK := s.Store.(ConnectionAccessStore)
	profiles, profileOK := s.Profiles.(accessProfileManager)
	if !storeOK || !profileOK || s.Ingress == nil {
		return nil, nil, errors.New("connection service unavailable")
	}
	return store, profiles, nil
}

func connectionAccessRequest(connection Connection, lease AccessLease, token, secretRef string, operation ConnectionOperation) ConnectionAccessRequest {
	return ConnectionAccessRequest{
		Connection: connection,
		Lease:      lease,
		Job:        AccessJob{LeaseID: lease.ID(), SandboxID: lease.SandboxID(), Generation: lease.SandboxGeneration()},
		Profile: AccessProfileMetadata{
			TokenHash: profileTokenHash(token), SecretRef: secretRef, ExpiresAt: profileExpiry(lease.ExpiresAt()),
		},
		Operation: operation,
	}
}

func (s *ConnectionService) recoverResult(ctx context.Context, profiles accessProfileManager, recovered ConnectionAccessResult) (ConnectionResult, error) {
	if !recovered.ProfileAvailable {
		return ConnectionResult{}, sandbox.ErrConflict
	}
	leaseID := recovered.Lease.ID()
	if !recovered.Connection.CanRecoverAccessProfile(leaseID) {
		return ConnectionResult{}, sandbox.ErrConflict
	}
	token, err := profiles.RecoverAccessProfileToken(ctx, recovered.Lease.ID(), recovered.SecretRef)
	if err != nil {
		return ConnectionResult{}, err
	}
	return ConnectionResult{Connection: recovered.Connection, Lease: recovered.Lease, Token: token}, nil
}

func (s *ConnectionService) resolveAccessWrite(ctx context.Context, store ConnectionAccessStore, profiles accessProfileManager, operation ConnectionOperationType, scope, keyHash, stagedRef string, writeErr error) (ConnectionResult, bool, error) {
	recovered, recoverErr := store.GetConnectionAccessOperation(ctx, operation, scope, keyHash, time.Now().UTC())
	if recoverErr == nil {
		if recovered.SecretRef != stagedRef {
			if deleteErr := profiles.DeleteAccessProfileSecret(ctx, stagedRef); deleteErr != nil {
				return ConnectionResult{}, true, errors.Join(writeErr, deleteErr)
			}
		}
		result, err := s.recoverResult(ctx, profiles, recovered)
		return result, true, err
	}
	if !errors.Is(recoverErr, sandbox.ErrNotFound) {
		return ConnectionResult{}, true, errors.Join(writeErr, recoverErr)
	}
	if deleteErr := profiles.DeleteAccessProfileSecret(ctx, stagedRef); deleteErr != nil {
		return ConnectionResult{}, true, errors.Join(writeErr, deleteErr)
	}
	return ConnectionResult{}, false, nil
}

func idempotencyHash(key string) (string, error) {
	if key == "" || len(key) > 256 {
		return "", sandbox.ErrConflict
	}
	digest := sha256.Sum256([]byte(key))
	return hex.EncodeToString(digest[:]), nil
}

func profileTokenHash(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

func randomID(bytes int) (string, error) {
	raw := make([]byte, bytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func profileExpiry(leaseExpiry time.Time) time.Time {
	expires := time.Now().UTC().Add(5 * time.Minute)
	if leaseExpiry.Before(expires) {
		return leaseExpiry
	}
	return expires
}
