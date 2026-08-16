# Network Leases and Revision Resolve Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Guarantee collision-free Sandbox CIDRs across Revisions and make milestone Revision comparison non-mutating.

**Architecture:** PostgreSQL allocates and persists one `/24` lease per Sandbox generation in the same transaction as Sandbox and job-intent creation. Provisioning loads that lease and passes its CIDR to a pure renderer. Bundle validation is factored into a read-only resolver shared by resolve and publish, then exposed through API and CLI.

**Tech Stack:** Go, PostgreSQL/pgx, Cobra, net/netip, shell, testify.

## Global Constraints

- Initial address space is `10.0.0.0/8`, divided into `/24` subnets.
- A released subnet cools down for ten minutes by default before reuse.
- Quarantined or failed Sandboxes retain their leases; only explicit destruction may release one.
- Existing live Sandbox CIDRs are registered without changing their networks.
- Resolve validates and computes identity but performs no persistent write.
- Existing real single-host gates remain required.

---

### Task 1: Network lease model and migration

**Files:**
- Create: `internal/core/network.go`
- Modify: `internal/core/ports.go`
- Create: `migrations/010_network_leases.sql`
- Modify: `migrations/embed.go`
- Modify: `internal/infra/postgres/store.go`
- Test: `internal/core/network_test.go`
- Test: `internal/infra/postgres/store_test.go`

**Interfaces:**
- Produces: `core.NetworkLease`, `core.NetworkLeaseState`, `core.ErrNetworkCapacity`, and `NetworkLeaseRepository.GetNetworkLease(context.Context, string, int64)` / `ReleaseNetworkLease(context.Context, string, int64, time.Time, time.Duration)`.
- Produces table uniqueness on `(provider, address_space, subnet_cidr)` and identity on `(sandbox_id, generation)`.

- [x] **Step 1: Write failing model tests** for valid active/cooling leases, invalid CIDRs and invalid lifecycle timestamps.
- [x] **Step 2: Run `go test ./internal/core -run NetworkLease -count=1`** and verify failure because the model is absent.
- [x] **Step 3: Implement the immutable model** using `net/netip.Prefix`; snapshots contain `SandboxID`, `Generation`, `Provider`, `AddressSpace`, `SubnetCIDR`, `State`, `CreatedAt`, and optional `ReleasedAt`/`ReusableAt`.
- [x] **Step 4: Add migration 010** with foreign key `(sandbox_id) REFERENCES sandboxes(id) ON DELETE RESTRICT`, checks for valid state/timestamps, and both unique constraints; embed it and register its SHA-256 checksum.
- [x] **Step 5: Add PostgreSQL round-trip tests** that insert an active lease, reject a duplicate CIDR and transition it to cooling with an exact reusable time.
- [x] **Step 6: Implement `GetNetworkLease` and `ReleaseNetworkLease`** in a focused `internal/infra/postgres/network.go`; release must be idempotent for the same generation and never make a lease immediately reusable.
- [x] **Step 7: Run `go test ./internal/core ./internal/infra/postgres -count=1`** and verify all tests pass.
- [x] **Step 8: Commit** with `feat: add persistent network lease model`.

### Task 2: Atomic address allocation and legacy registration

**Files:**
- Create: `internal/infra/postgres/network_allocator.go`
- Modify: `internal/infra/postgres/sandbox.go`
- Modify: `internal/infra/postgres/store.go`
- Modify: `internal/infra/config/config.go`
- Modify: `cmd/cyberfieldd/main.go`
- Test: `internal/infra/config/config_test.go`
- Test: `internal/infra/postgres/store_test.go`

**Interfaces:**
- Consumes: migration and lease model from Task 1.
- Produces: `postgres.NetworkConfig{AddressSpace netip.Prefix, SubnetBits int, Cooldown time.Duration}` and `postgres.WithNetworkConfig` option; defaults are `10.0.0.0/8`, `/24`, ten minutes.
- Produces: `PrepareSandboxes` atomically inserts leases, Sandboxes, events and job intents.

- [x] **Step 1: Write failing integration tests** proving two concurrent prepares across different Revisions receive distinct CIDRs, retry returns the original CIDR, cooling leases are skipped, expired cooling leases are reusable, and an exhausted test pool returns `core.ErrNetworkCapacity` without partial Sandbox rows.
- [x] **Step 2: Run `go test ./internal/infra/postgres -run 'Network|Prepare' -count=1`** and verify the new assertions fail.
- [x] **Step 3: Implement allocation inside the existing preparation transaction** by taking a PostgreSQL transaction advisory lock scoped to provider/address space, selecting existing or expired slots, and relying on the unique index as the final concurrency fence.
- [x] **Step 4: Add configuration** for `CYBERFIELD_NETWORK_ADDRESS_SPACE`, `CYBERFIELD_NETWORK_SUBNET_BITS`, and `CYBERFIELD_NETWORK_LEASE_COOLDOWN`, validating that the subnet prefix is more specific than the pool and cooldown is positive.
- [x] **Step 5: Implement startup legacy registration** after migration: enumerate Sandboxes missing leases, calculate their old hash-derived CIDR exactly once, insert it as active, and fail startup on collision. Never alter a live topology or substitute another CIDR.
- [x] **Step 6: Extend reset fixtures** so `ResetForTest` truncates `network_leases` and add a regression test that existing Ready Sandboxes keep their registered old CIDR.
- [x] **Step 7: Run `go test ./internal/infra/config ./internal/infra/postgres ./cmd/cyberfieldd -count=1`** and verify all tests pass.
- [x] **Step 8: Commit** with `feat: allocate sandbox networks transactionally`.

### Task 3: Lease-driven topology rendering

**Files:**
- Modify: `internal/workflow/render.go`
- Modify: `internal/workflow/render_test.go`
- Modify: `internal/workflow/provision.go`
- Modify: `internal/workflow/provision_test.go`
- Modify: `cmd/cyberfieldd/main.go`

**Interfaces:**
- Consumes: `NetworkLeaseRepository.GetNetworkLease` from Task 1.
- Produces: `RenderInstanceRevision(revision core.ScenarioRevision, subnet netip.Prefix)`; no Sandbox-ID hashing remains in the renderer.
- Produces: `NewProvisioner(revisions, store, leases, provider)`.

- [x] **Step 1: Replace renderer tests** with cases that inject `10.23.41.0/24` and assert CIDR, default host `.10/24`, numbered hosts, invalid prefix sizes and unresolved placeholders.
- [x] **Step 2: Add a failing provision test** asserting the provisioner fetches the generation-scoped lease and passes its exact CIDR to the provider revision.
- [x] **Step 3: Run `go test ./internal/workflow -run 'Render|Provision' -count=1`** and verify signature/behavior failures.
- [x] **Step 4: Remove hash and ordinal address derivation**, validate the leased prefix is IPv4 `/24`, and retain placeholder validation.
- [x] **Step 5: Load the lease immediately before first provider provision**; missing or mismatched leases quarantine the Sandbox rather than calculating a fallback address.
- [x] **Step 6: Update daemon wiring and workflow test stores** to provide the lease repository.
- [x] **Step 7: Run `go test ./internal/workflow ./cmd/cyberfieldd -count=1`** and verify all tests pass.
- [x] **Step 8: Commit** with `feat: render topologies from network leases`.

### Task 4: Read-only bundle resolution

**Files:**
- Modify: `internal/workflow/service.go`
- Create: `internal/workflow/topology_network.go`
- Test: `internal/workflow/topology_network_test.go`
- Modify: `internal/workflow/service_test.go`
- Modify: `internal/api/server.go`
- Modify: `internal/api/scenario.go`
- Modify: `internal/api/server_test.go`
- Modify: `api/openapi.yaml`
- Test: `internal/api/openapi_test.go`

**Interfaces:**
- Produces: `core.ScenarioResolution{Revision core.ScenarioRevision, Exists bool}`.
- Produces: `ResolveRawScenarioBundle(context.Context, string, []byte) (core.ScenarioResolution, error)`.
- Produces: `PUT /v1/scenarios/{scenario}/revisions/bundle/resolve`, returning identity, descriptor and `exists` with HTTP 200.
- Produces: shared HCL network preflight rejecting static/dynamic/preserved CIDR overlap in both resolve and publish.

- [x] **Step 1: Write failing topology and workflow tests** asserting static HCL CIDRs are parsed, overlaps with each other/the allocation pool/reserved CIDRs are rejected, unsupported expressions fail closed, and resolve returns the same prospective ID/digests as publish without writes.
- [x] **Step 2: Run `go test ./internal/workflow -run Resolve -count=1`** and verify failure.
- [x] **Step 3: Factor bundle parsing/validation into a pure helper** that returns manifest, descriptor, topology content and prospective Revision; publish then stores the artifact/revision, while resolve only queries `FindRevisionByDigest`.
- [x] **Step 4: Write failing API/OpenAPI tests** for the resolve route, response schema and 128 MiB request limit.
- [x] **Step 5: Implement the route and OpenAPI contract**, mapping malformed bundles to `invalid_request` and repository failures through existing error handling.
- [x] **Step 6: Run `go test ./internal/workflow ./internal/api ./scripts/validate-openapi -count=1`** and verify all tests pass.
- [x] **Step 7: Commit** with `feat: add read-only scenario resolution`.

### Task 5: CLI resolve and safe milestone ordering

**Files:**
- Modify: `cmd/cyberfield/scenario.go`
- Modify: `cmd/cyberfield/root_test.go`
- Modify: `scripts/single-host/milestone.sh`
- Modify: `scripts/single-host/milestone_test.go`

**Interfaces:**
- Consumes: resolve API from Task 4.
- Produces: `cyberfield scenario resolve <directory>` printing only the prospective Revision ID on stdout.
- Produces milestone order: resolve, compare existing state, publish if allowed, assert identity, prepare/revalidate.

- [x] **Step 1: Add failing CLI tests** that resolve builds the canonical bundle, calls only the resolve endpoint and prints its Revision ID.
- [x] **Step 2: Add a failing milestone regression test** whose fake CLI records invocations and proves a mismatched existing state invokes `resolve` but never `publish` or `prepare`.
- [x] **Step 3: Run `go test ./cmd/cyberfield ./scripts/single-host -run 'Resolve|Milestone' -count=1`** and verify failure.
- [x] **Step 4: Extract the CLI bundle loader** shared by publish and resolve so manifest validation and canonical bundle bytes cannot drift.
- [x] **Step 5: Reorder milestone logic** to validate the state file, resolve, compare, then publish only when state is absent; assert publish output equals resolved output before preparing.
- [x] **Step 6: Update all fake CLIs** to support resolve and assert repeat execution revalidates without publishing.
- [x] **Step 7: Run `go test ./cmd/cyberfield ./scripts/single-host -count=1`** and verify all tests pass.
- [x] **Step 8: Commit** with `fix: preflight milestone revision before publish`.

### Task 6: Full regression and real single-host gate

**Files:**
- Modify only if failures expose defects in files already listed above.

**Interfaces:**
- Validates all outputs from Tasks 1-5 together.

- [ ] **Step 1: Run `gofmt` on changed Go files and `go test ./... -count=1`**; fix only regressions caused by this feature.
- [ ] **Step 2: Run repository static and contract gates via `make test`** and verify success.
- [ ] **Step 3: Restart the owned single-host CyberField daemon** so migration 010 and new configuration are active; do not modify or delete resources without ownership evidence.
- [ ] **Step 4: Run `make e2e`** and verify two retained Sandbox topologies are Ready, distinct leased CIDRs are persisted, canary digests remain distinct, and no secret appears in API output or logs.
- [ ] **Step 5: Re-run the milestone** and verify it resolves/revalidates the retained Revision without creating a new Revision.
- [ ] **Step 6: Inspect `git diff`, migration state and live Sandbox records**, then commit any narrowly scoped gate fixes with `test: verify leased single-host sandboxes`.
