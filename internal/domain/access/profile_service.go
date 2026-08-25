package access

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

type SecretStore interface {
	Put(context.Context, string, []byte) (string, error)
	Get(context.Context, string, string) ([]byte, error)
	Delete(context.Context, string) error
}

func (s *ProfileService) DiscardAccessProfile(ctx context.Context, leaseID string) error {
	return s.Records.QueueAccessProfileCleanupsForLease(ctx, leaseID)
}

type ProfileService struct {
	Records AccessProfileRecordStore
	Secrets SecretStore
}

type accessProfileEnvelope struct {
	Version int    `json:"version"`
	Token   string `json:"token"`
	Profile string `json:"profile"`
}

func (s *ProfileService) StageAccessProfile(ctx context.Context, leaseID, token, profile string) (string, error) {
	if leaseID == "" || token == "" || profile == "" {
		return "", sandbox.ErrConflict
	}
	raw, err := json.Marshal(accessProfileEnvelope{Version: 1, Token: token, Profile: profile})
	if err != nil {
		return "", err
	}
	return s.Secrets.Put(ctx, "access-profile:"+leaseID, raw)
}

func (s *ProfileService) RecoverAccessProfileToken(ctx context.Context, leaseID, ref string) (string, error) {
	raw, err := s.Secrets.Get(ctx, "access-profile:"+leaseID, ref)
	if err != nil {
		return "", err
	}
	envelope, ok := decodeAccessProfileEnvelope(raw)
	if !ok || envelope.Token == "" {
		return "", sandbox.ErrNotFound
	}
	return envelope.Token, nil
}

func (s *ProfileService) DeleteAccessProfileSecret(ctx context.Context, ref string) error {
	return s.Secrets.Delete(ctx, ref)
}

func (s *ProfileService) PutAccessProfile(ctx context.Context, token, leaseID, value string, expires time.Time) error {
	ref, err := s.StageAccessProfile(ctx, leaseID, token, value)
	if err != nil {
		return err
	}
	if err = s.Records.PutAccessProfileRecord(ctx, token, leaseID, ref, expires); err != nil {
		deleteErr := s.Secrets.Delete(ctx, ref)
		if deleteErr == nil {
			return err
		}
		queueErr := s.Records.QueueAccessProfileCleanup(ctx, AccessProfileCleanup{LeaseID: leaseID, SecretRef: ref})
		return errors.Join(err, deleteErr, queueErr)
	}
	return nil
}
func (s *ProfileService) ConsumeAccessProfile(ctx context.Context, leaseID, token string, now time.Time) (string, error) {
	ref, err := s.Records.GetAccessProfileRecord(ctx, leaseID, token, now)
	if err != nil {
		return "", err
	}
	raw, err := s.Secrets.Get(ctx, "access-profile:"+leaseID, ref)
	if err != nil {
		return "", err
	}
	claimedRef, err := s.Records.ConsumeAccessProfileRecordAndQueueCleanup(ctx, leaseID, token, now)
	if err != nil {
		return "", err
	}
	if claimedRef != ref {
		return "", fmt.Errorf("access profile secret reference changed")
	}
	if envelope, ok := decodeAccessProfileEnvelope(raw); ok {
		return envelope.Profile, nil
	}
	return string(raw), nil
}

func (s *ProfileService) ReconcileAccessProfileCleanups(ctx context.Context, limit int) (int, error) {
	if limit < 1 {
		limit = 100
	}
	if err := s.Records.QueueDueAccessProfileCleanups(ctx, time.Now().UTC()); err != nil {
		return 0, err
	}
	afterRef := ""
	count := 0
	var cleanupErrors []error
	for {
		cleanups, err := s.Records.ListAccessProfileCleanups(ctx, afterRef, limit)
		if err != nil {
			cleanupErrors = append(cleanupErrors, err)
			return count, errors.Join(cleanupErrors...)
		}
		if len(cleanups) == 0 {
			return count, errors.Join(cleanupErrors...)
		}
		nextRef := cleanups[len(cleanups)-1].SecretRef
		if nextRef <= afterRef {
			cleanupErrors = append(cleanupErrors, fmt.Errorf("access profile cleanup cursor did not advance: after %q, got %q", afterRef, nextRef))
			return count, errors.Join(cleanupErrors...)
		}
		for _, cleanup := range cleanups {
			if err := s.Secrets.Delete(ctx, cleanup.SecretRef); err != nil {
				cleanupErrors = append(cleanupErrors, fmt.Errorf("delete access profile secret %q: %w", cleanup.SecretRef, err))
				continue
			}
			if err := s.Records.CompleteAccessProfileCleanup(ctx, cleanup); err != nil {
				cleanupErrors = append(cleanupErrors, fmt.Errorf("complete access profile cleanup %q: %w", cleanup.SecretRef, err))
				continue
			}
			count++
		}
		if len(cleanups) < limit {
			return count, errors.Join(cleanupErrors...)
		}
		afterRef = nextRef
	}
}

func decodeAccessProfileEnvelope(raw []byte) (accessProfileEnvelope, bool) {
	var envelope accessProfileEnvelope
	if json.Unmarshal(raw, &envelope) != nil || envelope.Version != 1 || envelope.Profile == "" {
		return accessProfileEnvelope{}, false
	}
	return envelope, true
}

var _ AccessProfileStore = (*ProfileService)(nil)
var _ StagedAccessProfileStore = (*ProfileService)(nil)
