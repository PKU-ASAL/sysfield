package ingress

import (
	"context"
	"net/netip"
	"testing"
)

func TestFakeHelperApplyAndRevoke(t *testing.T) {
	h := NewFakeHelper()
	op, err := h.Apply(context.Background(), ApplyRequest{LeaseID: "l1", SandboxID: "s1", ClientAddress: netip.MustParsePrefix("10.250.0.2/32"), SandboxCIDR: netip.MustParsePrefix("10.122.7.0/24")})
	if err != nil || !op.PeerPresent || !op.RulesPresent {
		t.Fatalf("apply: %+v %v", op, err)
	}
	gone, err := h.Revoke(context.Background(), op.ID)
	if err != nil || gone.PeerPresent || gone.RulesPresent {
		t.Fatalf("revoke: %+v %v", gone, err)
	}
}
