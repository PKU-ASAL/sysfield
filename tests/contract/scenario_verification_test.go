package contract_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/pku-asal/cyberfield/internal/catalog"
	"github.com/pku-asal/cyberfield/internal/scenarioverify"
	"github.com/stretchr/testify/require"
)

type verificationRevisionRepository struct{}

func (verificationRevisionRepository) SaveRevision(context.Context, catalog.ScenarioRevision) error {
	return nil
}
func (verificationRevisionRepository) GetRevision(context.Context, string) (catalog.ScenarioRevision, error) {
	return catalog.ScenarioRevision{}, catalog.ErrNotFound
}
func (verificationRevisionRepository) FindRevisionByDigest(context.Context, string, string) (catalog.ScenarioRevision, error) {
	return catalog.ScenarioRevision{}, catalog.ErrNotFound
}

func TestCatalogUsesStrictScenarioVerificationContract(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "verification"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte(`name: contract
provider: sysbox
source: topology.hcl
verification: verification/checks.yaml
`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "topology.hcl"), []byte(`resource "sysbox_node" "client" {}
resource "sysbox_node" "web" {}
`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "verification", "checks.yaml"), []byte(`version: 1
service_checks:
  - name: web-local
    node: web
    argv: [wget, -qO-, http://127.0.0.1/health]
    expected_exit_code: 0
    timeout_seconds: 5
network_checks:
  - name: client-to-web
    source_node: client
    target_node: web
    target_service: web-local
    expectation: allow
    argv: [wget, -qO-, "http://${TARGET_ADDRESS}/health"]
    expected_exit_code: 0
    timeout_seconds: 5
`), 0o600))
	raw, _, err := catalog.BuildBundle(dir)
	require.NoError(t, err)
	service := catalog.NewServiceWithArtifacts(
		verificationRevisionRepository{},
		nil,
		nil,
		catalog.WithScenarioVerificationValidator(scenarioverify.BundleValidator{}),
	)

	resolution, err := service.ResolveRawScenarioBundle(context.Background(), "contract", raw)
	require.NoError(t, err)
	require.Equal(t, "contract", resolution.Revision.ScenarioID)

	require.NoError(t, os.WriteFile(filepath.Join(dir, "verification", "checks.yaml"), []byte(`version: 1
service_checks:
  - name: missing-local
    node: missing
    argv: [true]
    expected_exit_code: 0
    timeout_seconds: 5
network_checks: []
`), 0o600))
	raw, _, err = catalog.BuildBundle(dir)
	require.NoError(t, err)
	_, err = service.ResolveRawScenarioBundle(context.Background(), "contract", raw)
	require.ErrorIs(t, err, scenarioverify.ErrInvalidManifest)
}
