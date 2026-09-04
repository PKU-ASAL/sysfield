package scenarioverify

import (
	"context"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"

	"github.com/pku-asal/cyberfield/internal/domain/initialization"
)

const httpProbeExecutionGraceSeconds = 2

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
		// 执行预算 = 声明超时 + 宽限。赛题的 argv 自带超时（curl --max-time 之类）
		// 时，让它先到点，从而拿到「服务没应答」这个可诊断的退出码；exec 截止
		// 时间只作兜底。网络检查用的是同一个宽限。
		executionTimeout := check.TimeoutSeconds + httpProbeExecutionGraceSeconds
		if err := v.execute(ctx, topology, check.Node, check.Argv, check.ExpectedExitCode, executionTimeout); err != nil {
			return fmt.Errorf("%w: %s: %w", ErrServiceCheckFailed, check.Name, err)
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
	for _, check := range manifest.NetworkChecks {
		address, err := v.addresses.ResolveNodeAddress(ctx, topology, check.TargetNode)
		if err != nil {
			return fmt.Errorf("%w: %s: %w: %w", ErrNodeAddressUnavailable, check.Name, ErrDependencyUnavailable, err)
		}
		parsed, err := netip.ParseAddr(address)
		if err != nil || parsed.IsUnspecified() || parsed.IsLoopback() || parsed.IsMulticast() {
			return fmt.Errorf("%w: %s", ErrNodeAddressUnavailable, check.Name)
		}
		argv := httpProbeArgv(parsed.String(), check.Port, check.Path, check.TimeoutSeconds)
		executionTimeout := check.TimeoutSeconds + httpProbeExecutionGraceSeconds
		if check.Expectation == ExpectationDeny {
			if err := v.execute(ctx, topology, check.TargetNode, argv, 0, executionTimeout); err != nil {
				return fmt.Errorf("%w: %s: %w", ErrTargetServiceUnhealthy, check.Name, err)
			}
		}
		result, err := v.run(ctx, topology, check.SourceNode, argv, executionTimeout)
		if err != nil {
			return fmt.Errorf("%w: %s: %w", ErrNetworkCheckFailed, check.Name, err)
		}
		expectedExitCode := 0
		if check.Expectation == ExpectationDeny {
			expectedExitCode = denyExitCode(check.DenyReason)
		}
		if result.ExitCode != expectedExitCode {
			return fmt.Errorf("%w: %s: declared exit code did not match", ErrNetworkCheckFailed, check.Name)
		}
	}
	return nil
}

func (v *Verifier) execute(ctx context.Context, topology, node string, argv []string, expectedExitCode, timeoutSeconds int) error {
	result, err := v.run(ctx, topology, node, argv, timeoutSeconds)
	if err != nil {
		return err
	}
	if result.ExitCode != expectedExitCode {
		return fmt.Errorf("guest execution did not produce the declared outcome")
	}
	return nil
}

func (v *Verifier) run(ctx context.Context, topology, node string, argv []string, timeoutSeconds int) (initialization.GuestExecutionResult, error) {
	result, err := v.guest.Exec(ctx, topology, node, initialization.GuestExecutionRequest{
		Argv:           append([]string(nil), argv...),
		TimeoutSeconds: timeoutSeconds,
	})
	if err != nil {
		return initialization.GuestExecutionResult{}, fmt.Errorf("%w: guest execution unavailable: %w", ErrDependencyUnavailable, err)
	}
	if result.Status != initialization.GuestExecutionCompleted || result.Truncated {
		return initialization.GuestExecutionResult{}, fmt.Errorf("guest execution did not produce the declared outcome")
	}
	return result, nil
}

func denyExitCode(reason string) int {
	if reason == DenyReasonTimeout {
		return 28
	}
	return 7
}

func httpProbeArgv(address string, port int, path string, timeoutSeconds int) []string {
	host := netip.MustParseAddr(address).String()
	if netip.MustParseAddr(address).Is6() {
		host = "[" + host + "]"
	}
	target := url.URL{Scheme: "http", Host: host + ":" + strconv.Itoa(port), Path: path}
	return []string{"/usr/bin/curl", "--noproxy", "*", "--fail", "--silent", "--show-error", "--max-time", strconv.Itoa(timeoutSeconds), target.String()}
}
