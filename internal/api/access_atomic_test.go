package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/api"
	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/pku-asal/cyberfield/internal/ingress"
	"github.com/stretchr/testify/require"
)

type atomicAccessStoreStub struct {
	legacyCalls   int
	atomicCalls   int
	atomicErr     error
	atomicErrors  []error
	queryErr      error
	commitOnError bool
	committed     bool
	lease         core.AccessLease
	profile       core.AccessProfileMetadata
}

func (s *atomicAccessStoreStub) CreateAccessLeaseWithIntent(context.Context, core.AccessLease, core.AccessJob) error {
	s.legacyCalls++
	return nil
}

func (s *atomicAccessStoreStub) CreateAccessLeaseProfileWithIntent(_ context.Context, request core.AccessLeaseProfileRequest) error {
	s.atomicCalls++
	s.lease, s.profile = request.Lease, request.Profile
	writeErr := s.atomicErr
	if len(s.atomicErrors) >= s.atomicCalls {
		writeErr = s.atomicErrors[s.atomicCalls-1]
	}
	if writeErr == nil || s.commitOnError {
		s.committed = true
	}
	return writeErr
}

func (s *atomicAccessStoreStub) GetAccessLeaseProfile(_ context.Context, leaseID string) (core.AccessLease, core.AccessProfileMetadata, bool, error) {
	if s.queryErr != nil {
		return core.AccessLease{}, core.AccessProfileMetadata{}, false, s.queryErr
	}
	if !s.committed || s.lease.ID() != leaseID {
		return core.AccessLease{}, core.AccessProfileMetadata{}, false, core.ErrNotFound
	}
	return s.lease, s.profile, true, nil
}

type atomicProfileStoreStub struct {
	stageErr error
	staged   int
	deleted  []string
	token    string
}

func (s *atomicProfileStoreStub) StageAccessProfile(_ context.Context, _ string, token, _ string) (string, error) {
	s.staged++
	s.token = token
	if s.stageErr != nil {
		return "", s.stageErr
	}
	return fmt.Sprintf("staged-access-%d.secret", s.staged), nil
}

func (*atomicProfileStoreStub) RecoverAccessProfileToken(context.Context, string, string) (string, error) {
	return "", core.ErrNotFound
}

func (s *atomicProfileStoreStub) DeleteAccessProfileSecret(_ context.Context, ref string) error {
	s.deleted = append(s.deleted, ref)
	return nil
}

func (s *atomicProfileStoreStub) PutAccessProfile(context.Context, string, string, string, time.Time) error {
	return s.stageErr
}

func (*atomicProfileStoreStub) ConsumeAccessProfile(context.Context, string, string, time.Time) (string, error) {
	return "", core.ErrNotFound
}

func (*atomicProfileStoreStub) DiscardAccessProfile(context.Context, string) error { return nil }

type atomicNetworkLookup struct{ lease core.NetworkLease }

func (s atomicNetworkLookup) GetNetworkLease(context.Context, string, int64) (core.NetworkLease, error) {
	return s.lease, nil
}

func TestAdminAccessProfileStageFailureCreatesNoLeaseOrIntent(t *testing.T) {
	requests := &atomicAccessStoreStub{}
	profiles := &atomicProfileStoreStub{stageErr: errors.New("secret store unavailable")}
	handler, sandboxID := atomicAccessHandler(t, requests, profiles)

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/sandboxes/"+sandboxID+"/access-leases", nil))

	require.Equal(t, http.StatusInternalServerError, response.Code)
	require.Zero(t, requests.legacyCalls)
	require.Zero(t, requests.atomicCalls)
}

func TestAdminAccessDatabaseRollbackDeletesStagedProfile(t *testing.T) {
	requests := &atomicAccessStoreStub{atomicErr: errors.New("database unavailable")}
	profiles := &atomicProfileStoreStub{}
	handler, sandboxID := atomicAccessHandler(t, requests, profiles)

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/sandboxes/"+sandboxID+"/access-leases", nil))

	require.Equal(t, http.StatusInternalServerError, response.Code)
	require.Equal(t, 1, requests.atomicCalls)
	require.False(t, requests.committed)
	require.Equal(t, []string{"staged-access-1.secret"}, profiles.deleted)
}

func TestAdminAccessRecoversAmbiguousCommittedWriteWithoutDeletingProfile(t *testing.T) {
	requests := &atomicAccessStoreStub{atomicErr: errors.New("commit result unavailable"), commitOnError: true}
	profiles := &atomicProfileStoreStub{}
	handler, sandboxID := atomicAccessHandler(t, requests, profiles)

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/sandboxes/"+sandboxID+"/access-leases", nil))

	require.Equal(t, http.StatusAccepted, response.Code, response.Body.String())
	require.True(t, requests.committed)
	require.Empty(t, profiles.deleted)
	require.Contains(t, response.Body.String(), profiles.token)
}

func TestAdminAccessPreservesStagedProfileWhenCommitCannotBeVerified(t *testing.T) {
	requests := &atomicAccessStoreStub{atomicErr: errors.New("commit result unavailable"), queryErr: errors.New("database still unavailable")}
	profiles := &atomicProfileStoreStub{}
	handler, sandboxID := atomicAccessHandler(t, requests, profiles)

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/sandboxes/"+sandboxID+"/access-leases", nil))

	require.Equal(t, http.StatusInternalServerError, response.Code)
	require.Empty(t, profiles.deleted, "unknown commit outcome must retain the encrypted orphan for recovery")
}

func TestAdminAccessAddressCollisionDeletesUncommittedProfileBeforeRetry(t *testing.T) {
	requests := &atomicAccessStoreStub{atomicErrors: []error{core.ErrAlreadyExists, nil}}
	profiles := &atomicProfileStoreStub{}
	handler, sandboxID := atomicAccessHandler(t, requests, profiles)

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/sandboxes/"+sandboxID+"/access-leases", nil))

	require.Equal(t, http.StatusAccepted, response.Code, response.Body.String())
	require.Equal(t, 2, requests.atomicCalls)
	require.Equal(t, []string{"staged-access-1.secret"}, profiles.deleted)
	require.Equal(t, "staged-access-2.secret", requests.profile.SecretRef)
}

func atomicAccessHandler(t *testing.T, requests *atomicAccessStoreStub, profiles *atomicProfileStoreStub) (http.Handler, string) {
	t.Helper()
	now := time.Now().UTC()
	handle, err := core.NewProviderHandle(json.RawMessage(`{"topology":"campus"}`))
	require.NoError(t, err)
	box, err := core.RehydrateSandbox(core.SandboxSnapshot{
		ID: "sandbox-atomic-access", RevisionID: "revision-a", Provider: "sysbox", Generation: 1,
		State: core.SandboxReady, ProviderHandle: handle, ProviderInstanceKey: "instance-a",
		ProviderOperation: core.ProviderOperation{ExternalID: "operation-a", InstanceKey: "instance-a", Status: core.OperationSucceeded, Handle: handle},
		Version:           4, CreatedAt: now, UpdatedAt: now,
	})
	require.NoError(t, err)
	network, err := core.RehydrateNetworkLease(core.NetworkLeaseSnapshot{
		SandboxID: box.ID(), Generation: box.Generation(), Provider: "sysbox",
		AddressSpace: netip.MustParsePrefix("10.0.0.0/8"), SubnetCIDR: netip.MustParsePrefix("10.42.0.0/24"),
		State: core.NetworkLeaseActive, CreatedAt: now,
	})
	require.NoError(t, err)
	queries := queryStub{get: func(context.Context, string) (core.Sandbox, error) { return box, nil }, list: func(context.Context) ([]core.Sandbox, error) { return []core.Sandbox{box}, nil }}
	service := &ingress.Service{
		Sandboxes: queries, Networks: atomicNetworkLookup{lease: network}, Requests: requests,
		GatewayPublicKey: "gateway-public-key", Endpoint: "gateway.example:51820",
		KeyPairs: func() (ingress.KeyPair, error) {
			return ingress.KeyPair{PrivateKey: "private-key", PublicKey: "public-key", Fingerprint: "fingerprint"}, nil
		},
	}
	return newAdminServer(api.Dependencies{Application: applicationStub{}, Sandboxes: queries, Ingress: service, ProfileStore: profiles}), box.ID()
}

var _ core.AccessLeaseProfileRequestStore = (*atomicAccessStoreStub)(nil)
var _ core.StagedAccessProfileStore = (*atomicProfileStoreStub)(nil)
