package connection

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/pku-asal/cyberfield/internal/core"
)

type Ingress interface {
	PrepareAsync(context.Context, string) (core.AccessLease, string, error)
	RevokeAsync(context.Context, string) (core.AccessLease, error)
	GetAccessLease(context.Context, string) (core.AccessLease, error)
}

type accessProfileManager interface {
	StageAccessProfile(context.Context, string, string, string) (string, error)
	RecoverAccessProfileToken(context.Context, string, string) (string, error)
	DeleteAccessProfileSecret(context.Context, string) error
}

type Service struct {
	Store          core.CompetitionRepository
	Profiles       core.AccessProfileStore
	Ingress        Ingress
	PendingTimeout time.Duration
	Now            func() time.Time
}

type Result struct {
	Connection core.Connection
	Lease      core.AccessLease
	Token      string
}

func (s *Service) Create(ctx context.Context, assignmentID, idempotencyKey string) (Result, error) {
	accessStore, profiles, err := s.accessDependencies()
	if err != nil {
		return Result{}, err
	}
	keyHash, err := idempotencyHash(idempotencyKey)
	if err != nil {
		return Result{}, err
	}
	assignment, err := s.Store.GetAssignment(ctx, assignmentID)
	if err != nil {
		return Result{}, err
	}
	if recovered, recoverErr := accessStore.GetConnectionAccessOperation(ctx, core.ConnectionOperationCreate, assignmentID, keyHash, time.Now().UTC()); recoverErr == nil {
		return s.recoverResult(ctx, profiles, recovered)
	} else if !errors.Is(recoverErr, core.ErrNotFound) {
		return Result{}, recoverErr
	}
	if _, err = s.Store.GetConnectionByAssignment(ctx, assignmentID); err == nil {
		return Result{}, core.ErrAlreadyExists
	} else if !errors.Is(err, core.ErrNotFound) {
		return Result{}, err
	}
	for attempt := 0; attempt < 64; attempt++ {
		lease, profile, token, err := s.prepareLeaseProfile(ctx, assignment.SandboxID)
		if err != nil {
			return Result{}, err
		}
		secretRef, err := profiles.StageAccessProfile(ctx, lease.ID(), token, profile)
		if err != nil {
			return Result{}, err
		}
		connectionID, err := randomID(8)
		if err != nil {
			_ = profiles.DeleteAccessProfileSecret(ctx, secretRef)
			return Result{}, err
		}
		connection, err := core.NewConnection("conn-"+connectionID, assignment, lease.ID(), lease.ExpiresAt())
		if err != nil {
			_ = profiles.DeleteAccessProfileSecret(ctx, secretRef)
			return Result{}, err
		}
		request := connectionAccessRequest(connection, lease, token, secretRef, core.ConnectionOperation{Type: core.ConnectionOperationCreate, AssignmentID: assignment.ID, ConnectionID: connection.ID, LeaseID: lease.ID(), IdempotencyKeyHash: keyHash})
		if err = accessStore.CreateConnectionAccess(ctx, request); err == nil {
			return Result{Connection: connection, Lease: lease, Token: token}, nil
		}
		if recovered, handled, recoverErr := s.resolveAccessWrite(ctx, accessStore, profiles, core.ConnectionOperationCreate, assignmentID, keyHash, secretRef, err); handled {
			return recovered, recoverErr
		}
		if _, existingErr := s.Store.GetConnectionByAssignment(ctx, assignmentID); existingErr == nil {
			return Result{}, core.ErrAlreadyExists
		} else if !errors.Is(existingErr, core.ErrNotFound) {
			return Result{}, existingErr
		}
		if !errors.Is(err, core.ErrAlreadyExists) {
			return Result{}, err
		}
	}
	return Result{}, core.ErrConflict
}

func (s *Service) Rotate(ctx context.Context, connectionID, idempotencyKey string) (Result, error) {
	accessStore, profiles, err := s.accessDependencies()
	if err != nil {
		return Result{}, err
	}
	keyHash, err := idempotencyHash(idempotencyKey)
	if err != nil {
		return Result{}, err
	}
	if recovered, recoverErr := accessStore.GetConnectionAccessOperation(ctx, core.ConnectionOperationRotate, connectionID, keyHash, time.Now().UTC()); recoverErr == nil {
		return s.recoverResult(ctx, profiles, recovered)
	} else if !errors.Is(recoverErr, core.ErrNotFound) {
		return Result{}, recoverErr
	}
	c, err := s.Store.GetConnection(ctx, connectionID)
	if err != nil {
		return Result{}, err
	}
	if c.State != core.ConnectionActive {
		return Result{}, core.ErrConflict
	}
	expected := c.Version
	for attempt := 0; attempt < 64; attempt++ {
		lease, profile, token, err := s.prepareLeaseProfile(ctx, c.SandboxID)
		if err != nil {
			return Result{}, err
		}
		rotating := c
		if err = rotating.BeginRotation(lease.ID(), lease.ExpiresAt()); err != nil {
			return Result{}, err
		}
		secretRef, err := profiles.StageAccessProfile(ctx, lease.ID(), token, profile)
		if err != nil {
			return Result{}, err
		}
		request := connectionAccessRequest(rotating, lease, token, secretRef, core.ConnectionOperation{Type: core.ConnectionOperationRotate, AssignmentID: c.AssignmentID, ConnectionID: c.ID, LeaseID: lease.ID(), IdempotencyKeyHash: keyHash})
		if err = accessStore.UpdateConnectionAccess(ctx, request, expected, ""); err == nil {
			return Result{Connection: rotating, Lease: lease, Token: token}, nil
		}
		if recovered, handled, recoverErr := s.resolveAccessWrite(ctx, accessStore, profiles, core.ConnectionOperationRotate, connectionID, keyHash, secretRef, err); handled {
			return recovered, recoverErr
		}
		if !errors.Is(err, core.ErrAlreadyExists) {
			return Result{}, err
		}
	}
	return Result{}, core.ErrConflict
}

func (s *Service) Retry(ctx context.Context, connectionID, idempotencyKey string) (Result, error) {
	accessStore, profiles, err := s.accessDependencies()
	if err != nil {
		return Result{}, err
	}
	keyHash, err := idempotencyHash(idempotencyKey)
	if err != nil {
		return Result{}, err
	}
	if recovered, recoverErr := accessStore.GetConnectionAccessOperation(ctx, core.ConnectionOperationRetry, connectionID, keyHash, time.Now().UTC()); recoverErr == nil {
		return s.recoverResult(ctx, profiles, recovered)
	} else if !errors.Is(recoverErr, core.ErrNotFound) {
		return Result{}, recoverErr
	}
	c, err := s.Store.GetConnection(ctx, connectionID)
	if err != nil {
		return Result{}, err
	}
	if c.State != core.ConnectionFailed {
		return Result{}, core.ErrConflict
	}
	expected := c.Version
	for attempt := 0; attempt < 64; attempt++ {
		lease, profile, token, err := s.prepareLeaseProfile(ctx, c.SandboxID)
		if err != nil {
			return Result{}, err
		}
		retrying := c
		oldPending, err := retrying.Retry(lease.ID(), lease.ExpiresAt())
		if err != nil {
			return Result{}, err
		}
		secretRef, err := profiles.StageAccessProfile(ctx, lease.ID(), token, profile)
		if err != nil {
			return Result{}, err
		}
		request := connectionAccessRequest(retrying, lease, token, secretRef, core.ConnectionOperation{Type: core.ConnectionOperationRetry, AssignmentID: c.AssignmentID, ConnectionID: c.ID, LeaseID: lease.ID(), IdempotencyKeyHash: keyHash})
		if err = accessStore.UpdateConnectionAccess(ctx, request, expected, oldPending); err == nil {
			return Result{Connection: retrying, Lease: lease, Token: token}, nil
		}
		if recovered, handled, recoverErr := s.resolveAccessWrite(ctx, accessStore, profiles, core.ConnectionOperationRetry, connectionID, keyHash, secretRef, err); handled {
			return recovered, recoverErr
		}
		if !errors.Is(err, core.ErrAlreadyExists) {
			return Result{}, err
		}
	}
	return Result{}, core.ErrConflict
}

func (s *Service) Revoke(ctx context.Context, id string) (core.Connection, error) {
	c, err := s.Store.GetConnection(ctx, id)
	if err != nil {
		return c, err
	}
	if c.State == core.ConnectionRevoked {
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
		if _, revokeErr := s.Ingress.RevokeAsync(ctx, leaseID); revokeErr != nil && !errors.Is(revokeErr, core.ErrConflict) {
			return c, revokeErr
		}
	}
	return c, err
}

func (s *Service) Reconcile(ctx context.Context) (int, error) {
	store, ok := s.Store.(core.ConnectionReconcileStore)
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
				if !errors.Is(reconcileErr, core.ErrConflict) {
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

func (s *Service) reconcileConnection(ctx context.Context, store core.ConnectionReconcileStore, c core.Connection, now time.Time) (bool, error) {
	switch c.State {
	case core.ConnectionActive:
		lease, err := s.Ingress.GetAccessLease(ctx, c.CurrentLeaseID)
		if err == nil && lease.State() == core.AccessActive && lease.ExpiresAt().After(now) {
			return false, nil
		}
		if err != nil && !errors.Is(err, core.ErrNotFound) {
			return false, err
		}
		expected := c.Version
		c.MarkFailed()
		if err = s.Store.UpdateConnection(ctx, c, expected); err != nil {
			return false, err
		}
		_ = s.Profiles.DiscardAccessProfile(ctx, c.CurrentLeaseID)
		return true, nil
	case core.ConnectionConfiguring, core.ConnectionRotating:
		pendingID := c.PendingLeaseID
		lease, err := s.Ingress.GetAccessLease(ctx, pendingID)
		if err != nil {
			return false, err
		}
		if lease.State() == core.AccessActive {
			expected := c.Version
			old, promoteErr := c.PromotePending()
			if promoteErr != nil {
				return false, promoteErr
			}
			if old == "" {
				err = s.Store.UpdateConnection(ctx, c, expected)
			} else if promotionStore, ok := s.Store.(core.ConnectionPromotionStore); ok {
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
		if lease.State() == core.AccessFailed || lease.State() == core.AccessRevoked {
			return s.compensatePending(ctx, store, c, pendingID, now)
		}
		if !s.pendingTimedOut(c, now) {
			return false, nil
		}
		return s.compensatePending(ctx, store, c, pendingID, now)
	case core.ConnectionRevoking:
		allRevoked := true
		for _, leaseID := range []string{c.CurrentLeaseID, c.PendingLeaseID} {
			if leaseID == "" {
				continue
			}
			lease, err := s.Ingress.GetAccessLease(ctx, leaseID)
			if err != nil {
				return false, err
			}
			if lease.State() != core.AccessRevoked {
				allRevoked = false
				if _, err = s.Ingress.RevokeAsync(ctx, leaseID); err != nil && !errors.Is(err, core.ErrConflict) {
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

func (s *Service) compensatePending(ctx context.Context, store core.ConnectionReconcileStore, c core.Connection, pendingID string, now time.Time) (bool, error) {
	expected := c.Version
	if c.State == core.ConnectionRotating {
		current, err := s.Ingress.GetAccessLease(ctx, c.CurrentLeaseID)
		if err != nil {
			return false, err
		}
		if current.State() == core.AccessActive && current.ExpiresAt().After(now) {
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

func (s *Service) pendingTimedOut(c core.Connection, now time.Time) bool {
	timeout := s.PendingTimeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	return !c.UpdatedAt.After(now.Add(-timeout))
}

func (s *Service) prepareLeaseProfile(ctx context.Context, sandboxID string) (core.AccessLease, string, string, error) {
	if s.Store == nil || s.Profiles == nil || s.Ingress == nil {
		return core.AccessLease{}, "", "", errors.New("connection service unavailable")
	}
	lease, profile, err := s.Ingress.PrepareAsync(ctx, sandboxID)
	if err != nil {
		return lease, "", "", err
	}
	token, err := randomID(24)
	return lease, profile, token, err
}

func (s *Service) accessDependencies() (core.ConnectionAccessStore, accessProfileManager, error) {
	store, storeOK := s.Store.(core.ConnectionAccessStore)
	profiles, profileOK := s.Profiles.(accessProfileManager)
	if !storeOK || !profileOK || s.Ingress == nil {
		return nil, nil, errors.New("connection service unavailable")
	}
	return store, profiles, nil
}

func connectionAccessRequest(connection core.Connection, lease core.AccessLease, token, secretRef string, operation core.ConnectionOperation) core.ConnectionAccessRequest {
	return core.ConnectionAccessRequest{
		Connection: connection,
		Lease:      lease,
		Job:        core.AccessJob{LeaseID: lease.ID(), SandboxID: lease.SandboxID(), Generation: lease.SandboxGeneration()},
		Profile: core.AccessProfileMetadata{
			TokenHash: profileTokenHash(token), SecretRef: secretRef, ExpiresAt: profileExpiry(lease.ExpiresAt()),
		},
		Operation: operation,
	}
}

func (s *Service) recoverResult(ctx context.Context, profiles accessProfileManager, recovered core.ConnectionAccessResult) (Result, error) {
	if !recovered.ProfileAvailable {
		return Result{}, core.ErrConflict
	}
	leaseID := recovered.Lease.ID()
	if !recovered.Connection.CanRecoverAccessProfile(leaseID) {
		return Result{}, core.ErrConflict
	}
	token, err := profiles.RecoverAccessProfileToken(ctx, recovered.Lease.ID(), recovered.SecretRef)
	if err != nil {
		return Result{}, err
	}
	return Result{Connection: recovered.Connection, Lease: recovered.Lease, Token: token}, nil
}

func (s *Service) resolveAccessWrite(ctx context.Context, store core.ConnectionAccessStore, profiles accessProfileManager, operation core.ConnectionOperationType, scope, keyHash, stagedRef string, writeErr error) (Result, bool, error) {
	recovered, recoverErr := store.GetConnectionAccessOperation(ctx, operation, scope, keyHash, time.Now().UTC())
	if recoverErr == nil {
		if recovered.SecretRef != stagedRef {
			if deleteErr := profiles.DeleteAccessProfileSecret(ctx, stagedRef); deleteErr != nil {
				return Result{}, true, errors.Join(writeErr, deleteErr)
			}
		}
		result, err := s.recoverResult(ctx, profiles, recovered)
		return result, true, err
	}
	if !errors.Is(recoverErr, core.ErrNotFound) {
		return Result{}, true, errors.Join(writeErr, recoverErr)
	}
	if deleteErr := profiles.DeleteAccessProfileSecret(ctx, stagedRef); deleteErr != nil {
		return Result{}, true, errors.Join(writeErr, deleteErr)
	}
	return Result{}, false, nil
}

func idempotencyHash(key string) (string, error) {
	if key == "" || len(key) > 256 {
		return "", core.ErrConflict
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
