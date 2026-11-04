package access

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
	"sync/atomic"
	"testing"
	"time"
)

type scopedLeases struct {
	AccessLeaseStore
	revoked atomic.Bool
}

func (s *scopedLeases) RevokeLease(_ context.Context, id string) ([]string, error) {
	s.revoked.Store(true)
	return []string{id}, nil
}
func (s *scopedLeases) MarkDeregistered(context.Context, []string) error { return nil }
func (s *scopedLeases) RecoverableLease(context.Context, string, time.Time) (coreaccess.AccessLease, bool, error) {
	return coreaccess.AccessLease{AssignmentID: "a", PeerID: "a", Generation: 1}, !s.revoked.Load(), nil
}

type channelPlane struct {
	Dataplane
	slow, release, fast                       chan struct{}
	registered, registerRelease, deregistered chan struct{}
}

func (p *channelPlane) DeregisterPeer(ctx context.Context, id string) error {
	if p.deregistered != nil {
		close(p.deregistered)
		return nil
	}
	if id == "slow" {
		close(p.slow)
		select {
		case <-p.release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	close(p.fast)
	return nil
}
func (p *channelPlane) RegisterPeer(ctx context.Context, _ coreaccess.PeerAccess) error {
	close(p.registered)
	select {
	case <-p.registerRelease:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func TestModernSlowPeerDoesNotBlockOtherTeam(t *testing.T) {
	c := coordination.AssignmentScopes(coordination.NewResources(), func(_ context.Context, id string) (coordination.ParticipantScope, error) {
		return coordination.ParticipantScope{CampaignID: "campaign", TeamIDs: [2]string{id}}, nil
	})
	dp := &channelPlane{slow: make(chan struct{}), release: make(chan struct{}), fast: make(chan struct{})}
	leases := &scopedLeases{}
	u := New(nil, nil, nil, nil, leases, dp, ClockFunc(time.Now)).CoordinateWith(c)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	done := make(chan error, 2)
	go func() { done <- u.RevokeAccess(ctx, "slow") }()
	<-dp.slow
	go func() { done <- u.RevokeAccess(ctx, "fast") }()
	select {
	case <-dp.fast:
	case <-ctx.Done():
		t.Fatal("slow team's peer serialized all access mutations")
	}
	close(dp.release)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}
func TestModernRecoveryAndRevocationShareParticipantScope(t *testing.T) {
	resources := coordination.NewResources()
	calls := atomic.Int32{}
	requested := make(chan struct{})
	c := coordination.Func(func(ctx context.Context, id string, fn func(context.Context) error) error {
		if calls.Add(1) == 2 {
			close(requested)
		}
		return resources.RunParticipants(ctx, coordination.ParticipantScope{CampaignID: "c", TeamIDs: [2]string{"t"}}, fn)
	})
	dp := &channelPlane{registered: make(chan struct{}), registerRelease: make(chan struct{}), deregistered: make(chan struct{})}
	leases := &scopedLeases{}
	u := New(nil, nil, nil, nil, leases, dp, ClockFunc(time.Now)).CoordinateWith(c)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	done := make(chan error, 2)
	go func() { done <- u.restorePeer(ctx, "a") }()
	<-dp.registered
	go func() { done <- u.RevokeAccess(ctx, "a") }()
	<-requested
	select {
	case <-dp.deregistered:
		t.Fatal("revoke interleaved with active restore")
	default:
	}
	close(dp.registerRelease)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-dp.deregistered:
	default:
		t.Fatal("revocation did not follow recovery")
	}
}
