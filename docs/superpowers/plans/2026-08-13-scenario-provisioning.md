# Scenario Provisioning Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build the first runnable CyberField vertical slice that publishes one immutable scenario revision and asynchronously provisions two independent, healthy Sysbox-backed sandbox instances.

**Architecture:** A Go modular monolith exposes an HTTP API and API-backed CLI. PostgreSQL stores scenario and sandbox state; River executes durable provision jobs. The workflow calls Sysbox only through a provider port, records opaque topology/run references, observes ambiguous outcomes before retrying, and marks an instance `Ready` only after the Sysbox run and topology health both succeed.

**Tech Stack:** Go 1.26.1, PostgreSQL 16+, pgx/v5, River PostgreSQL job queue, Cobra, standard `net/http`, OpenAPI 3.1, Testify, Docker Compose for local PostgreSQL.

## Global Constraints

- CyberField is a sandbox control plane and never hosts an agent runner.
- Sysbox is accessed through its versioned HTTP API; CyberField does not import Sysbox Go packages or execute its CLI in the formal control path.
- Domain code does not import HTTP, PostgreSQL, River, Sysbox, or adapter implementations.
- Slow external operations run as durable jobs and never block an HTTP request until Sysbox completion.
- One scenario revision is immutable and provisions two independent sandbox instances for the first milestone.
- Provider coordinates are opaque to the domain model.
- Public domain events use sandbox terminology rather than Sysbox implementation terms.
- The CLI calls the CyberField HTTP API and never accesses PostgreSQL or Sysbox directly.
- This plan does not implement leases, ingress, egress, reset, observations, competitions, Kubernetes, or a web UI.

---

## File Map

```text
cmd/cyberfield/main.go                 API-backed CLI entry point
cmd/cyberfieldd/main.go                api / worker / all process composition
internal/core/scenario.go              scenario revision model and digest rules
internal/core/sandbox.go               sandbox model and state transitions
internal/core/ports.go                 repository, provider, and job ports
internal/core/events.go                first milestone event envelopes
internal/workflow/provision.go         durable provision state machine
internal/workflow/service.go           publish and prepare application service
internal/adapter/sysbox/client.go      typed Sysbox HTTP client
internal/adapter/sysbox/provider.go    provider-port implementation
internal/api/server.go                 routes, JSON errors, health endpoint
internal/api/scenario.go               publish scenario handler
internal/api/sandbox.go                prepare/list/get sandbox handlers
internal/infra/postgres/store.go       pgx pool and transaction boundary
internal/infra/postgres/scenario.go    scenario persistence
internal/infra/postgres/sandbox.go     sandbox persistence and optimistic updates
internal/infra/jobs/client.go          River client and job insertion adapter
internal/infra/jobs/provision.go       River provision worker registration
internal/infra/config/config.go        environment configuration
api/openapi.yaml                       public HTTP contract
scripts/validate-openapi/main.go       deterministic OpenAPI structural check
migrations/001_initial.sql             scenarios, revisions, sandboxes, events
deployments/compose/compose.yaml       local PostgreSQL
scenarios/campus-easy/scenario.yaml    first scenario metadata
scenarios/campus-easy/topology.hcl     minimal Sysbox topology fixture
tests/contract/sysbox_test.go          Sysbox wire-contract tests
tests/integration/provision_test.go    PostgreSQL/River workflow integration
tests/e2e/first_slice_test.go           API-to-fake-Sysbox vertical test
```

## Task 1: Repository Skeleton And Core State Machines

**Files:**
- Create: `go.mod`
- Create: `internal/core/scenario.go`
- Create: `internal/core/scenario_test.go`
- Create: `internal/core/sandbox.go`
- Create: `internal/core/sandbox_test.go`
- Create: `internal/core/events.go`
- Create: `internal/core/ports.go`

**Interfaces:**
- Produces: `core.NewScenarioRevision`, `core.NewSandbox`, `(*Sandbox).MarkProvisioning`, `(*Sandbox).MarkProviderRun`, `(*Sandbox).MarkReady`, `(*Sandbox).Quarantine`.
- Produces: `core.SandboxProvider`, `core.ScenarioRepository`, `core.SandboxRepository`, and `core.JobEnqueuer` ports used by later tasks.

- [ ] **Step 1: Initialize the Go module and test dependencies**

Create `go.mod` with module path `github.com/pku-asal/cyberfield`, Go version `1.26.1`, and dependencies on Cobra, pgx/v5, River, and Testify. Resolve exact compatible versions with:

```bash
go mod init github.com/pku-asal/cyberfield
go get github.com/spf13/cobra@latest
go get github.com/jackc/pgx/v5@latest
go get github.com/riverqueue/river@latest
go get github.com/stretchr/testify@latest
```

Expected: `go.mod` and `go.sum` exist and `go mod tidy` succeeds.

- [ ] **Step 2: Write failing scenario revision tests**

Create tests proving that `NewScenarioRevision(scenarioID, provider, source, content)` computes a lowercase SHA-256 digest, rejects empty provider/source/content, copies input bytes, and generates an ID from the scenario ID plus the first 12 digest characters.

```go
func TestNewScenarioRevisionIsImmutable(t *testing.T) {
    content := []byte("resource \"sysbox_network\" \"lab\" {}")
    rev, err := NewScenarioRevision("campus-easy", "sysbox", "topology.hcl", content)
    require.NoError(t, err)
    require.Equal(t, "campus-easy-"+rev.Digest[:12], rev.ID)
    content[0] = 'X'
    require.NotEqual(t, content, rev.Content)
}
```

- [ ] **Step 3: Run the scenario tests and verify failure**

Run: `go test ./internal/core -run TestNewScenarioRevision -v`

Expected: FAIL because `NewScenarioRevision` is undefined.

- [ ] **Step 4: Implement the scenario model**

Define `ScenarioRevision` with `ID`, `ScenarioID`, `Provider`, `Source`, `Digest`, `Content`, and `CreatedAt`. Keep validation and digest construction in `NewScenarioRevision`; do not add YAML parsing yet.

- [ ] **Step 5: Write failing sandbox transition tests**

Test the exact state sequence `Pending -> Provisioning -> Ready`, provider run recording, and invalid direct transitions. Test that `Quarantine` is allowed from `Pending`, `Provisioning`, and `Ready`, preserves a non-empty reason, and increments `Version` on every transition.

```go
func TestSandboxProvisionLifecycle(t *testing.T) {
    box := NewSandbox("box-a", "campus-easy-rev", "sysbox")
    require.NoError(t, box.MarkProvisioning())
    require.NoError(t, box.MarkProviderRun(ProviderOperation{ExternalID: "run-1", Status: OperationRunning}))
    require.NoError(t, box.MarkReady())
    require.Equal(t, SandboxReady, box.State)
    require.Equal(t, int64(3), box.Version)
}
```

- [ ] **Step 6: Run sandbox tests and verify failure**

Run: `go test ./internal/core -run Sandbox -v`

Expected: FAIL because sandbox types are undefined.

- [ ] **Step 7: Implement models, errors, events, and ports**

Define:

```go
type SandboxState string
const (
    SandboxPending SandboxState = "pending"
    SandboxProvisioning SandboxState = "provisioning"
    SandboxReady SandboxState = "ready"
    SandboxQuarantined SandboxState = "quarantined"
)

type OperationStatus string
const (
    OperationPending OperationStatus = "pending"
    OperationRunning OperationStatus = "running"
    OperationSucceeded OperationStatus = "succeeded"
    OperationFailed OperationStatus = "failed"
)

type SandboxProvider interface {
    Provision(context.Context, ProvisionRequest) (ProviderOperation, error)
    ObserveOperation(context.Context, ProviderOperation) (ProviderOperation, error)
    Health(context.Context, ProviderHandle) (HealthObservation, error)
}
```

Repository methods must accept a transaction-neutral `context.Context`; optimistic update takes the expected version and returns `ErrConflict` when no row matches.

- [ ] **Step 8: Run and format core tests**

Run: `gofmt -w internal/core && go test ./internal/core -v`

Expected: PASS.

- [ ] **Step 9: Commit the core model**

```bash
git add go.mod go.sum internal/core
git commit -m "feat(core): define scenario and sandbox lifecycle"
```

## Task 2: PostgreSQL Persistence And Migration

**Files:**
- Create: `migrations/001_initial.sql`
- Create: `internal/infra/postgres/store.go`
- Create: `internal/infra/postgres/scenario.go`
- Create: `internal/infra/postgres/sandbox.go`
- Create: `internal/infra/postgres/store_test.go`
- Create: `deployments/compose/compose.yaml`

**Interfaces:**
- Consumes: core repository ports and optimistic `Sandbox.Version` from Task 1.
- Produces: `postgres.Open(ctx, dsn)`, `Store.SaveRevision`, `Store.CreateSandboxes`, `Store.GetSandbox`, `Store.ListSandboxes`, and `Store.UpdateSandbox`.

- [ ] **Step 1: Write the initial migration**

Create tables `scenario_revisions`, `sandboxes`, and `domain_events`. Use UUID/text application IDs, `jsonb` for opaque provider handle/operation payloads, UTC `timestamptz`, unique revision digest, unique provider instance key, and a partial unique index preventing more than one nonterminal provider operation per sandbox. Add a schema migration table and transactional migration runner.

- [ ] **Step 2: Add local PostgreSQL Compose configuration**

Use PostgreSQL 16, database/user/password `cyberfield`, healthcheck `pg_isready`, port `5432`, and a named volume. Do not include Sysbox or sensors in this compose file.

- [ ] **Step 3: Write failing persistence integration tests**

Tests require `CYBERFIELD_TEST_DATABASE_URL`; skip with an explicit message when absent. Cover revision round-trip, atomic creation of two sandboxes, stable ordering by ID, optimistic update conflict, and persistence of opaque provider JSON without interpretation.

```go
func TestUpdateSandboxUsesOptimisticVersion(t *testing.T) {
    store := testStore(t)
    box := core.NewSandbox("box-a", "rev-a", "sysbox")
    require.NoError(t, store.CreateSandboxes(ctx, []core.Sandbox{box}))
    stale := box
    require.NoError(t, box.MarkProvisioning())
    require.NoError(t, store.UpdateSandbox(ctx, box, 0))
    require.ErrorIs(t, store.UpdateSandbox(ctx, stale, 0), core.ErrConflict)
}
```

- [ ] **Step 4: Verify persistence tests fail**

Run:

```bash
docker compose -f deployments/compose/compose.yaml up -d postgres
CYBERFIELD_TEST_DATABASE_URL=postgres://cyberfield:cyberfield@localhost:5432/cyberfield?sslmode=disable go test ./internal/infra/postgres -v
```

Expected: FAIL because `postgres.Open` and repository methods are undefined.

- [ ] **Step 5: Implement pgx persistence**

Use `pgxpool.Pool`. Store timestamps in UTC. Execute `CreateSandboxes` in one transaction and insert matching append-only `SandboxProvisionRequested` events in the same transaction. Map PostgreSQL unique violations to `core.ErrAlreadyExists` and zero-row optimistic updates to `core.ErrConflict`.

- [ ] **Step 6: Run persistence and core tests**

Run:

```bash
gofmt -w internal/infra/postgres
CYBERFIELD_TEST_DATABASE_URL=postgres://cyberfield:cyberfield@localhost:5432/cyberfield?sslmode=disable go test ./internal/core ./internal/infra/postgres -v
```

Expected: PASS.

- [ ] **Step 7: Commit persistence**

```bash
git add migrations deployments/compose internal/infra/postgres
git commit -m "feat(store): persist scenarios and sandboxes"
```

## Task 3: Sysbox HTTP Provider Contract

**Files:**
- Create: `internal/adapter/sysbox/client.go`
- Create: `internal/adapter/sysbox/types.go`
- Create: `internal/adapter/sysbox/provider.go`
- Create: `internal/adapter/sysbox/provider_test.go`
- Create: `tests/contract/sysbox_test.go`

**Interfaces:**
- Consumes: `core.SandboxProvider` from Task 1.
- Produces: `sysbox.NewProvider(baseURL, httpClient, agentID)` and an implementation of `Provision`, `ObserveOperation`, and `Health`.

- [ ] **Step 1: Write the fake-server contract test**

The fake Sysbox server must assert the exact sequence and payloads:

```text
POST /v1/topologies
  {"name":"cf-box-a-g1","hcl":"..."}
POST /v1/topologies/cf-box-a-g1/plans
POST /v1/topologies/cf-box-a-g1/apply
  {"plan_id":"plan-1","agent_id":"host-a"}
GET /v1/runs/run-1
GET /v1/topologies/cf-box-a-g1/health
```

Return Sysbox-shaped JSON containing plan `id/revision/status/actions`, apply `run_id/agent_id`, run statuses `queued|assigned|running|done|failed|cancelled`, and health `healthy|drifted|unknown`.

- [ ] **Step 2: Verify the contract test fails**

Run: `go test ./tests/contract -run Sysbox -v`

Expected: FAIL because the Sysbox adapter is undefined.

- [ ] **Step 3: Implement the typed client and provider**

Use `net/http`, JSON with unknown response fields tolerated, request contexts, and a configurable client timeout. `Provision` must:

1. derive topology name `cf-<sandbox-id>-g<generation>` and validate it against `[A-Za-z0-9_-]+`;
2. create topology; on HTTP 409, GET the topology and continue only when its HCL digest matches the expected digest;
3. create a stored plan;
4. apply by plan ID and configured agent ID;
5. return an opaque provider handle plus `ProviderOperation{ExternalID: runID, Status: running}`.

Classify errors as transient, permanent, or ambiguous. On timeout after a mutation request may have reached Sysbox, return `core.ErrAmbiguousOperation` with enough handle data for observation; do not blindly repeat creation.

- [ ] **Step 4: Add failure contract cases**

Cover topology conflict with matching and mismatching HCL, Sysbox 422 as permanent, 503 as transient, failed run with its error, unknown health as not ready, and malformed JSON as protocol error.

- [ ] **Step 5: Run adapter and contract tests**

Run: `gofmt -w internal/adapter/sysbox tests/contract && go test ./internal/adapter/sysbox ./tests/contract -v`

Expected: PASS.

- [ ] **Step 6: Commit the Sysbox adapter**

```bash
git add internal/adapter/sysbox tests/contract
git commit -m "feat(sysbox): add sandbox provisioning provider"
```

## Task 4: Durable Provision Workflow With River

**Files:**
- Create: `internal/workflow/service.go`
- Create: `internal/workflow/service_test.go`
- Create: `internal/workflow/provision.go`
- Create: `internal/workflow/provision_test.go`
- Create: `internal/infra/jobs/client.go`
- Create: `internal/infra/jobs/provision.go`
- Create: `internal/infra/jobs/provision_test.go`

**Interfaces:**
- Consumes: repositories, `SandboxProvider`, and `JobEnqueuer` from earlier tasks.
- Produces: `workflow.Service.PublishScenario`, `workflow.Service.PrepareScenario`, `workflow.Provisioner.Handle`, River job kind `provision_sandbox`, and job args `{sandbox_id, generation}`.

- [ ] **Step 1: Write failing application-service tests**

With in-memory fakes, prove `PublishScenario` is idempotent by digest and `PrepareScenario(revisionID, 2)` atomically creates IDs `<revision-id>-001` and `<revision-id>-002`, then enqueues exactly one provision job per sandbox. Reject counts outside `1..1000`.

- [ ] **Step 2: Run service tests and verify failure**

Run: `go test ./internal/workflow -run 'Publish|Prepare' -v`

Expected: FAIL because `workflow.Service` is undefined.

- [ ] **Step 3: Implement the application service**

Keep orchestration in `workflow`, validation in `core`, and external mutation out of the service. Repeated prepare with the same revision/count must return existing sandbox IDs without duplicate jobs.

- [ ] **Step 4: Write failing provision-handler tests**

Cover this persisted step sequence:

```text
Pending -> Provisioning
provider.Provision -> external run stored
provider.ObserveOperation until succeeded
provider.Health must be healthy
Provisioning -> Ready
```

When operation remains active, return a typed retry-after result. Transient provider errors retry. Permanent errors and failed external runs quarantine. Ambiguous errors call `ObserveOperation` using the returned operation reference before any new mutation.

- [ ] **Step 5: Implement the provision handler**

Each invocation performs at most one external mutation or observation and persists progress before returning. Use optimistic updates; on conflict reload state and evaluate whether the intended step already completed. Emit `SandboxReady` or `SandboxQuarantined` in the same transaction as the final state.

- [ ] **Step 6: Write and implement River adapter tests**

Verify job args are unique by `{sandbox_id,generation}`, River retry policy uses bounded exponential backoff, and permanent/quarantined outcomes discard the job. The River worker delegates business decisions to `workflow.Provisioner`; it contains no Sysbox-specific logic.

- [ ] **Step 7: Run workflow tests**

Run: `gofmt -w internal/workflow internal/infra/jobs && go test ./internal/workflow ./internal/infra/jobs -v`

Expected: PASS.

- [ ] **Step 8: Run PostgreSQL-backed workflow integration test**

Create `tests/integration/provision_test.go` with a fake provider and real PostgreSQL/River client. Stop and restart the worker between external-run persistence and observation; assert one provider mutation, eventual `Ready`, and one `SandboxReady` event.

Run:

```bash
CYBERFIELD_TEST_DATABASE_URL=postgres://cyberfield:cyberfield@localhost:5432/cyberfield?sslmode=disable go test ./tests/integration -run Provision -v
```

Expected: PASS.

- [ ] **Step 9: Commit workflow and jobs**

```bash
git add internal/workflow internal/infra/jobs tests/integration
git commit -m "feat(workflow): provision sandboxes durably"
```

## Task 5: HTTP API And OpenAPI Contract

**Files:**
- Create: `internal/api/server.go`
- Create: `internal/api/server_test.go`
- Create: `internal/api/scenario.go`
- Create: `internal/api/sandbox.go`
- Create: `internal/api/api_test.go`
- Create: `api/openapi.yaml`

**Interfaces:**
- Consumes: workflow application service and repository query ports.
- Produces: `api.NewServer(Dependencies) http.Handler` and the public endpoints below.

- [ ] **Step 1: Write failing HTTP tests**

Test:

```text
GET  /v1/health
POST /v1/scenarios/{scenario}/revisions
POST /v1/scenario-revisions/{revision}/prepare
GET  /v1/sandboxes
GET  /v1/sandboxes/{sandbox}
```

Publish accepts JSON `{provider, source, content}`. Prepare accepts `{instances:2}` and returns HTTP 202 with both sandbox IDs. Validation errors use `{code,message,details}` and correct 400/404/409 status. Unknown JSON fields are rejected.

- [ ] **Step 2: Verify HTTP tests fail**

Run: `go test ./internal/api -v`

Expected: FAIL because `api.NewServer` is undefined.

- [ ] **Step 3: Implement the HTTP server**

Use Go 1.26 `http.ServeMux`, `json.Decoder.DisallowUnknownFields`, a 2 MiB body limit, request context propagation, JSON content type, and no direct store/provider access from mutating handlers. List/get handlers use query ports only.

- [ ] **Step 4: Write the OpenAPI 3.1 document**

Define all request/response schemas, asynchronous 202 response, sandbox states, stable error envelope, and examples with two instances. Do not document leases or observations yet.

- [ ] **Step 5: Run HTTP tests and validate YAML syntax**

Run:

```bash
gofmt -w internal/api
go test ./internal/api -v
go run ./scripts/validate-openapi api/openapi.yaml
```

Create `scripts/validate-openapi/main.go` in this task using `gopkg.in/yaml.v3` to parse the file and assert `openapi`, `info`, and `paths` are present. Expected: PASS.

- [ ] **Step 6: Commit API and contract**

```bash
git add internal/api api scripts/validate-openapi go.mod go.sum
git commit -m "feat(api): expose scenario provisioning"
```

## Task 6: Process Composition, CLI, Scenario Fixture, And End-To-End Test

**Files:**
- Create: `internal/infra/config/config.go`
- Create: `internal/infra/config/config_test.go`
- Create: `cmd/cyberfieldd/main.go`
- Create: `cmd/cyberfield/main.go`
- Create: `cmd/cyberfield/root.go`
- Create: `cmd/cyberfield/scenario.go`
- Create: `cmd/cyberfield/sandbox.go`
- Create: `scenarios/campus-easy/scenario.yaml`
- Create: `scenarios/campus-easy/topology.hcl`
- Create: `tests/e2e/first_slice_test.go`
- Create: `Makefile`
- Create: `README.md`

**Interfaces:**
- Consumes: API, workflow, PostgreSQL, River, and Sysbox adapter constructors.
- Produces: runnable `cyberfieldd api|worker|all` and `cyberfield scenario publish|prepare`, `cyberfield sandbox list|inspect` commands.

- [ ] **Step 1: Write failing configuration tests**

Require `CYBERFIELD_DATABASE_URL` and `CYBERFIELD_SYSBOX_URL`; default listen address to `127.0.0.1:9880`, mode to `all`, Sysbox agent ID to empty, HTTP timeout to 30 seconds, and worker concurrency to 4. Reject non-HTTP Sysbox URLs and nonpositive concurrency.

- [ ] **Step 2: Implement configuration and process composition**

`cyberfieldd all` opens PostgreSQL, applies migrations, constructs provider/store/workflow/River/API, starts workers, starts HTTP, and shuts down on SIGINT/SIGTERM. `api` does not start River workers; `worker` does not listen on HTTP. Use structured `slog` and return nonzero on startup failure.

- [ ] **Step 3: Write failing CLI tests**

Use an `httptest.Server` to assert that CLI commands call only CyberField endpoints, print IDs/states deterministically, honor `--api`, and return nonzero with the API error message.

- [ ] **Step 4: Implement the API-backed Cobra CLI**

Commands:

```text
cyberfield scenario publish <directory>
cyberfield scenario prepare <revision-id> --instances 2
cyberfield sandbox list
cyberfield sandbox inspect <sandbox-id>
```

`publish` reads `scenario.yaml` only for name/provider/source and sends topology file contents to the API. The CLI never reads Sysbox credentials.

- [ ] **Step 5: Add the first scenario fixture**

Use a minimal Docker-only Sysbox topology with one isolated IPv4 network and one Alpine service node. The committed HCL uses the exact placeholder `${CYBERFIELD_INSTANCE_CIDR}`. During preparation, render instance ordinal `n` to `10.200.n.0/24` (`001` to `10.200.1.0/24`, `002` to `10.200.2.0/24`) before calling the provider. Reject missing placeholders, unresolved `${CYBERFIELD_...}` tokens, and ordinals outside `1..254`. Store the rendered-content digest with the provider operation so idempotent conflict checks compare the exact instance HCL. Keep egress disabled; ingress and sensors remain outside this milestone.

- [ ] **Step 6: Write the end-to-end first-slice test**

Run a fake Sysbox server, real PostgreSQL/River, and in-process CyberField API. Publish the fixture, prepare two instances, let both jobs finish, then assert:

- two distinct Sysbox topology names;
- two distinct rendered CIDRs;
- exactly one apply per topology;
- both sandboxes eventually `ready`;
- API restart preserves state and does not create more topologies.

- [ ] **Step 7: Run the full verification suite**

Run:

```bash
go test ./...
go vet ./...
go build ./cmd/cyberfield ./cmd/cyberfieldd
CYBERFIELD_TEST_DATABASE_URL=postgres://cyberfield:cyberfield@localhost:5432/cyberfield?sslmode=disable go test ./tests/integration ./tests/e2e -v
```

Expected: all commands succeed.

- [ ] **Step 8: Document local operation**

README must show PostgreSQL startup, environment variables, server startup, scenario publish/prepare, sandbox status inspection, and the explicit milestone limitations. Make targets: `build`, `test`, `test-integration`, `up`, `down`, and `fmt`.

- [ ] **Step 9: Commit the runnable vertical slice**

```bash
git add cmd internal/infra/config scenarios tests/e2e Makefile README.md
git commit -m "feat: deliver scenario provisioning slice"
```

## Task 7: Milestone Review And Release Gate

**Files:**
- Modify: `docs/superpowers/specs/2026-08-13-cyberfield-architecture-design.md`
- Create: `docs/operations/scenario-provisioning.md`

**Interfaces:**
- Consumes: completed vertical slice.
- Produces: verified milestone record and operational recovery guidance.

- [ ] **Step 1: Run the architecture dependency audit**

Run:

```bash
go list -deps ./internal/core | rg 'river|pgx|sysbox|net/http'
```

Expected: no output. Also search that CLI does not import internal store or Sysbox adapter packages.

- [ ] **Step 2: Exercise failure recovery**

In the e2e fixture, terminate the worker after Sysbox accepts apply but before CyberField observes completion. Restart it and prove the same external run is observed, no second topology/apply is created, and the sandbox becomes `Ready`.

- [ ] **Step 3: Document operator recovery**

Document how to inspect CyberField sandbox/provider-operation state, locate the corresponding Sysbox topology/run, retry a transient job, and quarantine an inconsistent sandbox. Do not instruct operators to edit database rows.

- [ ] **Step 4: Update architecture status**

Add an implementation-status appendix marking this milestone complete and Lease/Ingress, Observation/Manifest, and Reset/Reconciliation as subsequent plans. Do not change approved architectural contracts.

- [ ] **Step 5: Final verification and commit**

Run `go test ./...`, `go vet ./...`, `git status --short`, then commit:

```bash
git add docs
git commit -m "docs: record scenario provisioning milestone"
```

Expected: tests pass and worktree is clean.
