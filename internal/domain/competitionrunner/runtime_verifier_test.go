package competitionrunner

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/initialization"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/stretchr/testify/require"
)

type runtimeRevisionStore struct{ revision scenario.ScenarioRevision }

func (s runtimeRevisionStore) SaveRevision(context.Context, scenario.ScenarioRevision) error {
	return nil
}
func (s runtimeRevisionStore) GetRevision(_ context.Context, id string) (scenario.ScenarioRevision, error) {
	if id != s.revision.ID {
		return scenario.ScenarioRevision{}, scenario.ErrNotFound
	}
	return s.revision, nil
}
func (s runtimeRevisionStore) FindRevisionByDigest(context.Context, string, string) (scenario.ScenarioRevision, error) {
	return scenario.ScenarioRevision{}, scenario.ErrNotFound
}

func (s runtimeRevisionStore) ListScenarios(context.Context) ([]scenario.ScenarioRevision, error) { return nil, nil }


type runtimeBundleStore struct {
	raw []byte
	err error
}

func (s *runtimeBundleStore) Put(context.Context, io.Reader) (scenario.BundleDescriptor, error) {
	return scenario.BundleDescriptor{}, errors.New("unexpected put")
}
func (s *runtimeBundleStore) Open(context.Context, scenario.BundleDescriptor) (io.ReadCloser, error) {
	if s.err != nil {
		return nil, s.err
	}
	return io.NopCloser(bytes.NewReader(s.raw)), nil
}

type runtimeGuest struct {
	calls  []initialization.GuestExecutionRequest
	result initialization.GuestExecutionResult
	err    error
}

func (g *runtimeGuest) Exec(_ context.Context, topology, node string, request initialization.GuestExecutionRequest) (initialization.GuestExecutionResult, error) {
	g.calls = append(g.calls, request)
	return g.result, g.err
}

type runtimeAddresses struct{ err error }

func (r runtimeAddresses) ResolveNodeAddress(context.Context, string, string) (string, error) {
	return "10.42.0.9", r.err
}

func TestRuntimeVerifierLoadsImmutableBundleForReadySandbox(t *testing.T) {
	box, revision, raw := runtimeVerificationFixture(t)
	guest := &runtimeGuest{result: initialization.GuestExecutionResult{Status: initialization.GuestExecutionCompleted, ExitCode: 9}}
	verifier, err := NewRuntimeVerifier(&runnerStore{box: box}, runtimeRevisionStore{revision}, &runtimeBundleStore{raw: raw}, guest, runtimeAddresses{})
	require.NoError(t, err)

	err = verifier.VerifyServices(context.Background(), box.ID(), box.Generation())

	require.Error(t, err, "the immutable manifest expects exit 0, so a bad service must fail")
	require.Len(t, guest.calls, 1)
	require.Equal(t, []string{"/usr/bin/test", "-f", "/srv/healthy"}, guest.calls[0].Argv)
}

func TestRuntimeVerifierRejectsTamperedBundleBeforeGuestExecution(t *testing.T) {
	box, revision, raw := runtimeVerificationFixture(t)
	raw[len(raw)-1] ^= 0xff
	guest := &runtimeGuest{result: initialization.GuestExecutionResult{Status: initialization.GuestExecutionCompleted}}
	verifier, err := NewRuntimeVerifier(&runnerStore{box: box}, runtimeRevisionStore{revision}, &runtimeBundleStore{raw: raw}, guest, runtimeAddresses{})
	require.NoError(t, err)

	require.Error(t, verifier.VerifyServices(context.Background(), box.ID(), box.Generation()))
	require.Empty(t, guest.calls)
}

func TestRuntimeVerifierRejectsSandboxIdentityBeforeLoadingBundle(t *testing.T) {
	box, revision, raw := runtimeVerificationFixture(t)
	guest := &runtimeGuest{result: initialization.GuestExecutionResult{Status: initialization.GuestExecutionCompleted}}
	verifier, err := NewRuntimeVerifier(&runnerStore{box: box}, runtimeRevisionStore{revision}, &runtimeBundleStore{raw: raw}, guest, runtimeAddresses{})
	require.NoError(t, err)

	require.Error(t, verifier.VerifyServices(context.Background(), "different-sandbox", box.Generation()))
	require.Error(t, verifier.VerifyServices(context.Background(), box.ID(), box.Generation()+1))
	require.Empty(t, guest.calls)
}

func TestRuntimeVerifierRetriesDependencyFailuresButNotProbeFailures(t *testing.T) {
	box, revision, raw := runtimeVerificationFixture(t)
	dependencyErr := errors.New("temporary dependency outage")

	for name, test := range map[string]struct {
		bundles   *runtimeBundleStore
		guest     *runtimeGuest
		addresses runtimeAddresses
	}{
		"bundle unavailable": {bundles: &runtimeBundleStore{err: dependencyErr}, guest: &runtimeGuest{}},
		"guest unavailable":  {bundles: &runtimeBundleStore{raw: raw}, guest: &runtimeGuest{err: dependencyErr}},
	} {
		t.Run(name, func(t *testing.T) {
			verifier, err := NewRuntimeVerifier(&runnerStore{box: box}, runtimeRevisionStore{revision}, test.bundles, test.guest, test.addresses)
			require.NoError(t, err)
			err = verifier.VerifyServices(context.Background(), box.ID(), box.Generation())
			var retry *sandbox.RetryAfterError
			require.ErrorAs(t, err, &retry)
			require.ErrorIs(t, err, dependencyErr)
		})
	}

	guest := &runtimeGuest{result: initialization.GuestExecutionResult{Status: initialization.GuestExecutionCompleted, ExitCode: 9}}
	verifier, err := NewRuntimeVerifier(&runnerStore{box: box}, runtimeRevisionStore{revision}, &runtimeBundleStore{raw: raw}, guest, runtimeAddresses{})
	require.NoError(t, err)
	err = verifier.VerifyServices(context.Background(), box.ID(), box.Generation())
	var retry *sandbox.RetryAfterError
	require.Error(t, err)
	require.False(t, errors.As(err, &retry), "a real probe outcome is permanent")
}

func TestRuntimeVerifierRetriesNodeAddressDependencyFailure(t *testing.T) {
	box, revision, raw := runtimeVerificationFixture(t)
	dependencyErr := errors.New("temporary address dependency outage")
	guest := &runtimeGuest{result: initialization.GuestExecutionResult{Status: initialization.GuestExecutionCompleted}}
	verifier, err := NewRuntimeVerifier(&runnerStore{box: box}, runtimeRevisionStore{revision}, &runtimeBundleStore{raw: raw}, guest, runtimeAddresses{err: dependencyErr})
	require.NoError(t, err)

	err = verifier.VerifyNetwork(context.Background(), box.ID(), box.Generation())

	var retry *sandbox.RetryAfterError
	require.ErrorAs(t, err, &retry)
	require.ErrorIs(t, err, dependencyErr)
}

func runtimeVerificationFixture(t *testing.T) (sandbox.Sandbox, scenario.ScenarioRevision, []byte) {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "verification"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "scenario.yaml"), []byte("name: runtime\nprovider: sysbox\nsource: topology.hcl\nverification: verification/checks.yaml\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "topology.hcl"), []byte(`resource "sysbox_node" "web" {}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "verification", "checks.yaml"), []byte(`version: 1
service_checks:
- {name: web-local, node: web, argv: [/usr/bin/test, -f, /srv/healthy], expected_exit_code: 0, timeout_seconds: 5}
network_checks:
- {name: web-self, source_node: web, target_node: web, target_service: web-local, expectation: allow, port: 8080, path: /health, timeout_seconds: 5}
`), 0o600))
	raw, descriptor, err := scenario.BuildBundle(root)
	require.NoError(t, err)
	revision, err := scenario.NewScenarioRevisionWithBundle("runtime", "sysbox", "topology.hcl", []byte(`resource "sysbox_node" "web" {}`), descriptor)
	require.NoError(t, err)
	return readyRunnerSandbox(t, "runtime-sandbox", revision.ID, "runtime-topology"), revision, raw
}

func TestRuntimeManifestAcceptsMetadataAndObservationFields(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "verification"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "scenario.yaml"), []byte("name: runtime\nprovider: sysbox\nsource: topology.hcl\nmetadata: metadata/topology.yaml\nobservation: observation/manifest.yaml\nverification: verification/checks.yaml\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "topology.hcl"), []byte(`resource "sysbox_node" "web" {}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "verification", "checks.yaml"), []byte(`version: 1
service_checks:
- {name: web-local, node: web, argv: [/usr/bin/test, -f, /srv/healthy], expected_exit_code: 0, timeout_seconds: 5}
network_checks:
- {name: web-self, source_node: web, target_node: web, target_service: web-local, expectation: allow, port: 8080, path: /health, timeout_seconds: 5}
`), 0o600))
	raw, descriptor, err := scenario.BuildBundle(root)
	require.NoError(t, err)
	revision, err := scenario.NewScenarioRevisionWithBundle("runtime", "sysbox", "topology.hcl", []byte(`resource "sysbox_node" "web" {}`), descriptor)
	require.NoError(t, err)

	_, err = runtimeManifest(raw, revision)
	require.NoError(t, err)
}
