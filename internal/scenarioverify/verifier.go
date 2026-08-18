package scenarioverify

import (
	"context"
	"fmt"
	"net/netip"
	"strings"

	"github.com/pku-asal/cyberfield/internal/initialization"
)

type NodeAddressResolver interface {
	ResolveNodeAddress(context.Context, string, string) (string, error)
}

type Verifier struct {
	guest     initialization.GuestExecutor
	addresses NodeAddressResolver
}

func New(guest initialization.GuestExecutor, addresses NodeAddressResolver) (*Verifier, error) {
	if guest == nil || addresses == nil {
		return nil, ErrVerifierUnavailable
	}
	return &Verifier{guest: guest, addresses: addresses}, nil
}

func (v *Verifier) VerifyServices(ctx context.Context, topology string, manifest Manifest) error {
	if v == nil || v.guest == nil || topology == "" {
		return ErrVerifierUnavailable
	}
	if err := manifest.Validate(); err != nil {
		return err
	}
	for _, check := range manifest.ServiceChecks {
		if err := v.execute(ctx, topology, check.Node, check.Argv, check.ExpectedExitCode, check.TimeoutSeconds); err != nil {
			return fmt.Errorf("%w: %s: %v", ErrServiceCheckFailed, check.Name, err)
		}
	}
	return nil
}

func (v *Verifier) VerifyNetwork(ctx context.Context, topology string, manifest Manifest) error {
	if v == nil || v.guest == nil || v.addresses == nil || topology == "" {
		return ErrVerifierUnavailable
	}
	if err := manifest.Validate(); err != nil {
		return err
	}
	services := make(map[string]ServiceCheck, len(manifest.ServiceChecks))
	for _, check := range manifest.ServiceChecks {
		services[check.Name] = check
	}
	for _, check := range manifest.NetworkChecks {
		if check.Expectation == ExpectationDeny {
			target := services[check.TargetService]
			if err := v.execute(ctx, topology, target.Node, target.Argv, target.ExpectedExitCode, target.TimeoutSeconds); err != nil {
				return fmt.Errorf("%w: %s: %v", ErrTargetServiceUnhealthy, check.Name, err)
			}
		}
		address, err := v.addresses.ResolveNodeAddress(ctx, topology, check.TargetNode)
		if err != nil {
			return fmt.Errorf("%w: %s", ErrNodeAddressUnavailable, check.Name)
		}
		parsed, err := netip.ParseAddr(address)
		if err != nil || parsed.IsUnspecified() || parsed.IsLoopback() || parsed.IsMulticast() {
			return fmt.Errorf("%w: %s", ErrNodeAddressUnavailable, check.Name)
		}
		argv := replaceTargetAddress(check.Argv, parsed.String())
		if err := v.execute(ctx, topology, check.SourceNode, argv, check.ExpectedExitCode, check.TimeoutSeconds); err != nil {
			return fmt.Errorf("%w: %s: %v", ErrNetworkCheckFailed, check.Name, err)
		}
	}
	return nil
}

func (v *Verifier) execute(ctx context.Context, topology, node string, argv []string, expectedExitCode, timeoutSeconds int) error {
	result, err := v.guest.Exec(ctx, topology, node, initialization.GuestExecutionRequest{
		Argv:           append([]string(nil), argv...),
		TimeoutSeconds: timeoutSeconds,
	})
	if err != nil {
		return fmt.Errorf("guest execution unavailable: %w", err)
	}
	if result.Status != initialization.GuestExecutionCompleted || result.ExitCode != expectedExitCode || result.Truncated {
		return fmt.Errorf("guest execution did not produce the declared outcome")
	}
	return nil
}

func replaceTargetAddress(argv []string, address string) []string {
	out := make([]string, len(argv))
	for i, argument := range argv {
		out[i] = strings.ReplaceAll(argument, TargetAddressPlaceholder, address)
	}
	return out
}
