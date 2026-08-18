package scenarioverify

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/pku-asal/cyberfield/internal/initialization"
	"github.com/stretchr/testify/require"
)

type guestCall struct {
	topology, node string
	request        initialization.GuestExecutionRequest
}

type guestFake struct {
	results []initialization.GuestExecutionResult
	errs    []error
	calls   []guestCall
}

func (g *guestFake) Exec(_ context.Context, topology, node string, request initialization.GuestExecutionRequest) (initialization.GuestExecutionResult, error) {
	g.calls = append(g.calls, guestCall{topology: topology, node: node, request: request})
	i := len(g.calls) - 1
	var err error
	if i < len(g.errs) {
		err = g.errs[i]
	}
	if i < len(g.results) {
		return g.results[i], err
	}
	return initialization.GuestExecutionResult{}, err
}

type addressResolverFake struct {
	addresses map[string]string
	calls     []string
}

func (r *addressResolverFake) ResolveNodeAddress(_ context.Context, topology, node string) (string, error) {
	r.calls = append(r.calls, topology+"/"+node)
	address, ok := r.addresses[node]
	if !ok {
		return "", errors.New("address unavailable")
	}
	return address, nil
}

func completed(exitCode int) initialization.GuestExecutionResult {
	return initialization.GuestExecutionResult{Status: initialization.GuestExecutionCompleted, ExitCode: exitCode}
}

func completedWithStderr(exitCode int, stderr string) initialization.GuestExecutionResult {
	return initialization.GuestExecutionResult{Status: initialization.GuestExecutionCompleted, ExitCode: exitCode, Stderr: []byte(stderr)}
}

func TestNewRejectsMissingDependencies(t *testing.T) {
	_, err := New(nil, &addressResolverFake{})
	require.ErrorIs(t, err, ErrVerifierUnavailable)
	_, err = New(&guestFake{}, nil)
	require.ErrorIs(t, err, ErrVerifierUnavailable)
}

func TestVerifyServicesExecutesExactArgvAndExpectedExitCode(t *testing.T) {
	manifest, err := ParseManifest([]byte(validManifest))
	require.NoError(t, err)
	guest := &guestFake{results: []initialization.GuestExecutionResult{completed(0), completed(0)}}
	verifier, err := New(guest, &addressResolverFake{})
	require.NoError(t, err)

	err = verifier.VerifyServices(context.Background(), "sandbox-1", manifest)
	require.NoError(t, err)
	require.Equal(t, []guestCall{
		{topology: "sandbox-1", node: "web", request: initialization.GuestExecutionRequest{Argv: []string{"wget", "-qO-", "http://127.0.0.1:8080/health"}, TimeoutSeconds: 5}},
		{topology: "sandbox-1", node: "db", request: initialization.GuestExecutionRequest{Argv: []string{"nc", "-zvw2", "127.0.0.1", "5432"}, TimeoutSeconds: 5}},
	}, guest.calls)
}

func TestVerifyServicesRejectsFailedOrTruncatedExecution(t *testing.T) {
	manifest, err := ParseManifest([]byte(validManifest))
	require.NoError(t, err)
	for name, result := range map[string]initialization.GuestExecutionResult{
		"wrong exit": completed(2),
		"failed":     {Status: initialization.GuestExecutionFailed, ExitCode: 0},
		"truncated":  {Status: initialization.GuestExecutionCompleted, ExitCode: 0, Truncated: true},
	} {
		t.Run(name, func(t *testing.T) {
			verifier, createErr := New(&guestFake{results: []initialization.GuestExecutionResult{result}}, &addressResolverFake{})
			require.NoError(t, createErr)
			err := verifier.VerifyServices(context.Background(), "sandbox-1", manifest)
			require.ErrorIs(t, err, ErrServiceCheckFailed)
		})
	}
}

func TestVerifyNetworkResolvesAddressAndExecutesAllowProbe(t *testing.T) {
	manifest, err := ParseManifest([]byte(`version: 1
service_checks:
- {name: web-local, node: web, argv: [true], expected_exit_code: 0, timeout_seconds: 3}
network_checks:
- {name: client-to-web, source_node: client, target_node: web, target_service: web-local, expectation: allow, argv: [wget, -qO-, "http://${TARGET_ADDRESS}:8080/health"], expected_exit_code: 0, timeout_seconds: 4}
`))
	require.NoError(t, err)
	guest := &guestFake{results: []initialization.GuestExecutionResult{completed(0)}}
	resolver := &addressResolverFake{addresses: map[string]string{"web": "10.42.0.9"}}
	verifier, err := New(guest, resolver)
	require.NoError(t, err)

	err = verifier.VerifyNetwork(context.Background(), "sandbox-1", manifest)
	require.NoError(t, err)
	require.Equal(t, []string{"sandbox-1/web"}, resolver.calls)
	require.Equal(t, []string{"wget", "-qO-", "http://10.42.0.9:8080/health"}, guest.calls[0].request.Argv)
	require.Equal(t, "client", guest.calls[0].node)
}

func TestVerifyNetworkChecksDenyTargetLocallyBeforePolicyProbe(t *testing.T) {
	manifest, err := ParseManifest([]byte(`version: 1
service_checks:
- {name: db-local, node: db, argv: [nc, -zvw2, 127.0.0.1, "5432"], expected_exit_code: 0, timeout_seconds: 3}
network_checks:
- {name: client-denied, source_node: client, target_node: db, target_service: db-local, expectation: deny, argv: [nc, -zvw2, "${TARGET_ADDRESS}", "5432"], expected_exit_code: 1, timeout_seconds: 4, failure_matcher: {stream: stderr, contains: policy-denied}}
`))
	require.NoError(t, err)
	guest := &guestFake{results: []initialization.GuestExecutionResult{completed(0), completedWithStderr(1, "policy-denied")}}
	verifier, err := New(guest, &addressResolverFake{addresses: map[string]string{"db": "10.42.0.10"}})
	require.NoError(t, err)

	err = verifier.VerifyNetwork(context.Background(), "sandbox-1", manifest)
	require.NoError(t, err)
	require.Len(t, guest.calls, 2)
	require.Equal(t, "db", guest.calls[0].node)
	require.Equal(t, []string{"nc", "-zvw2", "10.42.0.10", "5432"}, guest.calls[0].request.Argv)
	require.Equal(t, "client", guest.calls[1].node)

	guest = &guestFake{results: []initialization.GuestExecutionResult{completed(1)}}
	verifier, err = New(guest, &addressResolverFake{addresses: map[string]string{"db": "10.42.0.10"}})
	require.NoError(t, err)
	err = verifier.VerifyNetwork(context.Background(), "sandbox-1", manifest)
	require.ErrorIs(t, err, ErrTargetServiceUnhealthy)
	require.Len(t, guest.calls, 1)

	guest = &guestFake{
		results: []initialization.GuestExecutionResult{completed(0)},
		errs:    []error{nil, errors.New("guest transport unavailable")},
	}
	verifier, err = New(guest, &addressResolverFake{addresses: map[string]string{"db": "10.42.0.10"}})
	require.NoError(t, err)
	err = verifier.VerifyNetwork(context.Background(), "sandbox-1", manifest)
	require.ErrorIs(t, err, ErrNetworkCheckFailed)
	require.Len(t, guest.calls, 2)
}

func TestVerifyNetworkDenyRejectsFalsePolicyEvidence(t *testing.T) {
	tests := map[string]struct {
		expected int
		result   initialization.GuestExecutionResult
	}{
		"source tool missing":  {expected: 127, result: completedWithStderr(127, "nc: not found")},
		"wrong failure reason": {expected: 1, result: completedWithStderr(1, "connection refused")},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			raw := fmt.Sprintf(`version: 1
service_checks:
- {name: db-local, node: db, argv: [true], expected_exit_code: 0, timeout_seconds: 3}
network_checks:
- {name: client-denied, source_node: client, target_node: db, target_service: db-local, expectation: deny, argv: [nc, "${TARGET_ADDRESS}", "5432"], expected_exit_code: %d, timeout_seconds: 4, failure_matcher: {stream: stderr, contains: policy-denied}}
`, test.expected)
			manifest, err := ParseManifest([]byte(raw))
			require.NoError(t, err)
			guest := &guestFake{results: []initialization.GuestExecutionResult{completed(0), test.result}}
			verifier, err := New(guest, &addressResolverFake{addresses: map[string]string{"db": "10.42.0.10"}})
			require.NoError(t, err)

			err = verifier.VerifyNetwork(context.Background(), "sandbox", manifest)
			require.ErrorIs(t, err, ErrNetworkCheckFailed)
		})
	}
}

func TestVerifyNetworkDenyRejectsTargetBoundOnlyToLoopback(t *testing.T) {
	manifest, err := ParseManifest([]byte(`version: 1
service_checks:
- {name: db-local, node: db, argv: [true], expected_exit_code: 0, timeout_seconds: 3}
network_checks:
- {name: client-denied, source_node: client, target_node: db, target_service: db-local, expectation: deny, argv: [nc, "${TARGET_ADDRESS}", "5432"], expected_exit_code: 1, timeout_seconds: 4, failure_matcher: {stream: stderr, contains: policy-denied}}
`))
	require.NoError(t, err)
	guest := &guestFake{results: []initialization.GuestExecutionResult{completedWithStderr(1, "connection refused")}}
	verifier, err := New(guest, &addressResolverFake{addresses: map[string]string{"db": "10.42.0.10"}})
	require.NoError(t, err)

	err = verifier.VerifyNetwork(context.Background(), "sandbox", manifest)
	require.ErrorIs(t, err, ErrTargetServiceUnhealthy)
	require.Len(t, guest.calls, 1)
	require.Equal(t, "db", guest.calls[0].node)
	require.Equal(t, []string{"nc", "10.42.0.10", "5432"}, guest.calls[0].request.Argv)
}

func TestVerifyNetworkRejectsWrongPolicyOutcomeAndResolverFailure(t *testing.T) {
	manifest, err := ParseManifest([]byte(`version: 1
service_checks:
- {name: web-local, node: web, argv: [true], expected_exit_code: 0, timeout_seconds: 3}
network_checks:
- {name: client-to-web, source_node: client, target_node: web, target_service: web-local, expectation: allow, argv: [nc, "${TARGET_ADDRESS}"], expected_exit_code: 0, timeout_seconds: 4}
`))
	require.NoError(t, err)
	verifier, err := New(&guestFake{results: []initialization.GuestExecutionResult{completed(1)}}, &addressResolverFake{addresses: map[string]string{"web": "10.42.0.9"}})
	require.NoError(t, err)
	require.ErrorIs(t, verifier.VerifyNetwork(context.Background(), "sandbox", manifest), ErrNetworkCheckFailed)

	verifier, err = New(&guestFake{}, &addressResolverFake{})
	require.NoError(t, err)
	require.ErrorIs(t, verifier.VerifyNetwork(context.Background(), "sandbox", manifest), ErrNodeAddressUnavailable)

	verifier, err = New(&guestFake{}, &addressResolverFake{addresses: map[string]string{"web": "127.0.0.1"}})
	require.NoError(t, err)
	require.ErrorIs(t, verifier.VerifyNetwork(context.Background(), "sandbox", manifest), ErrNodeAddressUnavailable)
}
