package integration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pku-asal/cyberfield/internal/adapters/artifact"
	"github.com/pku-asal/cyberfield/internal/adapters/postgres"
	riveradapter "github.com/pku-asal/cyberfield/internal/adapters/river"
	"github.com/pku-asal/cyberfield/internal/adapters/secret"
	"github.com/pku-asal/cyberfield/internal/catalog"
	"github.com/pku-asal/cyberfield/internal/initialization"
	"github.com/pku-asal/cyberfield/internal/sandbox"
	"github.com/pku-asal/cyberfield/internal/scenarioverify"
	testdb "github.com/pku-asal/cyberfield/internal/testkit/postgres"
	"github.com/pku-asal/cyberfield/internal/transport/httpapi"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
	"github.com/stretchr/testify/require"
)

func TestInitializationRecoversThroughPostgresAndRiverWithoutPlaintextLeaks(t *testing.T) {
	dsn := os.Getenv("CYBERFIELD_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("CYBERFIELD_TEST_DATABASE_URL is not set; skipping PostgreSQL integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	dsn = testdb.IsolatedDSN(t, dsn)
	store, err := postgres.Open(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(store.Close)
	require.NoError(t, store.ResetForTest(ctx))
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	driver := riverpgxv5.New(pool)
	migrator, err := rivermigrate.New(driver, nil)
	require.NoError(t, err)
	_, err = migrator.Migrate(ctx, rivermigrate.DirectionUp, nil)
	require.NoError(t, err)

	artifactStore := artifact.NewLocalStore(t.TempDir())
	raw := initializationBundle(t)
	service := catalog.NewServiceWithArtifacts(store, sandbox.NewService(store, store), artifactStore, catalog.WithInitializationValidator(initialization.BundleValidator{}), catalog.WithScenarioVerificationValidator(scenarioverify.BundleValidator{}))
	revision, err := service.PublishRawScenarioBundle(ctx, "recovery-campus", raw)
	require.NoError(t, err)
	sandboxIDs, err := service.PrepareScenario(ctx, revision.ID, 1)
	require.NoError(t, err)
	sandboxID := sandboxIDs[0]

	secretStore, err := secret.NewLocalStore(t.TempDir(), make([]byte, 32))
	require.NoError(t, err)
	ansible := newFailOnceAnsible()
	provider := &initializationProvider{topology: sandboxID}
	values := initialization.NewGeneratedValueService(store, secretStore)
	initializer := initialization.NewInitializer(store, store, artifactStore, values, ansible, "http://sysbox.test", 3)
	verifier := initialization.NewInitializationVerifier(store, store, artifactStore, initialization.NewValueVerifier(&capturedDigestGuest{ansible: ansible}), "http://sysbox.test", 3)
	provisioner := sandbox.NewProvisioner(store, store, store, provider).WithRetryAfter(10 * time.Millisecond)
	retainedLogs := &lockedBuffer{}

	first := newInitializationRiverClient(t, driver, provisioner, initializer, verifier, retainedLogs)
	firstRuntime := startInitializationRuntime(t, ctx, store, first)
	require.Eventually(t, func() bool { return ansible.callCount() == 1 }, 8*time.Second, 20*time.Millisecond)

	firstRef, firstDigest := generatedValueIdentity(t, ctx, pool, sandboxID)
	require.NoError(t, firstRuntime.Stop(ctx))
	box, err := store.GetSandbox(ctx, sandboxID)
	require.NoError(t, err)
	require.Equal(t, sandbox.SandboxInitializing, box.State())

	restarted := newInitializationRiverClient(t, riverpgxv5.New(pool), provisioner, initializer, verifier, retainedLogs)
	restartedRuntime := startInitializationRuntime(t, ctx, store, restarted)
	require.Eventually(t, func() bool {
		current, getErr := store.GetSandbox(ctx, sandboxID)
		return getErr == nil && current.State() == sandbox.SandboxReady
	}, 10*time.Second, 20*time.Millisecond)
	require.NoError(t, restartedRuntime.Stop(ctx))

	secondRef, secondDigest := generatedValueIdentity(t, ctx, pool, sandboxID)
	require.Equal(t, firstRef, secondRef)
	require.Equal(t, firstDigest, secondDigest)
	require.Equal(t, 2, ansible.callCount())
	require.Equal(t, ansible.plaintexts()[0], ansible.plaintexts()[1])
	knownPlaintext := ansible.plaintexts()[0]
	require.NotEmpty(t, knownPlaintext)

	initializationRecord, err := store.GetInitialization(ctx, sandboxID, 1)
	require.NoError(t, err)
	require.Equal(t, initialization.InitializationVerified, initializationRecord.State)
	require.Equal(t, 2, initializationRecord.Attempt)
	metadata, err := store.ListGeneratedValueMetadata(ctx, sandboxID, 1)
	require.NoError(t, err)
	require.Len(t, metadata, 1)
	require.Equal(t, initialization.GeneratedValueVerified, metadata[0].State)

	assertNoKnownPlaintextInDatabase(t, ctx, pool, knownPlaintext)
	const adminToken = "integration-admin-token"
	request := httptest.NewRequest(http.MethodGet, "/v1/sandboxes/"+sandboxID, nil)
	request.Header.Set("Authorization", "Bearer "+adminToken)
	response := httptest.NewRecorder()
	httpapi.NewServer(httpapi.Dependencies{Application: service, Sandboxes: store, AdminToken: adminToken}).ServeHTTP(response, request)
	require.Equal(t, http.StatusOK, response.Code)
	require.NotContains(t, response.Body.String(), knownPlaintext)
	require.NotContains(t, response.Body.String(), firstRef)
	require.NotContains(t, ansible.diagnostics(), knownPlaintext)
	require.NotEmpty(t, retainedLogs.String())
	require.NotContains(t, retainedLogs.String(), knownPlaintext)
}

func initializationBundle(t *testing.T) []byte {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "initialize"), 0o700))
	require.NoError(t, os.Mkdir(filepath.Join(root, "verification"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "scenario.yaml"), []byte("name: recovery-campus\nprovider: sysbox\nsource: topology.hcl\ninitialization: initialize/manifest.yaml\nverification: verification/checks.yaml\n"), 0o600))
	topology := `resource "sysbox_network" "sandbox" {
  cidr = "${CYBERFIELD_INSTANCE_CIDR}"
}

resource "sysbox_node" "service" {}
`
	require.NoError(t, os.WriteFile(filepath.Join(root, "topology.hcl"), []byte(topology), 0o600))
	manifest := "version: 1\nadapter: ansible\nplaybook: initialize/playbook.yaml\ntimeout_seconds: 30\nvalues:\n  - key: web_proof\n    purpose: canary\n    generator: {type: random_token, bytes: 24}\n    expose_as: WEB_PROOF\nverifications:\n  - key: web_proof\n    type: command_digest\n    node: service\n    argv: [sha256sum, /proof]\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "initialize", "manifest.yaml"), []byte(manifest), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "initialize", "playbook.yaml"), []byte("- hosts: service\n  tasks: []\n"), 0o600))
	checks := `version: 1
service_checks:
  - {name: service-local, node: service, argv: [true], expected_exit_code: 0, timeout_seconds: 5}
network_checks:
  - {name: service-self, source_node: service, target_node: service, target_service: service-local, expectation: allow, port: 80, path: /health, timeout_seconds: 5}
`
	require.NoError(t, os.WriteFile(filepath.Join(root, "verification", "checks.yaml"), []byte(checks), 0o600))
	raw, _, err := catalog.BuildBundle(root)
	require.NoError(t, err)
	return raw
}

type failOnceAnsible struct {
	mu         sync.Mutex
	calls      int
	values     []string
	diagnostic string
}

func newFailOnceAnsible() *failOnceAnsible {
	return &failOnceAnsible{diagnostic: "ansible execution failed"}
}

func (a *failOnceAnsible) Run(_ context.Context, request initialization.AnsibleRunRequest) (initialization.AnsibleRunResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	a.values = append(a.values, string(request.Values["web_proof"]))
	if a.calls == 1 {
		return initialization.AnsibleRunResult{ExitCode: 2, Diagnostics: a.diagnostic}, errors.New("ansible execution failed")
	}
	return initialization.AnsibleRunResult{ExitCode: 0, Diagnostics: "ansible execution completed"}, nil
}

func (a *failOnceAnsible) callCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.calls
}

func (a *failOnceAnsible) plaintexts() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.values...)
}

func (a *failOnceAnsible) diagnostics() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.diagnostic
}

type capturedDigestGuest struct{ ansible *failOnceAnsible }

func (g *capturedDigestGuest) Exec(context.Context, string, string, initialization.GuestExecutionRequest) (initialization.GuestExecutionResult, error) {
	values := g.ansible.plaintexts()
	if len(values) == 0 {
		return initialization.GuestExecutionResult{}, errors.New("proof is unavailable")
	}
	digest := sha256.Sum256([]byte(values[len(values)-1]))
	return initialization.GuestExecutionResult{Status: initialization.GuestExecutionCompleted, ExitCode: 0, Stdout: []byte(hex.EncodeToString(digest[:]) + "\n")}, nil
}

type initializationProvider struct{ topology string }

func (p *initializationProvider) PrepareProvision(sandbox.ProvisionRequest) (sandbox.ProviderOperation, error) {
	handle, _ := sandbox.NewProviderHandle(json.RawMessage(`{"topology":"` + p.topology + `"}`))
	return sandbox.ProviderOperation{ExternalID: "initialization-operation", InstanceKey: p.topology, Status: sandbox.OperationPending, Handle: handle}, nil
}

func (p *initializationProvider) Provision(context.Context, sandbox.ProvisionRequest) (sandbox.ProviderOperation, error) {
	handle, _ := sandbox.NewProviderHandle(json.RawMessage(`{"topology":"` + p.topology + `"}`))
	return sandbox.ProviderOperation{ExternalID: "initialization-operation", InstanceKey: p.topology, Status: sandbox.OperationSucceeded, Handle: handle}, nil
}

func (*initializationProvider) ObserveOperation(_ context.Context, operation sandbox.ProviderOperation) (sandbox.ProviderOperation, error) {
	return operation, nil
}

func (*initializationProvider) Health(context.Context, sandbox.ProviderHandle) (sandbox.HealthObservation, error) {
	return sandbox.HealthObservation{Status: sandbox.HealthHealthy, ObservedAt: time.Now().UTC()}, nil
}

func newInitializationRiverClient(t *testing.T, driver *riverpgxv5.Driver, provisioner *sandbox.Provisioner, initializer *initialization.Initializer, verifier *initialization.InitializationVerifier, retainedLogs *lockedBuffer) *river.Client[pgx.Tx] {
	t.Helper()
	workers := river.NewWorkers()
	river.AddWorker(workers, riveradapter.NewProvisionWorker(provisioner.Handle).WithFinalizer(provisioner.FinalizeFailure))
	river.AddWorker(workers, riveradapter.NewInitializeWorker(initializer.Handle).WithFinalizer(initializer.FinalizeFailure))
	river.AddWorker(workers, riveradapter.NewVerifyWorker(verifier.Handle).WithFinalizer(verifier.FinalizeFailure))
	client, err := river.NewClient(driver, &river.Config{
		Queues:  map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 1}},
		Workers: workers,
		Logger:  slog.New(slog.NewTextHandler(retainedLogs, nil)),
	})
	require.NoError(t, err)
	return client
}

type initializationRuntime struct {
	client     *river.Client[pgx.Tx]
	cancel     context.CancelFunc
	done       <-chan error
	cancelOnce sync.Once
	stopMu     sync.Mutex
	stopped    bool
}

func startInitializationRuntime(t *testing.T, parent context.Context, store *postgres.Store, client *river.Client[pgx.Tx]) *initializationRuntime {
	t.Helper()
	dispatchCtx, cancel := context.WithCancel(parent)
	runtime := &initializationRuntime{client: client, cancel: cancel, done: runInitializationDispatcher(dispatchCtx, store, client)}
	if err := client.Start(parent); err != nil {
		cancel()
		<-runtime.done
		require.NoError(t, err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cleanupCancel()
		if err := runtime.Stop(cleanupCtx); err != nil {
			t.Errorf("stop initialization workers: %v", err)
		}
	})
	return runtime
}

func (r *initializationRuntime) Stop(ctx context.Context) error {
	r.stopMu.Lock()
	defer r.stopMu.Unlock()
	if r.stopped {
		return nil
	}
	r.cancelOnce.Do(r.cancel)
	var joinErr error
	select {
	case err := <-r.done:
		if !errors.Is(err, context.Canceled) {
			joinErr = err
		}
	case <-ctx.Done():
		joinErr = ctx.Err()
	}
	stopErr := r.client.Stop(ctx)
	if stopErr == nil {
		r.stopped = true
	}
	return errors.Join(joinErr, stopErr)
}

type lockedBuffer struct {
	mu  sync.Mutex
	raw []byte
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.raw = append(b.raw, p...)
	return len(p), nil
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.raw)
}

func runInitializationDispatcher(ctx context.Context, store *postgres.Store, client *river.Client[pgx.Tx]) <-chan error {
	done := make(chan error, 1)
	dispatcher := riveradapter.NewDispatcher(store, riveradapter.NewRiverInserter(client), 100*time.Millisecond)
	go func() {
		defer close(done)
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			if _, err := dispatcher.Dispatch(ctx, 100); err != nil {
				done <- err
				return
			}
			select {
			case <-ctx.Done():
				done <- ctx.Err()
				return
			case <-ticker.C:
			}
		}
	}()
	return done
}

func generatedValueIdentity(t *testing.T, ctx context.Context, pool *pgxpool.Pool, sandboxID string) (string, string) {
	t.Helper()
	var ref, digest string
	require.NoError(t, pool.QueryRow(ctx, `SELECT secret_ref,digest FROM generated_value_instances WHERE sandbox_id=$1 AND generation=1 AND definition_key='web_proof'`, sandboxID).Scan(&ref, &digest))
	return ref, digest
}

func assertNoKnownPlaintextInDatabase(t *testing.T, ctx context.Context, pool *pgxpool.Pool, plaintext string) {
	t.Helper()
	for _, table := range []string{"scenario_revisions", "sandboxes", "provider_operations", "domain_events", "job_intents", "initializations", "generated_value_instances", "river_job"} {
		var rows string
		require.NoError(t, pool.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(to_jsonb(t)), '[]'::jsonb)::text FROM `+table+` AS t`).Scan(&rows), table)
		require.NotContains(t, rows, plaintext, table)
	}
}
