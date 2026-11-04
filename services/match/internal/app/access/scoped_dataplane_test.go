package access

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

type fakeScopedDataplane struct {
	*fakeDataplane
	destinations []string
	scopeErr     error
}

func (f *fakeScopedDataplane) RegisterScopedPeer(ctx context.Context, peer coreaccess.PeerAccess) error {
	f.destinations = append([]string{}, peer.DestinationCIDRs...)
	if f.scopeErr != nil {
		return f.scopeErr
	}
	return f.fakeDataplane.RegisterPeer(ctx, peer)
}

func TestScopedGrantCarriesDestinationAuthorizationSeparately(t *testing.T) {
	for _, fail := range []bool{false, true} {
		d := &fakeScopedDataplane{fakeDataplane: readyDataplane()}
		if fail {
			d.scopeErr = errors.New("scope rejected")
		}
		leases := &fakeLeases{}
		u := newUseCase(&fakeAssignments{assignment: readyAssignment()}, &fakeCampaigns{state: campaign.StateOpen}, &fakeTopologies{status: readyTopology()}, leases, d, ClockFunc(func() time.Time { return time.Date(2026, 9, 6, 12, 0, 0, 0, time.UTC) }))
		grant, err := u.GrantAccess(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}, "assign-1")
		if !reflect.DeepEqual(d.destinations, []string{"10.0.1.0/24"}) {
			t.Fatal("destination scope omitted", d.destinations)
		}
		if fail {
			if err == nil || len(leases.saved) != 1 || len(leases.peerRevoked) != 1 {
				t.Fatal("scope failure did not leave a revocable lease cleanup", leases.saved, leases.peerRevoked)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(d.registeredAllowedIPs, []string{grant.Profile.TunnelIP + "/32"}) {
			t.Fatal("source scope changed", d.registeredAllowedIPs)
		}
	}
}
