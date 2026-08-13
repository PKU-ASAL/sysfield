package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pku-asal/cyberfield/internal/adapter/sysbox"
	cfapi "github.com/pku-asal/cyberfield/internal/api"
	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/pku-asal/cyberfield/internal/infra/jobs"
	"github.com/pku-asal/cyberfield/internal/infra/postgres"
	"github.com/pku-asal/cyberfield/internal/testdb"
	"github.com/pku-asal/cyberfield/internal/workflow"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
	"github.com/stretchr/testify/require"
)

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
	service := workflow.NewService(store, store)
	handler := cfapi.NewServer(cfapi.Dependencies{Application: service, Sandboxes: store})

	revisionID := publish(t, handler)
	prepare(t, handler, revisionID)
	client := startWorkers(t, ctx, dsn, store, workflow.NewProvisioner(store, store, provider).WithRetryAfter(5*time.Millisecond))
	require.Eventually(t, func() bool {
		boxes, listErr := store.ListSandboxes(ctx)
		return listErr == nil && len(boxes) == 2 && boxes[0].State() == core.SandboxReady && boxes[1].State() == core.SandboxReady
	}, 8*time.Second, 20*time.Millisecond)
	stopCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	require.NoError(t, client.Stop(stopCtx))

	fake.mu.Lock()
	require.Len(t, fake.hcl, 2)
	var combined string
	for _, hcl := range fake.hcl {
		combined += hcl
	}
	require.Contains(t, combined, "10.200.1.0/24")
	require.Contains(t, combined, "10.200.2.0/24")
	require.Len(t, fake.applies, 2)
	for _, count := range fake.applies {
		require.Equal(t, 1, count)
	}
	fake.mu.Unlock()

	// API reconstruction reads durable state and causes no external mutations.
	restarted := cfapi.NewServer(cfapi.Dependencies{Application: workflow.NewService(store, store), Sandboxes: store})
	recorder := httptest.NewRecorder()
	restarted.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/sandboxes", nil))
	require.Equal(t, http.StatusOK, recorder.Code)
	fake.mu.Lock()
	require.Len(t, fake.applies, 2)
	fake.mu.Unlock()
}

func publish(t *testing.T, handler http.Handler) string {
	t.Helper()
	body, err := json.Marshal(map[string]string{"provider": "sysbox", "source": "topology.hcl", "content": `cidr = "${CYBERFIELD_INSTANCE_CIDR}"`})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/v1/scenarios/campus/revisions", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var response struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
	return response.ID
}
func prepare(t *testing.T, handler http.Handler, revision string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/scenario-revisions/"+revision+"/prepare", strings.NewReader(`{"instances":2}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusAccepted, rec.Code, rec.Body.String())
}

func startWorkers(t *testing.T, ctx context.Context, dsn string, store *postgres.Store, provisioner *workflow.Provisioner) *river.Client[pgx.Tx] {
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
	river.AddWorker(workers, jobs.NewProvisionWorker(provisioner.Handle).WithFinalizer(provisioner.FinalizeFailure))
	client, err := river.NewClient(driver, &river.Config{Queues: map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 2}}, Workers: workers})
	require.NoError(t, err)
	dispatched, err := jobs.NewDispatcher(store, jobs.NewRiverInserter(client), time.Minute).Dispatch(ctx, 10)
	require.NoError(t, err)
	require.Equal(t, 2, dispatched)
	require.NoError(t, client.Start(ctx))
	return client
}

type fakeSysbox struct {
	*httptest.Server
	mu      sync.Mutex
	hcl     map[string]string
	plans   map[string]string
	runs    map[string]string
	applies map[string]int
}

func newFakeSysbox(t *testing.T) *fakeSysbox {
	f := &fakeSysbox{hcl: map[string]string{}, plans: map[string]string{}, runs: map[string]string{}, applies: map[string]int{}}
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
		_ = json.NewEncoder(w).Encode(map[string]string{"name": req.Name})
	case r.Method == http.MethodPost && len(parts) == 4 && parts[3] == "plans":
		name := parts[2]
		plan := "plan-" + name
		f.plans[name] = plan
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
		name := f.runs[run]
		_ = json.NewEncoder(w).Encode(map[string]string{"id": run, "topology": name, "plan_id": f.plans[name], "agent_id": "host-a", "status": "done"})
	case r.Method == http.MethodGet && len(parts) == 4 && parts[3] == "health":
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "healthy"})
	default:
		http.Error(w, fmt.Sprintf("unhandled %s %s", r.Method, r.URL.Path), http.StatusNotFound)
	}
}
func digest(value string) string {
	rev, _ := core.NewScenarioRevision("x", "sysbox", "x", []byte(value))
	return rev.Digest
}
