# Sysbox Guest Execution Probe Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add a durable, provider-neutral Sysbox guest execution and file-write API, then prove it from CyberField without coupling either product to Ansible or Flag semantics.

**Architecture:** Sysbox owns durable `GuestExecution` resources and dispatches generic commands through its existing Agent command stream to provider `GuestExec`/copy capabilities. CyberField adds only a standalone HTTP probe under `tools/guestexec-probe`; the production `SandboxProvider` and workflow remain unchanged.

**Tech Stack:** Go, Sysbox HTTP API and Agent protocol, Sysbox substrate capabilities, JSON/base64, existing Sysbox API store, Cobra-free diagnostic CLI, Go `httptest`, Docker-gated E2E.

## Global Constraints

- Never add Flag, team, lease, match, judge, CyberField, or Ansible semantics to Sysbox.
- Address nodes only by topology name and logical node name at the public boundary.
- Do not expose or persist container IDs, VM UUIDs, vsock CIDs, host paths, credentials, environment values, command output, or file content in ordinary logs/audit records.
- `SandboxProvider`, `GuestExecutor`, and `Initializer` remain separate capabilities.
- Creation is asynchronous: accepted executions survive HTTP disconnect and are queried by ID.
- Guest non-zero exit is a completed structured result, not a transport failure.
- Initial providers are Docker and existing Firecracker capability paths; libvirt remains capability-gated.
- File upload defaults to a 16 MiB limit; result payload retention defaults to 15 minutes after terminal completion.
- The unrelated untracked Sysbox file `docs/sysbox-three-core-challenges.md` must not be modified or committed.

---

### Task 1: Durable Sysbox Guest Execution Contract

Status: completed (`8e082cd`)

**Files:**
- Modify: `../sysbox/pkg/controlplane/model.go`
- Modify: `../sysbox/pkg/api/api_store_interfaces.go`
- Modify: `../sysbox/pkg/api/api_store.go`
- Modify: `../sysbox/pkg/api/api_store_sqlite.go`
- Create: `../sysbox/pkg/api/guest_execution_store.go`
- Create: `../sysbox/pkg/api/guest_execution_service.go`
- Create: `../sysbox/pkg/api/handler_guest_execution.go`
- Modify: `../sysbox/pkg/api/server.go`
- Test: `../sysbox/pkg/api/guest_execution_service_test.go`
- Test: `../sysbox/pkg/api/guest_execution_handler_test.go`

**Interfaces:**
- Produces: `controlplane.GuestExecution`, `controlplane.GuestExecutionRequest`, terminal status constants, `GuestExecutionService.Create/Get/Cancel/Complete`.
- Consumes: existing scheduler ownership, Agent command publisher, API identity/RBAC helpers, API store patterns.

- [ ] **Step 1: Write failing model and service tests**

Cover required argv, validated environment names, bounded timeout, topology/logical-node identity, `queued -> running -> terminal` transitions, non-zero exit preservation, explicit cancel, and rejection of duplicate terminal completion. Assert serialized public objects contain no provider handle.

- [ ] **Step 2: Run focused tests and verify RED**

Run: `go test ./pkg/api ./pkg/controlplane -run 'GuestExecution' -count=1`

Expected: compilation or assertion failure because guest execution types and service do not exist.

- [ ] **Step 3: Implement minimal model, persistence, and service**

Use these public shapes:

```go
type GuestExecutionRequest struct {
    Argv             []string          `json:"argv"`
    Environment      map[string]string `json:"environment,omitempty"`
    WorkingDirectory string            `json:"working_directory,omitempty"`
    TimeoutSeconds   int               `json:"timeout_seconds,omitempty"`
}

type GuestExecutionResult struct {
    ExitCode int    `json:"exit_code"`
    Stdout   string `json:"stdout,omitempty"` // base64
    Stderr   string `json:"stderr,omitempty"` // base64
    Encoding string `json:"encoding,omitempty"`
    Truncated bool  `json:"truncated,omitempty"`
}

type GuestExecution struct {
    ID, Topology, Node, AgentID, Status, ResultClass, Err string
    Request GuestExecutionRequest `json:"-"`
    Result  GuestExecutionResult  `json:"result,omitempty"`
    CreatedAt, StartedAt, EndedAt, ExpiresAt time.Time
}
```

Persist status/metadata in the existing store. Keep request environment and final output behind internal JSON encoding and exclude them from audit events. Use existing file-store and SQLite conventions rather than adding another database.

- [ ] **Step 4: Write failing HTTP handler tests**

Assert:

```text
POST /v1/topologies/lab/nodes/web/executions -> 202 + queued resource
GET  /v1/executions/{id}                    -> current resource
POST /v1/executions/{id}/cancel             -> accepted cancellation
```

Also assert `400` invalid argv/timeout, `403` RBAC denial, `404` unknown identity, and response/error redaction.

- [ ] **Step 5: Implement handlers and routes**

Register the three routes, use existing bearer authentication and request subject extraction, and add a guest-operation authorization function distinct from console authorization. Creation selects the owning Agent from inventory/topology ownership and publishes `guest_execution` only after persistence succeeds.

- [ ] **Step 6: Run Sysbox API tests and verify GREEN**

Run: `go test ./pkg/api ./pkg/controlplane -count=1`

Expected: PASS.

- [ ] **Step 7: Commit Task 1 in Sysbox**

```bash
git -C ../sysbox add pkg/controlplane pkg/api
git -C ../sysbox commit -m "feat: add durable guest execution API"
```

### Task 2: Agent Guest Execution And File Write

Status: completed (`f135008`, hardened by `e54ce1c`)

**Files:**
- Modify: `../sysbox/pkg/controlplane/model.go`
- Modify: `../sysbox/pkg/agentexec/agent.go`
- Create: `../sysbox/pkg/agentexec/guest_operation.go`
- Modify: `../sysbox/pkg/api/agent_service.go`
- Create: `../sysbox/pkg/api/handler_guest_file.go`
- Modify: `../sysbox/pkg/api/server.go`
- Modify: `../sysbox/pkg/config/service.go`
- Test: `../sysbox/pkg/agentexec/guest_operation_test.go`
- Test: `../sysbox/pkg/api/guest_file_test.go`

**Interfaces:**
- Consumes: Task 1 `GuestExecution`, existing `driver.GuestExec`, provider `Connection.CopyFile`, Agent command stream and signed completion callbacks.
- Produces: `guest_execution` and `guest_file_put` Agent commands, sanitized completion reports, `PUT /v1/topologies/{topology}/nodes/{node}/files`.

- [ ] **Step 1: Write failing Agent execution tests**

Build a fake state with logical node `web` and a registered fake driver. Assert argv/environment/workdir map to `substrate.ExecRequest`, stdout/stderr/exit round-trip, timeout cancels context, missing capability is classified, and command event text never includes environment or output.

- [ ] **Step 2: Run focused tests and verify RED**

Run: `go test ./pkg/agentexec -run 'GuestOperation' -count=1`

Expected: FAIL because Agent guest operations are unsupported.

- [ ] **Step 3: Implement execution dispatch and signed completion**

Resolve `sysbox_node.<logical name>` or `sysbox_router.<logical name>` from local state, reconstruct the provider handle internally, require `driver.GuestExec`, execute without implicit shell, bound stdout/stderr, and report only the structured result to the API. Track execution ID in the runner cancellation map.

- [ ] **Step 4: Write failing file handler and Agent tests**

Assert absolute guest path and octal mode validation, 16 MiB limit, SHA-256 verification, logical-node dispatch, successful binary write, and rejection of traversal/NUL/oversize. Verify logs and errors do not echo content.

- [ ] **Step 5: Implement file staging and provider copy**

The API stores the upload in an access-restricted transient file and publishes a command containing only operation ID, metadata, digest, and an authenticated transient-fetch reference. The Agent downloads to its own `0600` temporary file, calls the provider connection copy capability, applies requested mode via guest exec, reports completion, and deletes the temporary file. No host path crosses the public API.

- [ ] **Step 6: Add local Agent policy controls**

Add explicit `allow_guest_exec` and `allow_guest_files` policy settings. Honor existing workspace and substrate allowlists. Default both to disabled when an Agent policy section is configured, while preserving explicit development-mode behavior documented by Sysbox.

- [ ] **Step 7: Run Sysbox tests and verify GREEN**

Run: `go test ./pkg/agentexec ./pkg/api ./pkg/config ./pkg/provider/docker ./pkg/provider/firecracker -count=1`

Expected: PASS.

- [ ] **Step 8: Commit Task 2 in Sysbox**

```bash
git -C ../sysbox add pkg/controlplane pkg/agentexec pkg/api pkg/config
git -C ../sysbox commit -m "feat: execute guest operations through agents"
```

### Task 3: CyberField Standalone Guest Execution Probe

Status: completed (`036ef18`)

**Files:**
- Create: `tools/guestexec-probe/main.go`
- Create: `tools/guestexec-probe/client.go`
- Create: `tools/guestexec-probe/client_test.go`
- Create: `tools/guestexec-probe/README.md`

**Interfaces:**
- Consumes: Sysbox Task 1/2 public HTTP routes only.
- Produces: diagnostic `exec` and `put` commands with deterministic output and no import from CyberField product packages.

- [ ] **Step 1: Write failing HTTP client tests**

Use `httptest.Server` to assert bearer auth, URL escaping, execution creation/polling, terminal result decoding, cancellation on local context, file content/mode/digest transfer, non-zero exit handling, and sanitized API errors.

- [ ] **Step 2: Run probe tests and verify RED**

Run: `go test ./tools/guestexec-probe -count=1`

Expected: FAIL because the client does not exist.

- [ ] **Step 3: Implement the minimal probe**

Support:

```text
guestexec-probe exec --api URL --token TOKEN --topology NAME --node NAME --timeout 30s -- COMMAND [ARG...]
guestexec-probe put  --api URL --token TOKEN --topology NAME --node NAME --src FILE --dst PATH --mode 0700
```

Print only execution ID, state, exit code, stdout, and stderr. Never print the bearer token, environment, or file content in errors. Poll with bounded exponential delay and honor context cancellation.

- [ ] **Step 4: Run probe and repository tests**

Run: `go test ./tools/guestexec-probe ./... -count=1`

Expected: PASS.

- [ ] **Step 5: Commit Task 3 in CyberField**

```bash
git add tools/guestexec-probe
git commit -m "feat: add Sysbox guest execution probe"
```

### Task 4: Contract, Docker E2E, And Documentation

Status: completed. The Docker E2E is gated and skipped on this host because no
live owning Sysbox Agent was available.

**Files:**
- Modify: `../sysbox/docs/reference/api.md`
- Create: `../sysbox/pkg/api/guest_execution_e2e_test.go`
- Create: `tests/contract/sysbox_guest_execution_test.go`
- Create: `docs/investigations/sysbox-guest-execution.md`
- Modify: `README.md`

**Interfaces:**
- Consumes: completed Sysbox Guest Operation API and CyberField probe.
- Produces: compatibility tests and operator-facing evidence that the contract works without private handles.

- [ ] **Step 1: Write failing CyberField contract tests**

Assert the Sysbox wire schema for queued/running/terminal execution, base64 results, cancel, and file upload. Explicitly reject responses containing `container_id`, `vm_uuid`, `vsock_cid`, `provider_handle`, or host paths.

- [ ] **Step 2: Add Docker-gated Sysbox E2E**

Provision a minimal Docker topology through normal Sysbox APIs, upload a small executable script to logical node `service`, execute it, verify stdout/stderr/exit and file mode, cancel a long-running command, and verify API restart retains terminal metadata until TTL cleanup.

- [ ] **Step 3: Run normal and privileged verification**

Run normal gates:

```bash
go test ./...
go test -race ./...
go vet ./...
go build ./cmd/cyberfield ./cmd/cyberfieldd ./tools/guestexec-probe
git diff --check
```

Run Sysbox gates from `../sysbox`:

```bash
go test ./pkg/api ./pkg/agentexec ./pkg/controlplane ./pkg/config ./pkg/provider/docker ./pkg/provider/firecracker
go test -race ./pkg/api ./pkg/agentexec
go vet ./pkg/api ./pkg/agentexec ./pkg/controlplane
```

Run the Docker E2E only when Docker and a Sysbox Agent are available; otherwise document the exact skipped prerequisite and retain the contract test as the required gate.

- [ ] **Step 4: Document exact capability status**

Sysbox API documentation records authentication, RBAC, async lifecycle, cancellation, output limits/retention, file size/path rules, error classes, and capability constraints. CyberField investigation records Docker/Firecracker/libvirt status and states explicitly that Ansible and Flag initialization remain the next milestone.

- [ ] **Step 5: Commit documentation and E2E separately**

```bash
git -C ../sysbox add pkg/api/guest_execution_e2e_test.go docs/reference/api.md
git -C ../sysbox commit -m "test: verify guest operations end to end"

git add tests/contract docs/investigations README.md docs/superpowers/plans/2026-08-13-sysbox-guest-execution-probe.md
git commit -m "docs: record guest execution probe milestone"
```
