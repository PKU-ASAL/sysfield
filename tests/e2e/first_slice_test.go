package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pku-asal/cyberfield/internal/infra/postgres"
	riveradapter "github.com/pku-asal/cyberfield/internal/infra/river"
	"github.com/pku-asal/cyberfield/internal/infra/sysbox"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/initialization"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	testdb "github.com/pku-asal/cyberfield/internal/testkit/postgres"
	cfapi "github.com/pku-asal/cyberfield/internal/transport/httpapi"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

const testAdminToken = "e2e-admin-token"

func TestFirstSliceProvisionsTwoIsolatedSandboxes(t *testing.T) {
	dsn := os.Getenv("CYBERFIELD_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("CYBERFIELD_TEST_DATABASE_URL is not set")
	}
	dsn = testdb.IsolatedDSN(t, dsn)
	ctx := context.Background()
	store, err := postgres.Open(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(store.Close)
	fake := newFakeSysbox(t)
	provider, err := sysbox.NewProvider(fake.URL, fake.Client(), "host-a")
	require.NoError(t, err)
	service := scenario.NewService(store, sandbox.NewService(store, store))
	handler := cfapi.NewServer(cfapi.Dependencies{Application: service, Sandboxes: store, AdminToken: testAdminToken})

	revisionID := publishFixture(t, handler)
	sandboxIDs := prepare(t, handler, revisionID)
	client := startWorkers(t, ctx, dsn, store, sandbox.NewProvisioner(store, store, store, provider).WithRetryAfter(5*time.Millisecond))
	require.Eventually(t, func() bool {
		boxes, listErr := store.ListSandboxes(ctx)
		return listErr == nil && len(boxes) == 2 && boxes[0].State() == sandbox.SandboxReady && boxes[1].State() == sandbox.SandboxReady
	}, 8*time.Second, 20*time.Millisecond)
	stopCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	require.NoError(t, client.Stop(stopCtx))
	expectedNetworks := make(map[string]struct{ cidr, web string }, len(sandboxIDs))
	for _, sandboxID := range sandboxIDs {
		lease, leaseErr := store.GetNetworkLease(ctx, sandboxID, 1)
		require.NoError(t, leaseErr)
		prefix := lease.Snapshot().SubnetCIDR
		webAddress := prefix.Addr().As4()
		webAddress[3] = 10
		expectedNetworks[sandboxID] = struct{ cidr, web string }{cidr: prefix.String(), web: fmt.Sprintf("%d.%d.%d.%d/24", webAddress[0], webAddress[1], webAddress[2], webAddress[3])}
	}
	require.NotEqual(t, expectedNetworks[sandboxIDs[0]].cidr, expectedNetworks[sandboxIDs[1]].cidr)

	fake.mu.Lock()
	require.Len(t, fake.hcl, 2)
	for name, hcl := range fake.hcl {
		require.Contains(t, hcl, `substrate "docker"`)
		require.Contains(t, hcl, `source       = "docker.1ms.run/library/python@sha256:db3ff2e1800a8581e2c48a27c3995339d47bdf046da21c7627accd3d51053a93"`)
		require.NotContains(t, hcl, "${CYBERFIELD_")
		sandboxID := strings.TrimPrefix(strings.TrimSuffix(name, "-g1"), "cf-")
		expected, ok := expectedNetworks[sandboxID]
		require.True(t, ok, "unexpected Sysbox instance %s", name)
		require.Contains(t, hcl, expected.cidr)
		require.Contains(t, hcl, expected.web)
	}
	require.Len(t, fake.applies, 2)
	for _, count := range fake.applies {
		require.Equal(t, 1, count)
	}
	fake.mu.Unlock()

	// API reconstruction reads durable state and causes no external mutations.
	restarted := cfapi.NewServer(cfapi.Dependencies{Application: scenario.NewService(store, sandbox.NewService(store, store)), Sandboxes: store, AdminToken: testAdminToken})
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/v1/sandboxes", nil)
	request.Header.Set("Authorization", "Bearer "+testAdminToken)
	restarted.ServeHTTP(recorder, request)
	require.Equal(t, http.StatusOK, recorder.Code)
	var listed struct {
		Sandboxes []struct {
			ID    string               `json:"id"`
			State sandbox.SandboxState `json:"state"`
		} `json:"sandboxes"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &listed))
	require.Len(t, listed.Sandboxes, 2)
	require.ElementsMatch(t, sandboxIDs, []string{listed.Sandboxes[0].ID, listed.Sandboxes[1].ID})
	for _, box := range listed.Sandboxes {
		require.Equal(t, sandbox.SandboxReady, box.State)
	}
	fake.mu.Lock()
	require.Len(t, fake.applies, 2)
	fake.mu.Unlock()
}

func TestProvisionRecoveryObservesPersistedRunWithoutRepeatingMutations(t *testing.T) {
	dsn := os.Getenv("CYBERFIELD_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("CYBERFIELD_TEST_DATABASE_URL is not set")
	}
	dsn = testdb.IsolatedDSN(t, dsn)
	ctx := context.Background()
	store, err := postgres.Open(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(store.Close)
	fake := newFakeSysbox(t)
	provider, err := sysbox.NewProvider(fake.URL, fake.Client(), "host-a")
	require.NoError(t, err)
	handler := cfapi.NewServer(cfapi.Dependencies{Application: scenario.NewService(store, sandbox.NewService(store, store)), Sandboxes: store, AdminToken: testAdminToken})

	revisionID := publishFixture(t, handler)
	sandboxIDs := prepare(t, handler, revisionID)
	first := startWorkers(t, ctx, dsn, store, sandbox.NewProvisioner(store, store, store, provider).WithRetryAfter(5*time.Second))
	require.Eventually(t, func() bool {
		for _, id := range sandboxIDs {
			box, loadErr := store.GetSandbox(ctx, id)
			if loadErr != nil || box.ProviderOperation().Status != sandbox.OperationRunning {
				return false
			}
		}
		return true
	}, 30*time.Second, 20*time.Millisecond, "apply result should be persisted before run observation")
	stopCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	require.NoError(t, first.Stop(stopCtx))
	cancel()

	fake.mu.Lock()
	require.Len(t, fake.hcl, 2)
	require.Len(t, fake.plans, 2)
	require.Len(t, fake.applies, 2)
	require.Empty(t, fake.runGets)
	for name := range fake.hcl {
		require.Equal(t, 1, fake.topologyCreates[name])
		require.Equal(t, 1, fake.planCreates[name])
	}
	fake.mu.Unlock()

	second := startWorkersWithoutDispatch(t, ctx, dsn, store, sandbox.NewProvisioner(store, store, store, provider).WithRetryAfter(5*time.Millisecond))
	require.Eventually(t, func() bool {
		for _, id := range sandboxIDs {
			box, loadErr := store.GetSandbox(ctx, id)
			if loadErr != nil || box.State() != sandbox.SandboxReady {
				return false
			}
		}
		return true
	}, 8*time.Second, 20*time.Millisecond)
	stopCtx, cancel = context.WithTimeout(ctx, 3*time.Second)
	require.NoError(t, second.Stop(stopCtx))
	cancel()

	fake.mu.Lock()
	defer fake.mu.Unlock()
	require.Len(t, fake.hcl, 2, "restart must not create another topology")
	require.Len(t, fake.plans, 2, "restart must not create another plan")
	for name, count := range fake.applies {
		require.Equal(t, 1, fake.topologyCreates[name], "restart repeated topology create for %s", name)
		require.Equal(t, 1, fake.planCreates[name], "restart repeated plan create for %s", name)
		require.Equal(t, 1, count, "restart repeated apply for %s", name)
		runID := "run-" + name
		require.GreaterOrEqual(t, fake.runGets[runID], 1, "restart did not observe persisted run %s", runID)
	}
}

func publishFixture(t *testing.T, handler http.Handler) string {
	t.Helper()
	directory := filepath.Join("..", "..", "assets", "scenarios", "test-small")
	manifestBytes, err := os.ReadFile(filepath.Join(directory, "scenario.yaml"))
	require.NoError(t, err)
	var manifest struct{ Name, Provider, Source string }
	require.NoError(t, yaml.Unmarshal(manifestBytes, &manifest))
	content, err := os.ReadFile(filepath.Join(directory, manifest.Source))
	require.NoError(t, err)
	body, err := json.Marshal(map[string]string{"provider": manifest.Provider, "source": manifest.Source, "content": string(content)})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/v1/scenarios/"+manifest.Name+"/revisions", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+testAdminToken)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var response struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
	return response.ID
}
func prepare(t *testing.T, handler http.Handler, revision string) []string {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/scenario-revisions/"+revision+"/prepare", strings.NewReader(`{"instances":2}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+testAdminToken)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusAccepted, rec.Code, rec.Body.String())
	var response struct {
		IDs []string `json:"sandbox_ids"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
	return response.IDs
}

func startWorkers(t *testing.T, ctx context.Context, dsn string, store *postgres.Store, provisioner *sandbox.Provisioner) *workerRuntime {
	t.Helper()
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	driver := riverpgxv5.New(pool)
	migrator, err := rivermigrate.New(driver, nil)
	require.NoError(t, err)
	_, err = migrator.Migrate(ctx, rivermigrate.DirectionUp, nil)
	require.NoError(t, err)
	workers := river.NewWorkers()
	river.AddWorker(workers, riveradapter.NewProvisionWorker(provisioner.Handle).WithFinalizer(provisioner.FinalizeFailure))
	initializer := initialization.NewInitializer(store, store, nil, nil, nil, "http://unused", 3)
	verifier := initialization.NewInitializationVerifier(store, store, nil, nil, "http://unused", 3)
	river.AddWorker(workers, riveradapter.NewInitializeWorker(initializer.Handle).WithFinalizer(initializer.FinalizeFailure))
	river.AddWorker(workers, riveradapter.NewVerifyWorker(verifier.Handle).WithFinalizer(verifier.FinalizeFailure))
	client, err := river.NewClient(driver, &river.Config{Queues: e2eQueues(2), Workers: workers})
	require.NoError(t, err)
	dispatched, err := riveradapter.NewDispatcher(store, riveradapter.NewRiverInserter(client), time.Minute).Dispatch(ctx, 10)
	require.NoError(t, err)
	require.Equal(t, 2, dispatched)
	require.NoError(t, client.Start(ctx))
	runtime := newWorkerRuntime(ctx, store, riveradapter.NewRiverInserter(client), client)
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := runtime.Stop(cleanupCtx); err != nil {
			t.Errorf("stop E2E workers: %v", err)
		}
	})
	return runtime
}

func startWorkersWithoutDispatch(t *testing.T, ctx context.Context, dsn string, store *postgres.Store, provisioner *sandbox.Provisioner) *workerRuntime {
	t.Helper()
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	driver := riverpgxv5.New(pool)
	workers := river.NewWorkers()
	river.AddWorker(workers, riveradapter.NewProvisionWorker(provisioner.Handle).WithFinalizer(provisioner.FinalizeFailure))
	initializer := initialization.NewInitializer(store, store, nil, nil, nil, "http://unused", 3)
	verifier := initialization.NewInitializationVerifier(store, store, nil, nil, "http://unused", 3)
	river.AddWorker(workers, riveradapter.NewInitializeWorker(initializer.Handle).WithFinalizer(initializer.FinalizeFailure))
	river.AddWorker(workers, riveradapter.NewVerifyWorker(verifier.Handle).WithFinalizer(verifier.FinalizeFailure))
	client, err := river.NewClient(driver, &river.Config{Queues: e2eQueues(2), Workers: workers})
	require.NoError(t, err)
	require.NoError(t, client.Start(ctx))
	runtime := newWorkerRuntime(ctx, store, riveradapter.NewRiverInserter(client), client)
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := runtime.Stop(cleanupCtx); err != nil {
			t.Errorf("stop E2E workers: %v", err)
		}
	})
	return runtime
}

func e2eQueues(maxWorkers int) map[string]river.QueueConfig {
	return map[string]river.QueueConfig{
		river.QueueDefault:       {MaxWorkers: maxWorkers},
		"competition-parallel":   {MaxWorkers: maxWorkers},
		"competition-serialized": {MaxWorkers: 1},
	}
}

type workerRuntime struct {
	client     *river.Client[pgx.Tx]
	cancel     context.CancelFunc
	done       <-chan struct{}
	cancelOnce sync.Once
	stopMu     sync.Mutex
	stopped    bool
}

func newWorkerRuntime(parent context.Context, store sandbox.JobIntentStore, inserter riveradapter.JobInserter, client *river.Client[pgx.Tx]) *workerRuntime {
	ctx, cancel := context.WithCancel(parent)
	dispatcher := riveradapter.NewDispatcher(store, inserter, time.Minute)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			_, _ = dispatcher.Dispatch(ctx, 100)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return &workerRuntime{client: client, cancel: cancel, done: done}
}

func (r *workerRuntime) Stop(ctx context.Context) error {
	r.stopMu.Lock()
	defer r.stopMu.Unlock()
	if r.stopped {
		return nil
	}
	r.cancelOnce.Do(r.cancel)
	var joinErr error
	select {
	case <-r.done:
	case <-ctx.Done():
		joinErr = ctx.Err()
	}
	stopErr := r.client.Stop(ctx)
	if stopErr == nil {
		r.stopped = true
	}
	return errors.Join(joinErr, stopErr)
}

type fakeSysbox struct {
	*httptest.Server
	mu              sync.Mutex
	hcl             map[string]string
	plans           map[string]string
	runs            map[string]string
	topologyCreates map[string]int
	planCreates     map[string]int
	applies         map[string]int
	runGets         map[string]int
}

func newFakeSysbox(t *testing.T) *fakeSysbox {
	f := &fakeSysbox{
		hcl: map[string]string{}, plans: map[string]string{}, runs: map[string]string{},
		topologyCreates: map[string]int{}, planCreates: map[string]int{}, applies: map[string]int{}, runGets: map[string]int{},
	}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}
func (f *fakeSysbox) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1/topologies":
		var req struct {
			Name string `json:"name"`
			HCL  string `json:"hcl"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.hcl[req.Name] = req.HCL
		f.topologyCreates[req.Name]++
		_ = json.NewEncoder(w).Encode(map[string]string{"name": req.Name})
	case r.Method == http.MethodGet && len(parts) == 4 && parts[3] == "hcl":
		name := parts[2]
		hcl, ok := f.hcl[name]
		if !ok {
			http.Error(w, "topology not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte(hcl))
	case r.Method == http.MethodPost && len(parts) == 4 && parts[3] == "plans":
		name := parts[2]
		plan := "plan-" + name
		f.plans[name] = plan
		f.planCreates[name]++
		digest := digest(f.hcl[name])
		_ = json.NewEncoder(w).Encode(map[string]any{"id": plan, "revision": digest[:12], "status": "planned", "actions": []any{}, "fingerprint": map[string]string{"config_sha256": digest}})
	case r.Method == http.MethodPost && len(parts) == 4 && parts[3] == "apply":
		name := parts[2]
		run := "run-" + name
		f.runs[run] = name
		f.applies[name]++
		_ = json.NewEncoder(w).Encode(map[string]string{"run_id": run, "agent_id": "host-a"})
	case r.Method == http.MethodGet && len(parts) == 3 && parts[1] == "runs":
		run := parts[2]
		f.runGets[run]++
		name := f.runs[run]
		_ = json.NewEncoder(w).Encode(map[string]string{"id": run, "topology": name, "plan_id": f.plans[name], "agent_id": "host-a", "status": "done"})
	case r.Method == http.MethodGet && len(parts) == 4 && parts[3] == "health":
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "healthy"})
	default:
		http.Error(w, fmt.Sprintf("unhandled %s %s", r.Method, r.URL.Path), http.StatusNotFound)
	}
}
func digest(value string) string {
	rev, _ := scenario.NewScenarioRevision("x", "sysbox", "x", []byte(value))
	return rev.Digest
}
