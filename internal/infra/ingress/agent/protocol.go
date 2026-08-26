package agent

import (
	"context"
	"errors"
	"net/netip"
)

var (
	ErrHelperUnavailable = errors.New("ingress helper unavailable")
	ErrInvalidRequest    = errors.New("invalid ingress request")
)

type OperationState string

const (
	OperationPending OperationState = "pending"
	OperationApplied OperationState = "applied"
	OperationFailed  OperationState = "failed"
)

type ApplyRequest struct {
	LeaseID, SandboxID, ClientPublicKey string
	ClientAddress, SandboxCIDR          netip.Prefix
	ExpiresAt                           string
}
type RevokeRequest struct {
	LeaseID, ClientPublicKey   string
	ClientAddress, SandboxCIDR netip.Prefix
	PreserveSandboxCIDR        bool
}
type Operation struct {
	ID           string
	State        OperationState
	Error        string
	PeerPresent  bool
	RulesPresent bool
}
type Helper interface {
	Apply(context.Context, ApplyRequest) (Operation, error)
	Observe(context.Context, string) (Operation, error)
	Revoke(context.Context, RevokeRequest) (Operation, error)
}

type FakeHelper struct{ Operations map[string]Operation }

func NewFakeHelper() *FakeHelper { return &FakeHelper{Operations: map[string]Operation{}} }
func (f *FakeHelper) Apply(_ context.Context, req ApplyRequest) (Operation, error) {
	if req.LeaseID == "" || req.SandboxID == "" || !req.ClientAddress.IsValid() || !req.SandboxCIDR.IsValid() {
		return Operation{}, ErrInvalidRequest
	}
	op := Operation{ID: "op-" + req.LeaseID, State: OperationApplied, PeerPresent: true, RulesPresent: true}
	f.Operations[op.ID] = op
	return op, nil
}
func (f *FakeHelper) Observe(_ context.Context, id string) (Operation, error) {
	op, ok := f.Operations[id]
	if !ok {
		return Operation{}, ErrHelperUnavailable
	}
	return op, nil
}
func (f *FakeHelper) Revoke(_ context.Context, req RevokeRequest) (Operation, error) {
	op, ok := f.Operations[req.LeaseID]
	if !ok {
		return Operation{}, ErrHelperUnavailable
	}
	op.State = OperationApplied
	op.PeerPresent = false
	op.RulesPresent = false
	f.Operations[req.LeaseID] = op
	return op, nil
}
