# Sandbox Initialization Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Publish immutable Scenario Bundles and initialize each Sandbox Generation through Ansible and the public Sysbox guest-operation API, with encrypted reusable GeneratedValues and digest verification before `Ready`.

**Architecture:** Existing topology lifecycle remains behind `SandboxProvider`. A separate durable initialization workflow opens a verified Bundle, creates or reuses GeneratedValues through an encrypted SecretStore, runs a replaceable AnsibleExecutor with the platform Connection Plugin, then verifies declared command digests. Existing topology-only revisions remain valid and perform a no-op initialization transition.

**Tech Stack:** Go 1.24, PostgreSQL, River, AES-256-GCM, canonical tar+gzip, YAML/JSON Schema, `ansible-playbook`, Python Ansible Connection Plugin, Sysbox Guest Operation HTTP API.

## Global Constraints

- CyberField owns value lifecycle and orchestration; Ansible owns all guest mutation; Sysbox owns generic guest transport.
- Do not add Flag, Team, Challenge, Judge, Score, Lease, or competition semantics to core.
- Keep one root Go module; independently consumable Python/schema assets live under `packages/`.
- Do not add initialization methods to `SandboxProvider`.
- Never persist GeneratedValue plaintext in PostgreSQL, River payloads, events, provider operations, API responses, or retained logs.
- One `(sandbox_id, generation, definition_key)` maps to exactly one GeneratedValueInstance; retries reuse it.
- `purpose: canary` requires at least 24 random bytes and command-digest verification.
- Existing topology-only revisions remain provisionable through a no-op initialization path.
- Privileged E2E must skip with an exact prerequisite when `ansible-playbook`, Docker, or an owning Sysbox Agent is unavailable.

---

### Task 1: Scenario Schema And Canonical Bundle

**Files:**
- Create: `packages/scenario-schema/schema.json`
- Create: `packages/scenario-schema/README.md`
- Create: `internal/infra/artifact/bundle.go`
- Create: `internal/infra/artifact/bundle_test.go`
- Create: `internal/infra/artifact/store.go`
- Create: `internal/infra/artifact/store_test.go`
- Modify: `internal/core/scenario.go`
- Modify: `internal/core/scenario_test.go`
- Modify: `internal/infra/postgres/scenario.go`
- Create: `migrations/006_scenario_bundles.sql`
- Modify: `migrations/embed.go`
- Modify: `internal/infra/postgres/store.go`

**Interfaces:**
- Produces: `core.BundleDescriptor{Digest, Ref, Size, ManifestVersion}`, `artifact.BuildBundle`, `artifact.ExtractBundle`, and `artifact.Store.Put/Open`.
- Consumes: a Scenario directory and existing immutable `ScenarioRevision` persistence.

- [ ] **Step 1: Write failing canonicalization and safety tests**

Test identical digest despite mtimes and traversal order; changed file changes digest; reject symlink, hardlink, absolute/parent paths, FIFO/device/socket, excessive count, per-file size, total size, duplicate normalized path, and decompression overflow.

- [ ] **Step 2: Run RED**

Run: `go test ./internal/infra/artifact ./internal/core -count=1`

Expected: FAIL because Bundle types and artifact package do not exist.

- [ ] **Step 3: Implement canonical tar.gz and local content store**

Use sorted slash-separated paths, zero timestamp/uid/gid, regular modes `0644` or `0755`, SHA-256 content addressing, `0700` store directories, `0600` archives, temporary file + fsync + atomic rename. Revalidate every archive entry during extraction.

- [ ] **Step 4: Write failing revision persistence and migration tests**

Prove Bundle metadata round-trips while legacy content-only revisions still load. Require migration checksum and schema compatibility.

- [ ] **Step 5: Extend ScenarioRevision without removing legacy content**

Add optional BundleDescriptor and manifest version. Migration 006 adds nullable bundle columns. Legacy `NewScenarioRevision` remains unchanged; a new constructor accepts a validated Bundle and topology content extracted from it.

- [ ] **Step 6: Run GREEN and commit**

Run: `go test ./internal/infra/artifact ./internal/core ./internal/infra/postgres -count=1`

Commit: `feat: add immutable scenario bundles`

### Task 2: Manifest Validation And Bundle Publication

**Files:**
- Create: `internal/core/initialization.go`
- Create: `internal/core/initialization_test.go`
- Create: `internal/workflow/manifest.go`
- Create: `internal/workflow/manifest_test.go`
- Modify: `internal/workflow/service.go`
- Modify: `internal/workflow/service_test.go`
- Modify: `internal/api/scenario.go`
- Modify: `internal/api/server_test.go`
- Modify: `cmd/cyberfield/scenario.go`
- Modify: `cmd/cyberfield/root_test.go`
- Modify: `api/openapi.yaml`
- Modify: `scenarios/campus-easy/scenario.yaml`
- Create: `scenarios/campus-easy/initialize/manifest.yaml`
- Create: `scenarios/campus-easy/initialize/playbook.yaml`

**Interfaces:**
- Consumes: Task 1 bundle builder/store.
- Produces: `InitializationManifest`, `GeneratedValueDefinition`, `VerificationDefinition`, and Bundle-aware publish API.

- [ ] **Step 1: Write failing manifest tests**

Cover version 1, ansible adapter, relative playbook, timeout, unique safe keys, purpose enum, random-token byte minimum, format containing exactly one `%s`, unique `expose_as`, required canary verification, command argv, and referenced logical node. Reject YAML unknown fields.

- [ ] **Step 2: Write failing Playbook safeguard tests**

Parse YAML structurally. Any task whose value tree contains `cyberfield_values` must have boolean `no_log: true`; reject Scenario-provided connection plugin paths and references escaping the Bundle.

- [ ] **Step 3: Run RED, implement schema/parser, and run GREEN**

Run: `go test ./internal/core ./internal/workflow -run 'Manifest|PublishBundle' -count=1`

Expected RED then PASS after strict implementation.

- [ ] **Step 4: Convert publish API and CLI to Bundle upload**

CLI canonicalizes the directory and sends archive bytes plus metadata. API validates/stores the Bundle, extracts topology content for the existing Sysbox Provider path, and returns immutable revision metadata. Retain the legacy content request only for existing tests/internal compatibility; new CLI always publishes a Bundle.

- [ ] **Step 5: Add a minimal initialized campus scenario**

Playbook uses `ansible.builtin.copy`, references `cyberfield_values.web_proof`, and sets `no_log: true`. Manifest verifies a digest command that emits only 64 hex characters.

- [ ] **Step 6: Verify and commit**

Run: `go test ./internal/workflow ./internal/api ./cmd/cyberfield ./scripts/validate-openapi -count=1`

Commit: `feat: publish initialized scenario bundles`

### Task 3: Encrypted SecretStore And GeneratedValue Persistence

**Files:**
- Create: `internal/infra/secret/store.go`
- Create: `internal/infra/secret/store_test.go`
- Create: `internal/workflow/value.go`
- Create: `internal/workflow/value_test.go`
- Modify: `internal/core/initialization.go`
- Modify: `internal/core/ports.go`
- Create: `internal/infra/postgres/initialization.go`
- Create: `migrations/007_initializations.sql`
- Modify: `migrations/embed.go`
- Modify: `internal/infra/postgres/store.go`
- Modify: `internal/infra/postgres/store_test.go`
- Modify: `internal/infra/config/config.go`
- Modify: `internal/infra/config/config_test.go`

**Interfaces:**
- Produces: `SecretStore.Put/Get/Delete`, `GeneratedValueService.Ensure/Retire`, and persistence for Initialization/GeneratedValueInstance.
- Consumes: base64 32-byte master key, sandbox ID, generation, definition key, and Task 2 definitions.

- [ ] **Step 1: Write failing SecretStore tests**

Prove AES-GCM round-trip, fresh nonce, AAD swap rejection, wrong key, tamper detection, `0700/0600`, atomic replacement, delete idempotency, invalid reference rejection, and absence of plaintext on disk.

- [ ] **Step 2: Run RED, implement local encrypted store, run GREEN**

Run: `go test ./internal/infra/secret -count=1`

- [ ] **Step 3: Write failing GeneratedValue transaction tests**

Prove crypto-random generation, formatting, SHA-256, unique tuple, retry reuse, concurrent ensure returns one instance, secret compensation on DB failure, no plaintext persistence, retirement deletion, and canary constraints.

- [ ] **Step 4: Implement domain, migration, repositories, and service**

Migration 007 creates `initializations` and `generated_value_instances`, with unique `(sandbox_id,generation,definition_key)`, optimistic version, purpose/state checks, secret ref, digest, and timestamps. River payloads contain only Sandbox ID and Generation.

- [ ] **Step 5: Add fail-fast configuration**

Initialization-enabled Worker requires artifact/secret directories and standard padded base64 master key decoding to 32 bytes. API-only mode does not need secret access.

- [ ] **Step 6: Verify and commit**

Run: `go test ./internal/infra/secret ./internal/workflow ./internal/infra/postgres ./internal/infra/config -count=1`

Commit: `feat: protect generated initialization values`

### Task 4: Sysbox GuestExecutor And Ansible Connection Plugin

**Files:**
- Create: `internal/adapter/sysbox/guestexec.go`
- Create: `internal/adapter/sysbox/guestexec_test.go`
- Create: `packages/ansible-connection/pyproject.toml`
- Create: `packages/ansible-connection/src/cyberfield_ansible/plugins/connection/cyberfield_sysbox.py`
- Create: `packages/ansible-connection/tests/test_connection.py`
- Create: `packages/ansible-connection/README.md`

**Interfaces:**
- Produces: formal Go `GuestExecutor` adapter for verification and Python Connection Plugin for Ansible.
- Consumes: public Sysbox execution/file APIs established by the previous milestone.

- [ ] **Step 1: Write failing Go adapter tests**

Cover bearer auth, escaped topology/node, create/poll, terminal classifications, base64 output, cancellation, bounded polling, put digest/mode, response redaction, and context timeout.

- [ ] **Step 2: Implement and verify Go GuestExecutor**

Run: `go test ./internal/adapter/sysbox -run Guest -count=1`

- [ ] **Step 3: Write failing Python plugin tests with a fake Sysbox server**

Exercise `exec_command`, `put_file`, cancellation, binary upload, non-zero exit, timeout, token redaction, and unsupported fetch. Tests must import the actual plugin class using Ansible's plugin API.

- [ ] **Step 4: Implement minimal Connection Plugin**

Use Python standard HTTP facilities unless Ansible already guarantees a client dependency. The plugin obtains URL/topology/node from inventory and token only from environment. It does not accept a Scenario plugin path or provider handle.

- [ ] **Step 5: Verify and commit**

Run:

```bash
go test ./internal/adapter/sysbox -count=1
python -m pytest packages/ansible-connection/tests -q
```

Commit: `feat: add Sysbox Ansible connection plugin`

### Task 5: Host AnsibleExecutor And Digest Verifier

**Files:**
- Create: `internal/adapter/ansible/executor.go`
- Create: `internal/adapter/ansible/executor_test.go`
- Create: `internal/workflow/verify.go`
- Create: `internal/workflow/verify_test.go`
- Modify: `internal/core/ports.go`
- Modify: `internal/infra/config/config.go`
- Modify: `internal/infra/config/config_test.go`

**Interfaces:**
- Produces: `AnsibleExecutor.Run`, runtime inventory/config/vars generation, sanitized result, and `ValueVerifier.VerifyEnvironment`.
- Consumes: extracted Bundle, topology/logical nodes, GeneratedValue plaintext loaded for one run, platform plugin path, and Task 4 GuestExecutor.

- [ ] **Step 1: Write failing executor boundary tests**

Use a fake `ansible-playbook` executable. Assert startup version check, exact argv/env, no user config, inventory coordinates, `0600` vars, plugin path, timeout/cancel, bounded output, redaction of every known plaintext, and cleanup on all exits.

- [ ] **Step 2: Implement HostAnsibleExecutor minimally**

Use `exec.CommandContext`, an execution-owned `0700` directory, deterministic inventory, generated ansible.cfg, and JSON vars. Never pass values on argv. Replace known values in captured diagnostics before persistence.

- [ ] **Step 3: Write failing verifier tests**

Accept exactly one whitespace-trimmed 64-hex digest with exit zero; constant-time compare after decode. Reject extra output, malformed digest, mismatch, non-zero, timeout, cancelled, and transport error.

- [ ] **Step 4: Implement verifier and configuration validation**

Require supported `ansible-core` version, plugin path owned by the deployment, timeout/output ceilings, and stale temp directory prefix cleanup.

- [ ] **Step 5: Verify and commit**

Run: `go test ./internal/adapter/ansible ./internal/workflow ./internal/infra/config -count=1`

Commit: `feat: execute and verify sandbox initialization`

### Task 6: Durable Initialization Workflow And State Machine

**Files:**
- Modify: `internal/core/sandbox.go`
- Modify: `internal/core/sandbox_test.go`
- Modify: `internal/core/events.go`
- Create: `internal/workflow/initialize.go`
- Create: `internal/workflow/initialize_test.go`
- Modify: `internal/workflow/provision.go`
- Modify: `internal/workflow/provision_test.go`
- Create: `internal/infra/jobs/initialize.go`
- Create: `internal/infra/jobs/initialize_test.go`
- Modify: `internal/infra/jobs/client.go`
- Modify: `cmd/cyberfieldd/main.go`
- Modify: `internal/api/sandbox.go`
- Modify: `api/openapi.yaml`

**Interfaces:**
- Consumes: Tasks 1-5 stores/services/adapters.
- Produces: `Provisioning -> Initializing -> Verifying -> Ready`, durable initialize/verify jobs, recovery, and Sandbox initialization projection.

- [ ] **Step 1: Write failing state-machine tests**

Allow only healthy Provisioning to Initializing, successful Initializing to Verifying, successful Verifying to Ready, and any active stage to Quarantined. Keep legacy constructors/snapshots compatible and require Generation match.

- [ ] **Step 2: Change provisioning handoff**

Provisioner no longer marks Bundle-backed Sandbox Ready after health. It persists Initializing plus job intent. Legacy topology-only Revision takes the same state path through a no-op initialization job, preserving one lifecycle.

- [ ] **Step 3: Write failing recovery workflow tests**

Cover Bundle corruption permanent quarantine; SecretStore retry; first Ansible failure then same secret reuse; Worker restart at Initializing/Verifying; stale Generation discard; verification mismatch reinitialize; bounded attempts; final quarantine; and transactionally Ready + verified values.

- [ ] **Step 4: Implement River workers and composition**

Use distinct initialize and verify job kinds keyed by Sandbox Generation. Persist intent before dispatch. Classify errors without secret text. API mode never opens SecretStore; Worker/all modes construct initialization dependencies.

- [ ] **Step 5: Add API projection and OpenAPI tests**

Expose state, generation, attempt, bundle digest, last error class, and GeneratedValue metadata without plaintext/secret refs for non-admin responses.

- [ ] **Step 6: Verify and commit**

Run: `go test ./internal/core ./internal/workflow ./internal/infra/jobs ./internal/api ./cmd/cyberfieldd ./scripts/validate-openapi -count=1`

Commit: `feat: initialize sandboxes before ready`

### Task 7: Integration, E2E, Operations, And Milestone Closure

**Files:**
- Create: `tests/integration/initialization_test.go`
- Create: `tests/e2e/initialization_test.go`
- Modify: `tests/e2e/first_slice_test.go`
- Modify: `docs/operations/scenario-provisioning.md`
- Create: `docs/operations/sandbox-initialization.md`
- Modify: `README.md`
- Modify: `Makefile`

**Interfaces:**
- Consumes: complete initialization slice.
- Produces: recovery evidence, privileged real path, leak scan, and operator instructions.

- [ ] **Step 1: Write PostgreSQL/River integration test**

Publish Bundle, provision through fake Sysbox, fail Ansible once, restart Worker, assert identical secret ref/digest, verify, Ready, and no plaintext in database rows/events/job intents/API/logs.

- [ ] **Step 2: Add opt-in privileged E2E**

Require `ansible-playbook`, Docker, live Sysbox API, online owning Agent, and configured token/topology prerequisites. Run the real Connection Plugin and Playbook, verify digest-only output and Ready. Skip with exact missing prerequisite.

- [ ] **Step 3: Run complete verification**

```bash
go test ./...
go test -race ./...
go vet ./...
go build ./cmd/cyberfield ./cmd/cyberfieldd ./tools/guestexec-probe
python -m pytest packages/ansible-connection/tests -q
git diff --check
```

Run privileged E2E only when prerequisites are satisfied; otherwise record the exact skip.

- [ ] **Step 4: Document operation and limitations**

Document artifact/secret directories, master key generation, Ansible version, Bundle authoring, `no_log`, recovery, secret rotation, cleanup, E2E variables, and explicit absence of Lease/Judge/competition APIs.

- [ ] **Step 5: Commit milestone closure**

Commit: `docs: record sandbox initialization milestone`

