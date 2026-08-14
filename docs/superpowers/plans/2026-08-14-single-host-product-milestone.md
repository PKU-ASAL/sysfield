# Single-Host Product Milestone Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Run CyberField's real single-host infrastructure, retain two Ready Sandbox instances, expose API-first product and Prometheus surfaces, and allocate those Sandboxes through a minimal competition extension.

**Architecture:** Delivery is vertical: prove infrastructure first, then retain the two-Sandbox environment, then add API and metrics, and finally add competition as an outward extension. CyberField core remains unaware of competition, Prometheus labels remain bounded, and all deployment tooling is ownership-aware and non-destructive.

**Tech Stack:** Go 1.26, PostgreSQL 16, River 0.43, Sysbox API/Agent, Docker, ansible-core 2.21.x, Prometheus client_golang, OpenAPI 3, Docker Compose.

## Global Constraints

- Do not implement a frontend in this milestone.
- Do not modify or delete infrastructure whose ownership cannot be proven.
- Real PostgreSQL/River and privileged Sysbox/Ansible tests must execute without skip before completion.
- Retain the two milestone Sandboxes after verification.
- Never expose plaintext, secret references, tokens, digests, Sandbox IDs, Team IDs, or Assignment IDs as metric labels.
- Keep Team, Challenge, and Assignment out of `internal/core` and all initialization/Sysbox packages.
- Use forward-only migration `010`; never edit migrations `001` through `009`.

---

### Task 1: Ownership-Aware Single-Host Runtime

**Files:**
- Create: `scripts/single-host/check.sh`
- Create: `scripts/single-host/start.sh`
- Create: `scripts/single-host/status.sh`
- Create: `scripts/single-host/stop.sh`
- Create: `scripts/single-host/scripts_test.go`
- Modify: `deployments/compose/compose.yaml`
- Modify: `Makefile`
- Create: `docs/operations/single-host.md`

**Interfaces:**
- Produces: `make single-host-check`, `make single-host-up`, `make single-host-status`, and `make single-host-stop`.
- Consumes: existing PostgreSQL Compose service, sibling Sysbox binaries/configuration, CyberField `all` mode, and private runtime directories.

- [ ] **Step 1: Write failing script contract tests**

Test that checks distinguish a listening port from a ready service, reject symlink runtime roots, record PID/container ownership under `data/runtime`, select alternate ports without killing existing listeners, and stop only PIDs/containers whose recorded identity still matches.

- [ ] **Step 2: Run the script tests and observe RED**

Run: `go test ./scripts/single-host -count=1`

Expected: FAIL because the scripts and readiness contract do not exist.

- [ ] **Step 3: Implement non-destructive runtime scripts**

The scripts must use explicit state files shaped as:

```text
data/runtime/cyberfield.env
data/runtime/cyberfieldd.pid
data/runtime/sysbox-api.pid
data/runtime/sysbox-agent.pid
```

Every PID stop verifies `/proc/<pid>/cmdline`; Docker resources require exact Compose project labels. Readiness uses HTTP health and Agent inventory, not fixed sleeps.

- [ ] **Step 4: Extend Compose and Make targets**

Keep PostgreSQL default behavior unchanged. Add stable project naming and optional runtime environment injection without starting Prometheus yet.

- [ ] **Step 5: Verify and commit**

Run:

```bash
go test ./scripts/single-host -count=1
sh -n scripts/single-host/*.sh
git diff --check
```

Commit: `feat: add ownership-aware single-host runtime`

### Task 2: Real PostgreSQL And Sysbox Gates

**Files:**
- Modify: `tests/integration/initialization_test.go`
- Modify: `tests/e2e/initialization_test.go`
- Create: `scripts/single-host/verify.sh`
- Modify: `Makefile`
- Modify: `docs/operations/single-host.md`

**Interfaces:**
- Produces: `make single-host-verify` that rejects any skipped required gate.
- Consumes: `CYBERFIELD_TEST_DATABASE_URL` and the documented privileged E2E variables.

- [ ] **Step 1: Write a failing skip-detection test**

The wrapper must parse `go test -json` events and fail if either required test emits `Action:"skip"`, even when the package exits zero.

- [ ] **Step 2: Run RED**

Run: `go test ./scripts/single-host -run Verify -count=1`

Expected: FAIL because the verifier does not exist.

- [ ] **Step 3: Implement the verifier**

Run exactly these named tests with `-count=1`, preserve their logs, and reject missing PASS events:

```text
TestInitializationRecoversThroughPostgresAndRiverWithoutPlaintextLeaks
TestPrivilegedSandboxInitialization
```

- [ ] **Step 4: Start/reuse owned services and execute both real gates**

Use the ownership-aware scripts. If an external prerequisite is absent, stop and report it; do not change the test to skip less strictly.

- [ ] **Step 5: Verify and commit gate tooling**

Run: `make single-host-verify`

Expected: both named tests execute and PASS without skip.

Commit: `test: require real single-host initialization gates`

### Task 3: Retained Two-Sandbox Campus Environment

**Files:**
- Modify: `scenarios/campus-easy/topology.hcl`
- Modify: `scenarios/campus-easy/initialize/manifest.yaml`
- Modify: `scenarios/campus-easy/initialize/playbook.yaml`
- Create: `scripts/single-host/milestone.sh`
- Create: `scripts/single-host/milestone_test.go`
- Modify: `docs/operations/single-host.md`

**Interfaces:**
- Produces: one immutable campus Revision and exactly two retained Sandbox IDs in `data/runtime/milestone.json`.
- Consumes: CyberField API, Sysbox Docker provider, Scenario Bundle CLI, and initialization projection.

- [ ] **Step 1: Write failing fixture and milestone tests**

Assert the Bundle contains multiple logical nodes with real HTTP/DNS-style services, an idempotent no-log Playbook, one canary, and digest verification. Assert the script waits for two distinct `ready` Sandboxes and refuses to overwrite a state file belonging to another Revision.

- [ ] **Step 2: Run RED**

Run: `go test ./scripts/single-host ./tests/contract -run Milestone -count=1`

- [ ] **Step 3: Implement the campus fixture and orchestration script**

`milestone.json` contains only Revision ID, Sandbox IDs, topology identities, digests, API URL, and creation time. It must not contain secret references or plaintext.

- [ ] **Step 4: Execute the real two-Sandbox milestone**

Publish once, prepare two instances, wait with a bounded deadline, prove topology and digest inequality, scan API/logs, and leave both Sandboxes running.

- [ ] **Step 5: Verify and commit**

Run: `make single-host-milestone`

Expected: two retained Ready Sandboxes and a redacted `milestone.json`.

Commit: `feat: retain two initialized campus sandboxes`

### Task 4: Product API And Event Timeline

**Files:**
- Modify: `internal/core/ports.go`
- Modify: `internal/infra/postgres/sandbox.go`
- Modify: `internal/infra/postgres/store_test.go`
- Modify: `internal/api/server.go`
- Modify: `internal/api/sandbox.go`
- Modify: `internal/api/server_test.go`
- Modify: `api/openapi.yaml`
- Modify: `internal/api/openapi_test.go`

**Interfaces:**
- Produces: bounded Sandbox pagination and `GET /v1/sandboxes/{sandbox}/events`.
- Consumes: immutable `domain_events` ordered by `(occurred_at,id)`.

- [ ] **Step 1: Write failing repository and API tests**

Define `ListSandboxEvents(ctx, sandboxID, after, limit)` with limit `1..100`. API cursors are opaque base64url `(occurred_at,id)` values. Unknown Sandbox returns 404; malformed cursors return the stable `invalid_request` envelope.

- [ ] **Step 2: Run RED**

Run: `go test ./internal/infra/postgres ./internal/api ./scripts/validate-openapi -count=1`

- [ ] **Step 3: Implement repository, handlers, and OpenAPI**

Responses expose event type, occurred time, generation, attempt, and sanitized reason class. Provider handles, job payloads, secret references, and plaintext are excluded.

- [ ] **Step 4: Add compatibility and leak tests**

Existing list responses remain valid. Scan JSON for known plaintext and `secret_ref` keys.

- [ ] **Step 5: Verify and commit**

Run: `go test ./internal/infra/postgres ./internal/api ./scripts/validate-openapi -count=1`

Commit: `feat: expose sandbox event timelines`

### Task 5: Prometheus Metrics And Alerts

**Files:**
- Modify: `go.mod`
- Modify: `go.sum`
- Create: `internal/observability/metrics.go`
- Create: `internal/observability/metrics_test.go`
- Create: `internal/infra/postgres/metrics.go`
- Create: `internal/infra/postgres/metrics_test.go`
- Modify: `internal/api/server.go`
- Modify: `cmd/cyberfieldd/main.go`
- Modify: `api/openapi.yaml`
- Modify: `deployments/compose/compose.yaml`
- Create: `deployments/prometheus/prometheus.yml`
- Create: `deployments/prometheus/alerts.yml`
- Create: `docs/operations/metrics.md`

**Interfaces:**
- Produces: `GET /metrics`, bounded HTTP instrumentation, database collectors, optional Compose profile `observability`.
- Consumes: Sandbox, Initialization, and `river_job` aggregate queries.

- [ ] **Step 1: Write failing registry and collector tests**

Use a private Prometheus registry. Assert exact metric names, bounded label sets, histogram observations, database error behavior, and absence of a supplied Sandbox ID, Team ID, digest, token, secret reference, and plaintext in exposition.

- [ ] **Step 2: Run RED**

Run: `go test ./internal/observability ./internal/infra/postgres ./internal/api -run Metrics -count=1`

- [ ] **Step 3: Add `client_golang` and implement metrics**

HTTP labels use route patterns from `Request.Pattern`. Failure classes pass through an allowlist. Database collectors perform aggregate queries only and never enumerate identifiers into labels.

- [ ] **Step 4: Add optional Prometheus deployment and alerts**

Prometheus runs only with `--profile observability`. Alerts cover scrape failure, quarantined Sandboxes, initialization failure rate, River oldest queued age, and terminal snooze age.

- [ ] **Step 5: Verify a real scrape and commit**

Run:

```bash
go test ./internal/observability ./internal/infra/postgres ./internal/api -count=1
docker compose -f deployments/compose/compose.yaml --profile observability config
curl -sf http://127.0.0.1:9880/metrics
```

Commit: `feat: expose bounded Prometheus metrics`

### Task 6: Competition Extension

**Files:**
- Create: `extensions/competition/model.go`
- Create: `extensions/competition/model_test.go`
- Create: `extensions/competition/service.go`
- Create: `extensions/competition/service_test.go`
- Create: `extensions/competition/postgres.go`
- Create: `extensions/competition/postgres_test.go`
- Create: `extensions/competition/http.go`
- Create: `extensions/competition/http_test.go`
- Create: `migrations/010_competition.sql`
- Modify: `migrations/embed.go`
- Modify: `internal/infra/postgres/store.go`
- Modify: `internal/api/server.go`
- Modify: `cmd/cyberfieldd/main.go`
- Modify: `api/openapi.yaml`
- Create: `docs/operations/competition-extension.md`

**Interfaces:**
- Produces: Team, Challenge, and Assignment persistence and `/v1/extensions/competition/*` APIs.
- Consumes: an extension-local `SandboxAllocator` implemented by the existing application service; competition packages never import `internal/core` or Sysbox adapters.

- [ ] **Step 1: Write failing model and boundary tests**

Validate IDs/names/external refs, Challenge Revision identity, Assignment states, immutable Sandbox ID, and unique `(team_id,challenge_id)`. Add an import-boundary test that rejects `internal/core`, initialization, secret, ansible, and sysbox imports under `extensions/competition`.

- [ ] **Step 2: Run RED**

Run: `go test ./extensions/competition -count=1`

- [ ] **Step 3: Implement migration, repository, and allocator service**

Creation order is Team, Challenge, then Assignment. Assignment calls `Allocate(ctx, revisionID, 1)` and persists exactly one returned Sandbox ID. Retry returns the existing Assignment; it never silently replaces the Sandbox.

- [ ] **Step 4: Implement APIs and OpenAPI**

Provide create/list Team, create/list Challenge, create/list/get Assignment. Assignment responses project `pending|provisioning|ready|failed` from Sandbox state without exposing generated values.

- [ ] **Step 5: Add real two-Team allocation acceptance test**

Against the retained milestone Revision, create two Teams, one Challenge, and two Assignments. Assert distinct Sandbox IDs and eventual Ready state.

- [ ] **Step 6: Verify and commit**

Run: `go test ./extensions/competition ./internal/api ./internal/infra/postgres ./scripts/validate-openapi -count=1`

Commit: `feat: add competition sandbox assignments`

### Task 7: Final Live Acceptance And Handoff

**Files:**
- Create: `tests/e2e/single_host_milestone_test.go`
- Modify: `README.md`
- Modify: `docs/operations/single-host.md`
- Modify: `docs/operations/metrics.md`
- Modify: `docs/operations/competition-extension.md`

**Interfaces:**
- Produces: retained live environment and operator handoff.
- Consumes: all previous tasks.

- [ ] **Step 1: Write the final opt-in acceptance test**

Require the real service URLs and milestone state file. Assert PostgreSQL/River gates were recorded as PASS, two Sandboxes are Ready, `/metrics` is scrapeable and redacted, and two Assignments map to distinct retained Sandboxes.

- [ ] **Step 2: Run the complete automated gate**

```bash
go test ./...
go test -race ./...
go vet ./...
go build ./cmd/cyberfield ./cmd/cyberfieldd ./tools/guestexec-probe
python -m pytest packages/ansible-connection/tests -q
git diff --check
```

- [ ] **Step 3: Run all real gates without skips**

Run `make single-host-verify`, `make single-host-milestone`, the real competition acceptance, and a Prometheus scrape. Any unavailable prerequisite blocks completion and is reported exactly.

- [ ] **Step 4: Record the retained environment**

Document API and Prometheus URLs, Revision ID, Sandbox IDs, Team/Challenge/Assignment IDs, data/log paths, current process/container state, and safe stop commands. Do not record tokens, plaintext, or secret references.

- [ ] **Step 5: Final review and commit**

Request independent specification and security review, fix all Critical/Important findings, rerun every gate, and commit:

```text
docs: record single-host product milestone
```
