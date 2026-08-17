# Domain-Oriented Repository Restructure Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Reorganize CyberField into the approved domain-oriented modular monolith without changing runtime, persistence, API, deployment, or security behavior.

**Architecture:** Business models and use cases move into `catalog`, `sandbox`, `initialization`, `access`, `competition`, and `observation`; HTTP and infrastructure move behind those domains into `transport` and `adapters`. This is a one-time cutover with no aliases or forwarding packages, followed by automated and live production-equivalence gates before deployment.

**Tech Stack:** Go 1.24, PostgreSQL/pgx, River, Docker Compose, Sysbox HTTP API, Ansible, WireGuard, nftables, Testify.

## Global Constraints

- Preserve OpenAPI paths and payloads, CLI commands, process modes, Compose contracts, database schema, River encodings, Sysbox calls, WireGuard protocol, state transitions, errors, and secret handling.
- Do not add a database migration solely for directory movement or deploy intermediate restructuring commits.
- Do not add aliases, forwarding packages, `common`, `utils`, `helpers`, or generic `manager` packages.
- Keep non-generated production Go files below 500 lines where practical; 700 lines is a hard architecture failure.
- Keep `packages/` limited to independently distributed components.
- Never print the private Compose environment, credentials, encryption keys, WireGuard private key, profile tokens, or deployment identity.

---

### Task 1: Freeze the validated production baseline

**Files:**
- Modify: all currently tracked production-hardening files shown by `git status --short`
- Create: no source files

**Interfaces:**
- Consumes: running `cyberfield-prod` deployment and validated dirty worktree
- Produces: clean baseline commit and annotated tag `pre-domain-restructure-20260818`

- [ ] **Step 1: Prove private material is excluded**

Run:

```bash
git check-ignore deployments/compose/.env
git diff -- deployments/compose/.env
git status --short
```

Expected: `.env` is ignored, produces no diff, and only intended source, tests, deployment templates, migrations, scripts, and docs remain.

- [ ] **Step 2: Run and review the baseline gate**

```bash
make release-gate
git diff --check
git diff --stat
```

Expected: all configured gates pass and no whitespace errors appear.

- [ ] **Step 3: Inspect sensitive and generated paths before staging**

```bash
git status --short deployments data .env deployments/compose/.env
git diff -- api/openapi.yaml migrations deployments scripts internal cmd tests tools Makefile README.md docs
```

Expected: no secret values, runtime data, unrelated Sysbox resources, or repository restructuring is present.

- [ ] **Step 4: Commit and tag the baseline**

```bash
git add Makefile README.md api cmd deployments docs internal migrations scripts tests tools .dockerignore
git commit -m "feat: harden production ingress deployment"
git tag -a pre-domain-restructure-20260818 -m "Validated production baseline before domain restructure"
```

Expected: commit succeeds and `git status --short` is empty.

### Task 2: Encode the target architecture before moving code

**Files:**
- Modify: `tests/architecture/boundaries_test.go`
- Create: `docs/architecture/dependencies.md`

**Interfaces:**
- Consumes: repository root resolved from the architecture test
- Produces: target package, forbidden import, legacy directory, and file-size gates

- [ ] **Step 1: Write target-layout tests that fail on the legacy tree**

Add:

```go
var domains = []string{"catalog", "sandbox", "initialization", "access", "competition", "observation"}
var forbiddenLegacyDirectories = []string{
	"internal/core", "internal/workflow", "internal/api", "internal/infra",
	"internal/adapter", "internal/connection", "internal/profile", "internal/ingress",
}

func TestLegacyDirectoriesAreAbsent(t *testing.T) {
	root := repositoryRoot(t)
	for _, relative := range forbiddenLegacyDirectories {
		_, err := os.Stat(filepath.Join(root, relative))
		require.ErrorIsf(t, err, fs.ErrNotExist, "%s must be removed", relative)
	}
}
```

Also enforce: domains cannot import `transport`, `adapters`, `platform`, `cmd`, pgx, River, `os/exec`, or disallowed domain edges; transport cannot import PostgreSQL, River, Sysbox, Ansible, or Ingress Agent; production Go files cannot exceed 700 lines.

- [ ] **Step 2: Verify the intended failure**

```bash
go test ./tests/architecture -run 'TestLegacyDirectoriesAreAbsent|TestTargetDomainDependencies' -count=1
```

Expected: FAIL naming current legacy directories or old dependency edges, not a parse error.

- [ ] **Step 3: Document the exact permitted graph**

```text
catalog -> sandbox -> initialization
                  \-> access
catalog + sandbox + initialization + access -> competition
domains <- transport
domains <- adapters
domains + transport + adapters <- cmd
```

State that interfaces are consumer-owned and Ingress Agent cannot import competition concepts.

- [ ] **Step 4: Commit the failing contract**

```bash
git add tests/architecture/boundaries_test.go docs/architecture/dependencies.md
git commit -m "test: define domain architecture boundaries"
```

### Task 3: Move domain models and ports

**Files:**
- Move: `internal/core/scenario.go` -> `internal/catalog/model.go`
- Move: scenario ports from `internal/core/ports.go` -> `internal/catalog/ports.go`
- Move: `internal/core/sandbox.go`, `network.go`, Sandbox events -> `internal/sandbox/`
- Move: initialization types -> `internal/initialization/model.go`
- Move: `internal/core/access.go` -> `internal/access/lease.go`
- Move: `internal/core/competition.go` -> `internal/competition/model.go`
- Move: associated tests beside targets

**Interfaces:**
- Consumes: existing exported names and repository signatures
- Produces: same behavior under domain paths, with ports declared by consumers

- [ ] **Step 1: Move Catalog and Sandbox models with `git mv`**

Change only package declarations/import paths. Split ports so Catalog owns revision publication/resolution while Sandbox owns provider, workflow store, network lease, and job ports.

- [ ] **Step 2: Run focused tests**

```bash
go test ./internal/catalog ./internal/sandbox -count=1
```

Expected: PASS with unchanged validations and state transitions.

- [ ] **Step 3: Move Initialization, Access, and Competition models**

Retain serialized constants and error text. Use bounded Catalog/Sandbox identity types only along the approved graph.

- [ ] **Step 4: Run all domain tests and commit**

```bash
go test ./internal/catalog ./internal/sandbox ./internal/initialization ./internal/access ./internal/competition -count=1
git add internal/catalog internal/sandbox internal/initialization internal/access internal/competition internal/core
git commit -m "refactor: move models into business domains"
```

### Task 4: Move application workflows into owning domains

**Files:**
- Move: publication/resolve from `internal/workflow/service.go` -> `internal/catalog/service.go`, `publish.go`, `resolve.go`
- Move: `provision.go`, `destroy.go`, `topology_network.go` -> `internal/sandbox/`
- Move: `manifest.go`, `render.go`, `value.go`, `verify.go`, `initialize.go` -> `internal/initialization/`
- Move: `internal/connection`, `internal/profile`, Access behavior from `internal/ingress/service.go` -> `internal/access/`
- Move: corresponding tests

**Interfaces:**
- Consumes: Task 3 domains and ports
- Produces: `catalog.Service`, `sandbox.Service`, `sandbox.Provisioner`, `initialization.Initializer`, `initialization.ValueVerifier`, `access.Service`

- [ ] **Step 1: Move Catalog and Sandbox use cases mechanically**

Preserve constructors, options, retry semantics, locks, operation fencing, idempotency, and errors.

- [ ] **Step 2: Verify Catalog and Sandbox**

```bash
go test ./internal/catalog ./internal/sandbox -count=1
```

- [ ] **Step 3: Move Initialization use cases**

Keep Ansible behind Initialization's `Executor` port, guest evidence behind `GuestExecutor`/`ValueVerifier`, and secrets outside metadata.

- [ ] **Step 4: Verify Initialization**

```bash
go test ./internal/initialization -count=1
```

- [ ] **Step 5: Consolidate Access, Connection, Profile, rotate, revoke, cleanup, and reconciliation**

Keep Lease/profile state values, one-time consumption, token hashing, address uniqueness, operation IDs, and rotation transaction behavior unchanged.

- [ ] **Step 6: Verify and commit**

```bash
go test ./internal/access -count=1
git add internal/catalog internal/sandbox internal/initialization internal/access internal/workflow internal/connection internal/profile internal/ingress
git commit -m "refactor: colocate application services with domains"
```

### Task 5: Move HTTP transport and standard adapters

**Files:**
- Move: `internal/api` -> `internal/transport/httpapi`
- Move: `internal/adapter/sysbox` -> `internal/adapters/sysbox`
- Move: `internal/adapter/ansible` -> `internal/adapters/ansible`
- Move: artifact/secret/config/testdb -> `internal/adapters/artifact`, `internal/adapters/secret`, `internal/platform/config`, `internal/testkit/postgres`

**Interfaces:**
- Consumes: domain interfaces
- Produces: unchanged HTTP and provider/storage/config/test adapters at target paths

- [ ] **Step 1: Move HTTP transport**

Rename package `api` to `httpapi`; retain routes, DTO JSON tags, statuses, auth, RBAC, limits, audit metadata, and OpenAPI behavior.

- [ ] **Step 2: Run HTTP contracts**

```bash
go test ./internal/transport/httpapi ./scripts/validate-openapi ./tests/contract -count=1
```

- [ ] **Step 3: Move standard adapters**

Change imports only; retain command arguments, request payloads, permissions, redaction, encryption, atomic writes, and timeouts.

- [ ] **Step 4: Verify and commit**

```bash
go test ./internal/adapters/sysbox ./internal/adapters/ansible ./internal/adapters/artifact ./internal/adapters/secret ./internal/platform/config ./internal/testkit/postgres -count=1
git add internal/transport internal/adapters internal/platform internal/testkit internal/api internal/adapter internal/infra internal/testdb
git commit -m "refactor: move transport and provider adapters"
```

### Task 6: Split Ingress client and privileged Agent

**Files:**
- Create: `internal/adapters/ingress/client/client.go`, `protocol.go`
- Create: `internal/adapters/ingress/agent/service.go`, `server.go`, `protocol.go`, `interface.go`, `firewall.go`, `lease_rules.go`, `ownership.go`, `readiness.go`, `command.go`
- Move: relevant `internal/ingress/*_test.go`

**Interfaces:**
- Consumes: `access.Gateway` desired-state requests
- Produces: nonprivileged Unix client and privileged host-network Agent with unchanged wire protocol

- [ ] **Step 1: Add failing protocol round-trip tests**

Cover apply/observe/revoke operation ID, lease ID, peer key, client address, target CIDR, state, failure class, and timestamps without importing Access models into Agent.

- [ ] **Step 2: Verify failure**

```bash
go test ./internal/adapters/ingress/client ./internal/adapters/ingress/agent -count=1
```

Expected: FAIL because target protocol packages are not implemented.

- [ ] **Step 3: Move client and Agent**

Client translates Access requests. Agent owns interface/key/listen setup, routes, forwarding, nftables, operation persistence, lease ownership, reconciliation, and readiness.

- [ ] **Step 4: Verify and commit**

```bash
go test ./internal/access ./internal/adapters/ingress/client ./internal/adapters/ingress/agent ./tests/contract -count=1
go test ./tests/architecture -count=1
git add internal/access internal/adapters/ingress internal/ingress tests
git commit -m "refactor: separate ingress client and privileged agent"
```

### Task 7: Move PostgreSQL, River, and migration embedding

**Files:**
- Move: `internal/infra/postgres` -> `internal/adapters/postgres`
- Move: `internal/infra/jobs` -> `internal/adapters/river`
- Move: `migrations/*` -> `internal/adapters/postgres/migrations/`

**Interfaces:**
- Consumes: domain repository/job ports and existing schema
- Produces: shared PostgreSQL adapter, River workers, byte-identical embedded migrations

- [ ] **Step 1: Record migration identity**

```bash
find migrations -type f -name '*.sql' -print0 | sort -z | xargs -0 sha256sum > /tmp/cyberfield-migrations.before
```

- [ ] **Step 2: Move PostgreSQL and River**

Retain River kind strings, JSON fields, queues, uniqueness, retry, snooze, idempotency, transactions, SQL, and error mapping.

- [ ] **Step 3: Move and compare migrations**

```bash
find internal/adapters/postgres/migrations -type f -name '*.sql' -print0 | sort -z | xargs -0 sha256sum | sed 's#internal/adapters/postgres/migrations/#migrations/#' > /tmp/cyberfield-migrations.after
diff -u /tmp/cyberfield-migrations.before /tmp/cyberfield-migrations.after
```

Expected: no content differences.

- [ ] **Step 4: Verify and commit**

```bash
go test ./internal/adapters/postgres ./internal/adapters/river ./tests/integration -count=1
git add internal/adapters/postgres internal/adapters/river internal/infra migrations internal/testkit
git commit -m "refactor: move persistence and durable jobs adapters"
```

### Task 8: Rewire processes and remove the legacy tree

**Files:**
- Modify: `cmd/cyberfield/*`, `cmd/cyberfieldd/*`, `cmd/cyberfield-ingress/*`
- Delete: all remaining legacy directories

**Interfaces:**
- Consumes: target domains, transport, adapters, config
- Produces: unchanged three binaries

- [ ] **Step 1: Update imports and split oversized wiring by role**

Keep CLI flags and `cyberfieldd api|worker|all` unchanged. Use same-package `api.go`, `worker.go`, and `dependencies.go` only where needed for the size gate.

- [ ] **Step 2: Build binaries**

```bash
go build ./cmd/cyberfield ./cmd/cyberfieldd ./cmd/cyberfield-ingress
```

- [ ] **Step 3: Prove legacy removal and architecture**

```bash
for path in internal/core internal/workflow internal/api internal/infra internal/adapter internal/connection internal/profile internal/ingress; do test ! -d "$path"; done
go test ./tests/architecture -count=1
```

- [ ] **Step 4: Commit cutover**

```bash
git add cmd internal tests
git commit -m "refactor: complete domain-oriented composition"
```

### Task 9: Run automated production-equivalence gates

**Files:**
- Modify: only defects proven by a failing gate, with regression test first

**Interfaces:**
- Consumes: completed target tree
- Produces: static, race, persistence, and contract equivalence

- [ ] **Step 1: Run Go gates**

```bash
gofmt -w cmd internal tests scripts/validate-openapi tools
go test ./...
go test -race ./...
go vet ./...
git diff --check
```

- [ ] **Step 2: Run Python and release gates**

```bash
make test-ansible-connection
make release-gate
```

- [ ] **Step 3: Repair demonstrated regressions using red-green-refactor**

For each failure: add a focused test, observe the expected failure, repair only that defect, rerun the focused test, then rerun both full gates.

- [ ] **Step 4: Commit repairs if required**

```bash
git add cmd internal tests scripts tools Makefile deployments docs api
git commit -m "fix: preserve behavior after domain restructure"
```

Skip when no repair is required.

### Task 10: Deploy and run live equivalence

**Files:**
- Modify: operations acceptance record only, unless a tested regression is found

**Interfaces:**
- Consumes: private Compose environment and current persistent volumes
- Produces: healthy production-equivalent deployment and accepted restructure

- [ ] **Step 1: Validate and start Compose**

```bash
make compose-config
make compose-build
make compose-up
make compose-status
```

Expected: PostgreSQL, API, Worker, and Ingress Agent are healthy.

- [ ] **Step 2: Verify persisted resources and real Access behavior**

Read existing Ready Sandboxes; create/consume a one-time profile; rotate/revoke; run two concurrent Runner namespaces. Target traffic succeeds; cross-Sandbox and host traffic fail.

- [ ] **Step 3: Verify restart and database outage recovery**

Restart API, Worker, Ingress Agent, and PostgreSQL individually. Temporarily stop PostgreSQL, observe bounded unhealthy/retry state, restore it, and require convergence without duplicate topology or lease operations.

- [ ] **Step 4: Verify cleanup and rollback**

Require no nonterminal River residue and no revoked peer, namespace, route, veth, or nftables lease residue. Confirm the pre-restructure tag can use the same volumes without schema rewrite.

- [ ] **Step 5: Record and commit acceptance**

```bash
git add docs/operations
git commit -m "docs: record domain restructure acceptance"
```

Expected: completed deployment is healthy and the worktree is clean.

