# Layered Monorepo Restructure Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Reorganize the CyberField repo into a layered monorepo whose directory tree encodes the hexagonal architecture (`domain`/`app`/`transport`/`infra`/`platform`), split the PostgreSQL adapter by domain, retire the single-host runtime, and curate docs.

**Architecture:** Pure structural refactor — no behavior changes. Go packages move into five layers with dependency direction enforced by a rewritten architecture gate. The Go compiler (`go build ./...`) is the oracle for import-path correctness at every step; the existing test suite proves no behavior changed.

**Tech Stack:** Go 1.26 (single module at repo root), PostgreSQL + River adapters, existing `tests/architecture` gate, shell + Python (Ansible plugin) + TypeScript (web) around the Go core.

**Source of truth:** `docs/superpowers/specs/2026-08-25-layered-monorepo-restructure-design.md`.

---

## Conventions used throughout

- **Package names stay short** (`scenario`, `sandbox`, …) in every layer; the import *path* disambiguates (`domain/scenario` vs `app/scenario` vs `infra/postgres/scenario`). Where a file imports two same-named packages, alias the lower layer: `appsandbox "…/internal/app/sandbox"`, `scenariostore "…/internal/infra/postgres/scenario"`.
- **Every phase ends green**: `go build ./...` and `go test ./...` must pass before committing.
- **Migrations must stay byte-identical.** Phase 0 snapshots their SHA-256; Phase 4 re-verifies.
- **Do not touch** `docs/competition/campus-records-charter.md` (unrelated local edit) or any gitignored path (`data/`, `.tmp/`, `references/`).
- After each task, commit with the given message (append the `Co-Authored-By` trailer once per commit).

---

## Phase 0 — Baseline and migration snapshot

### Task 0.1: Confirm a clean baseline

**Files:** none modified.

- [ ] **Step 1: Verify the working tree is green before any moves.**

Run: `go build ./... && go test ./...`
Expected: PASS, exit 0.

- [ ] **Step 2: Snapshot migration file digests** (so Phase 4 can prove byte-identity).

Run:
```bash
cd internal/adapters/postgres/migrations
sha256sum *.sql embed.go > /tmp/cyberfield-migrations-sha256.before
cat /tmp/cyberfield-migrations-sha256.before
```
Expected: one line per file, no errors.

- [ ] **Step 3: Commit the baseline snapshot script is not needed; nothing to commit.** (Skip commit — tree is unchanged.)

---

## Phase 1 — Top-level relocations (no Go package changes)

### Task 1.1: Consolidate schemas and the Python plugin

**Files:**
- Create: `schemas/openapi.yaml`, `schemas/scenario-schema.json`
- Create: `ansible-plugin/` (move of `packages/ansible-connection/`)
- Delete: `api/`, `packages/`

- [ ] **Step 1: Move the OpenAPI and scenario schema.**

Run:
```bash
mkdir -p schemas
git mv api/openapi.yaml schemas/openapi.yaml
git mv packages/scenario-schema/schema.json schemas/scenario-schema.json
rmdir api packages/scenario-schema 2>/dev/null || true
```

- [ ] **Step 2: Move the Python plugin.**

Run:
```bash
git mv packages/ansible-connection ansible-plugin
rmdir packages 2>/dev/null || true
```

- [ ] **Step 3: Rewrite path references** (Makefile, config, Dockerfile, single-host start, docs).

Run:
```bash
grep -rl 'packages/ansible-connection\|packages/scenario-schema\|api/openapi' \
  --include='*.go' --include='Makefile' --include='*.sh' --include='*.md' --include='Dockerfile*' . \
  | grep -v 'docs/superpowers' \
  | xargs -r sed -i \
    -e 's#packages/ansible-connection#ansible-plugin#g' \
    -e 's#packages/scenario-schema/schema.json#schemas/scenario-schema.json#g' \
    -e 's#api/openapi.yaml#schemas/openapi.yaml#g'
```

- [ ] **Step 4: Verify the Go build and full tests still pass.**

Run: `go build ./... && go test ./...`
Expected: PASS.

- [ ] **Step 5: Commit.**

```bash
git add -A schemas ansible-plugin api packages
git commit -m "chore: consolidate schemas and ansible plugin at top level

Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>"
```

### Task 1.2: Move validate-openapi into tools

**Files:**
- Create: `tools/validate-openapi/` (move of `scripts/validate-openapi/`)
- Delete: `scripts/validate-openapi/`

- [ ] **Step 1: Move the tool.**

Run:
```bash
git mv scripts/validate-openapi tools/validate-openapi
```

- [ ] **Step 2: Update the Makefile target.**

Modify `Makefile`: change `go run ./scripts/validate-openapi` → `go run ./tools/validate-openapi` (and any other reference).

- [ ] **Step 3: Verify.**

Run: `go build ./... && go test ./tools/validate-openapi/...`
Expected: PASS.

- [ ] **Step 4: Commit.**

```bash
git add -A tools/validate-openapi scripts/validate-openapi Makefile
git commit -m "chore: move validate-openapi into tools

Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>"
```

---

## Phase 2 — Create the layer skeleton and split domains

Split order follows the domain dependency order: scenario → sandbox → initialization → access → competition → observation, then scenarioverify.

> Each domain split uses the same recipe. For a domain `X` with files `model.go`, `ports.go`, and pure state/parsers (→ `domain/X`), and `*_service.go`, `*_workflow.go`, and job handlers (→ `app/X`): move the files, update importers, let `go build` find the stragglers, run tests, commit. File-level classification is given per task below.

### Task 2.1: Split `catalog` → `domain/scenario` + `app/scenario`

**Files:**
- Create: `internal/domain/scenario/` — `archive.go`, `model.go`, `ports.go`, `render.go`, `topology_metadata.go`, `topology_network.go`, `topology_nodes.go` (+ their `_test.go`, and `scenario_fixture_test.go`)
- Create: `internal/app/scenario/` — `service.go` (+ `service_test.go`)
- Delete: `internal/catalog/`

- [ ] **Step 1: Create the target directories.**

Run: `mkdir -p internal/domain internal/app`

- [ ] **Step 2: Move domain files.**

Run:
```bash
git mv internal/catalog/archive.go internal/catalog/model.go internal/catalog/ports.go \
        internal/catalog/render.go internal/catalog/topology_metadata.go \
        internal/catalog/topology_network.go internal/catalog/topology_nodes.go \
        internal/catalog/scenario_fixture_test.go internal/domain/scenario/
git mv internal/catalog/archive_test.go internal/catalog/model_test.go \
        internal/catalog/render_test.go internal/catalog/topology_metadata_test.go \
        internal/catalog/topology_network_test.go internal/catalog/topology_nodes_test.go \
        internal/domain/scenario/
```

- [ ] **Step 3: Move app files.**

Run:
```bash
git mv internal/catalog/service.go internal/catalog/service_test.go internal/app/scenario/
rmdir internal/catalog 2>/dev/null || true
```

- [ ] **Step 4: Rewrite package declarations** (`package catalog` → `package scenario`).

Run: `sed -i 's/^package catalog$/package scenario/' internal/domain/scenario/*.go internal/app/scenario/*.go`

- [ ] **Step 5: Rewrite importers that need `scenario` model/ports vs `scenario` service.**

First apply the bulk rename of the old path to the domain path, then let `go build` locate the service importers:
```bash
grep -rl 'github.com/pku-asal/cyberfield/internal/catalog' --include='*.go' internal cmd tests | \
  xargs -r sed -i 's#github.com/pku-asal/cyberfield/internal/catalog#github.com/pku-asal/cyberfield/internal/domain/scenario#g'
```

- [ ] **Step 6: Resolve the service importers via the compiler.**

Run: `go build ./... 2>&1 | grep -B2 'scenario'`
Any file that referenced `catalog.Service` / `NewServiceWithArtifacts` / `PublishScenarioBundle` must import `github.com/pku-asal/cyberfield/internal/app/scenario` instead (add an alias `scenarioapp` if it also imports `domain/scenario`). Known service consumers: `internal/transport/httpapi/scenario.go`, `cmd/cyberfield/scenario.go`. Edit them to `import scenarioapp "github.com/pku-asal/cyberfield/internal/app/scenario"` and qualify the `scenarioapp.Service` usages.

- [ ] **Step 7: Verify.**

Run: `go build ./... && go test ./...`
Expected: PASS.

- [ ] **Step 8: Commit.**

```bash
git add -A internal/domain internal/app internal/transport cmd internal/adapters internal/competition internal/sandbox internal/initialization internal/access internal/observation internal/scenarioverify
git commit -m "refactor: split catalog into domain/scenario and app/scenario

Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>"
```

### Task 2.2: Split `sandbox`

**Files:**
- `internal/domain/sandbox/` — `events.go`, `model.go`, `network.go`, `ports.go` (+ `events_test.go`, `model_test.go`)
- `internal/app/sandbox/` — `destroy.go`, `provision.go`, `service.go` (+ `destroy_test.go`, `destroy_model_test.go`, `provision_test.go`, `service_test.go`)
- Delete `internal/sandbox/`

- [ ] **Step 1: Move domain files.**

```bash
git mv internal/sandbox/events.go internal/sandbox/model.go internal/sandbox/network.go internal/sandbox/ports.go \
        internal/sandbox/events_test.go internal/sandbox/model_test.go internal/domain/sandbox/
```

- [ ] **Step 2: Move app files.**

```bash
git mv internal/sandbox/destroy.go internal/sandbox/provision.go internal/sandbox/service.go \
        internal/sandbox/destroy_test.go internal/sandbox/destroy_model_test.go \
        internal/sandbox/provision_test.go internal/sandbox/service_test.go internal/app/sandbox/
rmdir internal/sandbox 2>/dev/null || true
```

- [ ] **Step 3: Rewrite imports of the old path to `domain/sandbox`.**

```bash
grep -rl 'github.com/pku-asal/cyberfield/internal/sandbox' --include='*.go' internal cmd tests | \
  xargs -r sed -i 's#github.com/pku-asal/cyberfield/internal/sandbox#github.com/pku-asal/cyberfield/internal/domain/sandbox#g'
```

- [ ] **Step 4: Resolve service importers via compiler** (`sandbox.Service`, `NewDestroyer`, `NewProvisioner` → `internal/app/sandbox`). Known consumers: `cmd/cyberfield/sandbox.go`, `internal/transport/httpapi/sandbox.go`, `internal/adapters/river/*.go`, `internal/adapters/competitionrunner`.

Run: `go build ./... 2>&1 | grep sandbox`, fix each to import `internal/app/sandbox` (alias `sandboxapp` when both are needed).

- [ ] **Step 5: Verify and commit.**

```bash
go build ./... && go test ./...
git add -A internal/domain internal/app internal cmd
git commit -m "refactor: split sandbox into domain and app layers

Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>"
```

### Task 2.3: Split `initialization`

**Files:**
- `internal/domain/initialization/` — `bundle_validator.go`, `manifest.go`, `model.go`, `ports.go` (+ their `_test.go`)
- `internal/app/initialization/` — `initialize.go`, `value.go`, `verify.go`, `workflow.go` (+ `initialize_test.go`, `value_test.go`, `verify_test.go`, `memory_store_test.go`)
- Delete `internal/initialization/`

- [ ] **Step 1: Move domain files.**

```bash
git mv internal/initialization/bundle_validator.go internal/initialization/manifest.go \
        internal/initialization/model.go internal/initialization/ports.go \
        internal/initialization/manifest_test.go internal/initialization/model_test.go internal/domain/initialization/
```

- [ ] **Step 2: Move app files.**

```bash
git mv internal/initialization/initialize.go internal/initialization/value.go \
        internal/initialization/verify.go internal/initialization/workflow.go \
        internal/initialization/initialize_test.go internal/initialization/value_test.go \
        internal/initialization/verify_test.go internal/initialization/memory_store_test.go internal/app/initialization/
rmdir internal/initialization 2>/dev/null || true
```

- [ ] **Step 3: Rewrite imports to `domain/initialization`, then fix service importers** (`Initializer`, `NewInitializer`, `GeneratedValueService`, `ValueVerifier`) to `app/initialization` via `go build ./...`.

- [ ] **Step 4: Verify and commit.**

```bash
go build ./... && go test ./...
git add -A internal/domain internal/app internal cmd internal/adapters
git commit -m "refactor: split initialization into domain and app layers

Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>"
```

### Task 2.4: Split `access`

**Files:**
- `internal/domain/access/` — `connection.go`, `gateway.go`, `lease.go`, `ports.go`, `profile_render.go` (+ their `_test.go`)
- `internal/app/access/` — `connection_service.go`, `profile_service.go`, `service.go` (+ `connection_service_test.go`, `profile_service_test.go`, `service_test.go`)
- Delete `internal/access/`

- [ ] **Step 1: Move domain files.**

```bash
git mv internal/access/connection.go internal/access/gateway.go internal/access/lease.go \
        internal/access/ports.go internal/access/profile_render.go \
        internal/access/connection_test.go internal/access/profile_render_test.go internal/domain/access/
```

- [ ] **Step 2: Move app files.**

```bash
git mv internal/access/connection_service.go internal/access/profile_service.go internal/access/service.go \
        internal/access/connection_service_test.go internal/access/profile_service_test.go \
        internal/access/service_test.go internal/app/access/
rmdir internal/access 2>/dev/null || true
```

- [ ] **Step 3: Rewrite imports to `domain/access`, then fix service importers** (`Service`, `ConnectionService`, `ProfileService`) to `app/access` via `go build ./...`.

- [ ] **Step 4: Verify and commit.**

```bash
go build ./... && go test ./...
git add -A internal/domain internal/app internal cmd internal/adapters internal/transport
git commit -m "refactor: split access into domain and app layers

Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>"
```

### Task 2.5: Split `competition` (and relocate `competitionrunner`)

**Files:**
- `internal/domain/competition/` — `abort.go`, `canary.go`, `competition.go`, `model.go`, `ports.go`, `preflight.go`, `preparation.go`, `submission.go` (+ their `_test.go`)
- `internal/app/competition/` — `abort_workflow.go`, `preflight_service.go`, `preparation_workflow.go`, `service.go` (+ `abort_workflow_test.go`, `preflight_service_test.go`, `preparation_workflow_test.go`, `service_ready_test.go`, `service_eligibility_test.go`, `competition_lifecycle_test.go`, `destroy_workflow_test.go`, `end_workflow_test.go`)
- Move: `internal/adapters/competitionrunner/{runner.go,runtime_verifier.go}` → `internal/app/competition/` (package `competition`)
- Delete `internal/competition/`, `internal/adapters/competitionrunner/`

- [ ] **Step 1: Move domain files.**

```bash
git mv internal/competition/abort.go internal/competition/canary.go internal/competition/competition.go \
        internal/competition/model.go internal/competition/ports.go internal/competition/preflight.go \
        internal/competition/preparation.go internal/competition/submission.go \
        internal/competition/abort_test.go internal/competition/model_test.go \
        internal/competition/preflight_test.go internal/competition/preparation_test.go internal/domain/competition/
```

- [ ] **Step 2: Move app files.**

```bash
git mv internal/competition/abort_workflow.go internal/competition/preflight_service.go \
        internal/competition/preparation_workflow.go internal/competition/service.go \
        internal/competition/abort_workflow_test.go internal/competition/preflight_service_test.go \
        internal/competition/preparation_workflow_test.go internal/competition/service_ready_test.go \
        internal/competition/service_eligibility_test.go internal/competition/competition_lifecycle_test.go \
        internal/competition/destroy_workflow_test.go internal/competition/end_workflow_test.go internal/app/competition/
rmdir internal/competition 2>/dev/null || true
```

- [ ] **Step 3: Relocate competitionrunner into app/competition.**

```bash
git mv internal/adapters/competitionrunner/runner.go \
        internal/adapters/competitionrunner/runtime_verifier.go \
        internal/adapters/competitionrunner/runner_test.go \
        internal/adapters/competitionrunner/runtime_verifier_test.go internal/app/competition/
sed -i 's/^package competitionrunner$/package competition/' internal/app/competition/runner.go \
       internal/app/competition/runtime_verifier.go internal/app/competition/runner_test.go \
       internal/app/competition/runtime_verifier_test.go
rmdir internal/adapters/competitionrunner 2>/dev/null || true
```

- [ ] **Step 4: Rewrite imports of `internal/competition` → `domain/competition`**, then fix service importers (`competition.Service`, workflow coordinators) to `app/competition` via `go build ./...`. Fix the former `competitionrunner` importers to `app/competition`.

- [ ] **Step 5: Verify and commit.**

```bash
go build ./... && go test ./...
git add -A internal/domain internal/app internal/adapters internal cmd internal/transport
git commit -m "refactor: split competition and relocate competitionrunner into app layer

Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>"
```

### Task 2.6: Split `observation`

**Files:**
- `internal/domain/observation/` — `manifest.go`, `model.go` (+ `_test.go`)
- `internal/app/observation/` — `service.go` (+ `service_test.go`)
- Delete `internal/observation/`

- [ ] **Step 1: Move domain files.**

```bash
git mv internal/observation/manifest.go internal/observation/model.go internal/domain/observation/
```

- [ ] **Step 2: Move app files.**

```bash
git mv internal/observation/service.go internal/observation/service_test.go internal/app/observation/
rmdir internal/observation 2>/dev/null || true
```

- [ ] **Step 3: Rewrite imports to `domain/observation`, then fix service importers** (`observation.Service`) to `app/observation` via `go build ./...`.

- [ ] **Step 4: Verify and commit.**

```bash
go build ./... && go test ./...
git add -A internal/domain internal/app internal cmd internal/adapters internal/transport
git commit -m "refactor: split observation into domain and app layers

Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>"
```

### Task 2.7: Merge `scenarioverify` into the scenario layers

**Files:**
- `internal/domain/scenario/` gains `verification.go` (from `scenarioverify/model.go`), `verification_manifest.go` (from `scenarioverify/manifest.go`)
- `internal/app/scenario/` gains `verify.go` (from `scenarioverify/verifier.go`)
- Delete `internal/scenarioverify/`

- [ ] **Step 1: Move the domain-side files.**

```bash
git mv internal/scenarioverify/model.go internal/domain/scenario/verification.go
git mv internal/scenarioverify/manifest.go internal/domain/scenario/verification_manifest.go
git mv internal/scenarioverify/model_test.go internal/domain/scenario/verification_test.go
git mv internal/scenarioverify/manifest_test.go internal/domain/scenario/verification_manifest_test.go
```

- [ ] **Step 2: Move the verifier.**

```bash
git mv internal/scenarioverify/verifier.go internal/app/scenario/verify.go
git mv internal/scenarioverify/verifier_test.go internal/app/scenario/verify_test.go
rmdir internal/scenarioverify 2>/dev/null || true
```

- [ ] **Step 3: Update package declarations** to `package scenario`, and rewrite importers of `internal/scenarioverify` to the new `domain/scenario` (for `Manifest`) and `app/scenario` (for `Verifier`) via `go build ./...`.

- [ ] **Step 4: Verify and commit.**

```bash
go build ./... && go test ./...
git add -A internal/domain internal/app internal/adapters internal cmd
git commit -m "refactor: merge scenarioverify into the scenario layers

Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>"
```

---

## Phase 3 — Rename `adapters/` → `infra/` and merge observation adapters

### Task 3.1: Bulk rename adapters → infra (except postgres, tetragon/rollout)

**Files:** rename `internal/adapters/{river,sysbox,ansible,ingress,secret,artifact}` → `internal/infra/{...}`.

- [ ] **Step 1: Create `internal/infra` and move the single-technology adapters.**

```bash
mkdir -p internal/infra
git mv internal/adapters/river internal/adapters/sysbox internal/adapters/ansible \
        internal/adapters/ingress internal/adapters/secret internal/adapters/artifact internal/infra/
```

- [ ] **Step 2: Merge tetragon + rollout into `internal/infra/tetragon`.**

```bash
git mv internal/adapters/tetragon internal/infra/tetragon
git mv internal/adapters/rollout/recorder.go internal/infra/tetragon/recorder.go
git mv internal/adapters/rollout/recorder_test.go internal/infra/tetragon/recorder_test.go
git mv internal/adapters/rollout/tetragon.go internal/infra/tetragon/rollout.go
git mv internal/adapters/rollout/tetragon_test.go internal/infra/tetragon/rollout_test.go
rmdir internal/adapters/rollout 2>/dev/null || true
```
(If `internal/adapters/rollout` has files that conflict with `tetragon/`, resolve by renaming to the `rollout.go` name above; `go build` will flag duplicate declarations.)

- [ ] **Step 3: Rewrite import paths.**

```bash
grep -rl 'github.com/pku-asal/cyberfield/internal/adapters' --include='*.go' internal cmd tests | \
  xargs -r sed -i \
    -e 's#github.com/pku-asal/cyberfield/internal/adapters/river#github.com/pku-asal/cyberfield/internal/infra/river#g' \
    -e 's#github.com/pku-asal/cyberfield/internal/adapters/sysbox#github.com/pku-asal/cyberfield/internal/infra/sysbox#g' \
    -e 's#github.com/pku-asal/cyberfield/internal/adapters/ansible#github.com/pku-asal/cyberfield/internal/infra/ansible#g' \
    -e 's#github.com/pku-asal/cyberfield/internal/adapters/ingress#github.com/pku-asal/cyberfield/internal/infra/ingress#g' \
    -e 's#github.com/pku-asal/cyberfield/internal/adapters/secret#github.com/pku-asal/cyberfield/internal/infra/secret#g' \
    -e 's#github.com/pku-asal/cyberfield/internal/adapters/artifact#github.com/pku-asal/cyberfield/internal/infra/artifact#g' \
    -e 's#github.com/pku-asal/cyberfield/internal/adapters/tetragon#github.com/pku-asal/cyberfield/internal/infra/tetragon#g' \
    -e 's#github.com/pku-asal/cyberfield/internal/adapters/rollout#github.com/pku-asal/cyberfield/internal/infra/tetragon#g'
```

- [ ] **Step 4: Verify and commit.**

```bash
go build ./... && go test ./...
git add -A internal/adapters internal/infra internal cmd tests
git commit -m "refactor: rename adapters to infra and merge tetragon adapters

Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>"
```

---

## Phase 4 — Split the PostgreSQL adapter by domain

### Task 4.1: Move postgres to infra and split by domain

**Files:** `internal/adapters/postgres` → `internal/infra/postgres/{migrations,scenario,sandbox,access,competition,initialization,observation,network,preparation,evidence,metrics}` + root `store.go`.

- [ ] **Step 1: Move migrations and root store first.**

```bash
git mv internal/adapters/postgres internal/infra/postgres
# migrations/ and embed.go stay at internal/infra/postgres/migrations; store.go stays at internal/infra/postgres/store.go
```

- [ ] **Step 2: Split non-migration, non-store files into domain sub-packages.**

```bash
cd internal/infra/postgres
mkdir -p scenario sandbox access competition initialization observation network preparation evidence metrics
git mv scenario.go scenario/scenario.go
git mv sandbox.go sandbox/sandbox.go
git mv access.go access_intent.go access_profile_request.go connection_access.go profile.go access/
git mv competition.go competition_abort.go competition_abort_queries.go competition_archive.go \
      competition_commit_verify.go competition_freeze.go competition_pilot.go competition_submission.go competition/
git mv initialization.go initialization/initialization.go
git mv observation.go observation/observation.go
git mv network.go network_allocator.go network/
git mv preparation_attempt.go preparation/preparation_attempt.go
git mv infrastructure_evidence.go preflight_evidence.go evidence/
git mv metrics.go metrics/metrics.go
```

- [ ] **Step 3: Move each `_test.go` alongside its source file.** Repeat the Step 2 pattern for every `*_test.go` (e.g. `access_test.go` → `access/`, `competition_*_test.go` → `competition/`). Leave `store_test.go` at the root for now.

- [ ] **Step 4: Rewrite the package declarations** so each sub-package is `package <name>` (e.g. `package access`), and the root stays `package postgres`.

Run: `for d in scenario sandbox access competition initialization observation network preparation evidence metrics; do sed -i "s/^package postgres$/package $d/" $d/*.go; done`

- [ ] **Step 5: Add a shared helper package for query/transaction utilities** if the sub-packages were relying on unexported helpers from the old single package. Move those helpers into `internal/infra/postgres` root (still `package postgres`) and export them, then update the sub-packages. Use `go build ./internal/infra/postgres/...` to find every undefined identifier.

- [ ] **Step 6: Verify byte-identity of migrations.**

```bash
cd internal/infra/postgres/migrations
sha256sum *.sql embed.go > /tmp/cyberfield-migrations-sha256.after
diff /tmp/cyberfield-migrations-sha256.before /tmp/cyberfield-migrations-sha256.after
```
Expected: no diff (empty output).

- [ ] **Step 7: Verify and commit.**

```bash
go build ./... && go test ./...
git add -A internal/infra internal/adapters
git commit -m "refactor: split postgres adapter by domain

Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>"
```

### Task 4.2: Split `store_test.go` under 1000 lines

**Files:** `internal/infra/postgres/store_test.go` (1691 lines) split into per-domain `*_test.go`.

- [ ] **Step 1: Split the test by domain** — extract each domain's test cases into `internal/infra/postgres/<domain>/<domain>_store_test.go`, keeping shared fixtures in the root `store_test.go` under 1000 lines.

Run: `wc -l internal/infra/postgres/store_test.go` and confirm each resulting file is `< 1000` lines.

- [ ] **Step 2: Verify.**

Run: `go test ./internal/infra/postgres/...`
Expected: PASS.

- [ ] **Step 3: Commit.**

```bash
git add -A internal/infra/postgres
git commit -m "test: split oversized postgres store test under 1000 lines

Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>"
```

---

## Phase 5 — Rewrite the architecture gate and line limits

### Task 5.1: Rewrite `tests/architecture/boundaries_test.go`

**Files:** Modify `tests/architecture/boundaries_test.go`.

- [ ] **Step 1: Replace the layer model.** Rewrite the constants and `internalPackage` to be two-segment aware (`domain/<x>`, `app/<x>`, `infra/<x>`), and replace `forbiddenLegacyDirectories` with the old package paths (`internal/catalog`, `internal/sandbox`, `internal/initialization`, `internal/access`, `internal/competition`, `internal/observation`, `internal/scenarioverify`, `internal/adapters`) that must be absent.

- [ ] **Step 2: Encode the Layer Rules** from the spec:
  - `domain/*` imports only stdlib and the allowed `domain/*` ordering (scenario→sandbox→initialization/access→competition→observation); never `app`, `transport`, `infra`, `platform`, `cmd`, `pgx`, `river`, or `os/exec`.
  - `app/*` imports `domain/*` and `app/*`; never `transport`, `infra`, `platform`, `cmd`.
  - `transport/httpapi` imports `domain/*` and `app/*`; never `infra/*`.
  - `infra/*` imports `domain/*` and its external libraries; never `transport` or `app`.
  - `pgx` only under `infra/postgres` and `testkit`; `river` only under `infra/river`; `os/exec` only under `infra/ansible` and `infra/ingress/agent`.
  - `infra/ingress/agent` never imports competition.

- [ ] **Step 3: Add the test-file line cap.** In `TestProductionGoFilesStayBelowHardLimit`, remove the `_test.go` exclusion and instead enforce two thresholds: `<= 700` for non-test files, `<= 1000` for test files.

- [ ] **Step 4: Verify the gate passes.**

Run: `go test ./tests/architecture/... -v`
Expected: PASS.

- [ ] **Step 5: Commit.**

```bash
git add -A tests/architecture
git commit -m "test: rewrite architecture gate for layered monorepo

Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>"
```

---

## Phase 6 — Deployment retirement and documentation

### Task 6.1: Retire the single-host runtime

**Files:** Delete `scripts/single-host/`; modify `Makefile`, `README.md`, `docs/operations/single-host.md`.

- [ ] **Step 1: Remove the single-host scripts and their tests.**

```bash
git rm -r scripts/single-host
```

- [ ] **Step 2: Remove `single-host-*` targets from `Makefile`** and drop them from any gate target that referenced them (`single-host-check/up/status/stop/verify/milestone/destroy`).

- [ ] **Step 3: Remove `docs/operations/single-host.md`.**

```bash
git rm docs/operations/single-host.md
```

- [ ] **Step 4: Update `README.md`** — replace the opening line "Production-oriented single-host deployment is documented in production-compose.md" with "Deployment is Docker Compose; see docs/operations/production-compose.md".

- [ ] **Step 5: Verify the shell syntax of remaining scripts still passes** (the gates check `sh -n`).

Run: `sh -n scripts/cyberfield-up.sh scripts/cyberfield-down.sh scripts/cyberfield-status.sh scripts/compose/*.sh scripts/pilot/*.sh`
Expected: no errors.

- [ ] **Step 6: Commit.**

```bash
git add -A scripts/single-host Makefile README.md docs/operations/single-host.md
git commit -m "chore: retire single-host runtime in favor of compose

Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>"
```

### Task 6.2: Curate documentation

**Files:** rewrite `docs/architecture/modules.md`, `docs/architecture/dependencies.md`; delete scratch docs and executed plans.

- [ ] **Step 1: Rewrite `docs/architecture/modules.md`** to document the five layers (`domain`/`app`/`transport`/`infra`/`platform`) and the top-level directories, replacing the stale `internal/core`, `internal/workflow`, `internal/adapter`, `internal/infra` description.

- [ ] **Step 2: Rewrite `docs/architecture/dependencies.md`** to match the Layer Rules enforced in Phase 5.

- [ ] **Step 3: Curate `docs/superpowers/`**:
```bash
git rm -r docs/superpowers/plans
# In docs/superpowers/specs, keep only production-architecture-design.md,
# domain-oriented-restructure-design.md, and this restructure design; remove the rest.
```
(Keep this plan file until execution is complete; delete it last.)

- [ ] **Step 4: Remove scratch docs.**

```bash
git rm docs/discussion.md docs/problems.md
```

- [ ] **Step 5: Verify docs have no dangling links.**

Run: `grep -rn 'internal/catalog\|internal/adapters\|scripts/single-host\|packages/\|api/openapi' docs/ --include='*.md' | grep -v docs/superpowers`
Expected: empty (fix any remaining references).

- [ ] **Step 6: Commit.**

```bash
git add -A docs
git commit -m "docs: rewrite architecture docs and curate superpowers

Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>"
```

---

## Final Verification

- [ ] **Run the full gate:** `make release-gate` (after removing single-host targets) and `make pilot-gate`.
- [ ] **Run the Python plugin tests** at the new path: `python3 -m pytest ansible-plugin/tests -q`.
- [ ] **Run the web tests** (unaffected): `make web-test`.
- [ ] **Confirm migrations byte-identity** one final time via the `/tmp/cyberfield-migrations-sha256.*` diff (empty).
- [ ] **Confirm `git status`** shows no stray `internal/adapters`, `internal/catalog`, `internal/sandbox`, `internal/access`, `internal/competition`, `internal/initialization`, `internal/observation`, `internal/scenarioverify`, or `scripts/single-host` directories remain.

---

## Self-Review Notes

- **Spec coverage:** every spec section maps to a phase — top-level (P1), five-layer internal (P2), postgres split (P4), deployment (P6.1), docs (P6.2), line limit (P5.1 step 3), domain alignment (P2.1–2.7), adapters naming (P3), migration order (P2 order) — all present.
- **Placeholder scan:** the two genuinely uncertain spots are (a) the exact `rollout`/`tetragon` file collisions in Task 3.1 Step 2 and (b) which unexported helpers the postgres sub-packages share in Task 4.1 Step 5; both are resolved by the compiler at that step, with the resolution command inline, not deferred.
- **Type consistency:** package names stay short and identical across layers by convention (documented in the Conventions section), so later tasks reference the same `Service`/`NewService` symbols the earlier moves produced.
