# Explicit Scenario Visibility Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace implicit legacy scenario visibility with an explicit, fail-closed policy for network, assignment detail, observation references, generation listings, live streams and exports.

**Architecture:** Scenario revisions declare `contestant_view` (`full` or `entry-only`) and `contestant_observation` (`assignment` or `admin-only`) in metadata. The pure scenario package parses and validates both fields; application and adapter layers resolve the policy from the current assignment revision and enforce it on every read and continuation. Existing scenarios migrate to explicit `full`/`assignment`, while manufacturing remains `entry-only`.

**Tech Stack:** Go 1.26, PostgreSQL-backed scenario metadata, HTTP API, observation gateway, YAML scenario bundles, OpenAPI, Go and Python tests.

## Global Constraints

- Missing or unknown visibility fields are publish-time errors; runtime parsing errors fail closed.
- No `legacy` policy value or implicit default remains for current scenario bundles.
- Match, Assignment and generation authorization is rechecked for every observation query, export chunk and continuation.
- `entry-only` grants only declared IPv4 entry-node `/32` destinations and never widens to a subnet.
- `admin-only` applies to observation references, generations, live streams and exports.
- Existing scenario bundles preserve their effective behavior by declaring `full` and `assignment` explicitly.
- Update OpenAPI, scenario authoring docs and consumer tests for the new metadata contract.
- Do not modify the untracked observation retention roadmap in this phase.

---

### Task 1: Make the visibility policy explicit and fail closed

**Files:**

- Modify: `internal/core/scenario/visibility.go`
- Test: `internal/core/scenario/visibility_test.go`

**Interfaces:**

- Produces `ParseVisibility(metadata map[string]string) (Visibility, error)` with explicit `Full`, `EntryOnly`, `AssignmentObservation` and `AdminOnlyObservation` semantics.
- Removes `Visibility.Legacy`; callers must handle parser errors.

- [ ] Add failing tests for missing `contestant_view`, missing `contestant_observation`, `legacy`, empty values, unknown values, duplicate entry nodes and valid `full`/`entry-only` combinations.
- [ ] Run `go test ./internal/core/scenario -count=1` and confirm the new tests fail before implementation.
- [ ] Change the parser to require both fields, accept only `full`/`entry-only` and `assignment`/`admin-only`, and validate entry nodes for `entry-only`.
- [ ] Keep `EntryOnlyAddresses` restricted to declared IPv4 nodes and return no addresses when none match.
- [ ] Run `go test ./internal/core/scenario -count=1` and confirm PASS.
- [ ] Commit as `feat: require explicit scenario visibility policy`.

### Task 2: Validate policy during scenario publication

**Files:**

- Modify: `internal/app/scenariopublish/` or the existing scenario publish use case identified by `rg "ParseMetadata|PublishScenario|metadata" internal/app internal/adapter`
- Modify: `internal/adapter/httpapi/` scenario publish handler and tests
- Test: focused scenario publish tests

**Interfaces:**

- Consumes `scenario.ParseVisibility` from Task 1 before a revision is committed.
- Produces a publish error for missing, legacy or malformed visibility metadata.

- [ ] Locate the existing publish validation path and add a failing test for a bundle with no visibility fields.
- [ ] Add failing tests for `contestant_view: legacy` and unknown observation policies.
- [ ] Call `ParseVisibility` before storing the revision or publishing its digest; do not rewrite invalid metadata.
- [ ] Return a stable client error for invalid metadata and preserve the existing scenario transaction semantics.
- [ ] Run the focused publish tests and the relevant HTTP contract tests.
- [ ] Commit as `feat: validate visibility policy on scenario publish`.

### Task 3: Migrate all current scenario bundles

**Files:**

- Modify: all 18 `campaigns/scenarios/*/metadata.yaml` files
- Modify: `docs/scenarios.md`
- Test: `tests/python/test_scenario_visibility_contract.py`

**Interfaces:**

- Every current bundle contains explicit `contestant_view` and `contestant_observation` fields.
- Existing non-manufacturing bundles use `full` and `assignment`; `L3-manufacturing-prod` retains `entry-only` and explicitly chooses its observation policy.

- [ ] Add a Python contract test that enumerates every current metadata file and rejects missing or legacy values.
- [ ] Run the new test and confirm it fails on the existing bundles.
- [ ] Add explicit metadata to each bundle without changing its effective network or observation behavior.
- [ ] Document the four allowed values and migration rule in `docs/scenarios.md`.
- [ ] Run `python3 -m pytest tests/python/test_scenario_visibility_contract.py -q`.
- [ ] Commit as `docs: declare visibility policy for all scenarios`.

### Task 4: Enforce policy in assignment detail and reference APIs

**Files:**

- Modify: `internal/adapter/httpapi/handlers.go`
- Modify: `internal/adapter/httpapi/server.go` if a shared authorization wrapper is needed
- Test: `internal/adapter/httpapi/*visibility*_test.go` or the existing assignment/observation handler tests

**Interfaces:**

- Assignment reads resolve the current revision policy and never ignore parser errors.
- `full` exposes the existing assignment detail; `entry-only` filters nodes, conditions and events for non-admins.
- `admin-only` returns `403` for non-admin observation reference and generation requests.

- [ ] Add failing tests for malformed policy fail-closed behavior and full/entry-only assignment projections.
- [ ] Add failing tests for ordinary and admin users reading observation references and generations under `admin-only`.
- [ ] Centralize revision policy lookup so assignment detail and observation handlers use the same parser and error mapping.
- [ ] Enforce `admin-only` before database reads; do not return successful empty results.
- [ ] Run `go test ./internal/adapter/httpapi -count=1`.
- [ ] Commit as `feat: enforce visibility policy in assignment APIs`.

### Task 5: Enforce policy in gateway stream and export paths

**Files:**

- Modify: `cmd/cyberfield-gateway/handler.go`
- Modify: `cmd/cyberfield-gateway/pages.go`
- Modify: `cmd/cyberfield-gateway/export_http.go` or the current export handler file
- Test: `cmd/cyberfield-gateway/*test.go`

**Interfaces:**

- Gateway requests resolve the assignment revision policy before contacting Loki or the archive reader.
- Every continuation reauthorizes the current assignment, generation and observation policy.

- [ ] Add failing tests proving `admin-only` blocks stream and export before any upstream call.
- [ ] Add a continuation test where policy changes between chunks and the next chunk is rejected.
- [ ] Add a test proving `full` and `assignment` preserve existing authorized behavior.
- [ ] Implement a narrow policy reader port or reuse the existing assignment reader without importing adapters into app code.
- [ ] Run `go test ./cmd/cyberfield-gateway -count=1` and `go test -race ./cmd/cyberfield-gateway`.
- [ ] Commit as `feat: enforce visibility policy in observation gateway`.

### Task 6: Update contracts and run the phase gate

**Files:**

- Modify: `api/cyberfield.v1.yaml`
- Modify: `docs/architecture.md`
- Modify: `docs/operations.md` if operator behavior changes
- Test: contract and documentation link tests

**Interfaces:**

- API and documentation define explicit visibility values, fail-closed behavior and admin-only observation responses.

- [ ] Document the metadata schema and `403` behavior for admin-only observation reads.
- [ ] Update consumer contract tests for the new response and error behavior.
- [ ] Run `make check` with a writable `GOCACHE`, `go test ./... -count=1`, `python3 -m pytest tests/python tests/e2e/unit -q`.
- [ ] Review the complete diff for accidental changes to Match authorization, assignment ownership or observation cursor semantics.
- [ ] Commit as `docs: document explicit scenario visibility contract`.

## Phase Gate

The phase is complete only when all current scenario bundles publish with explicit visibility metadata, malformed policies cannot expose data, `admin-only` blocks every observation path for non-admins, and the focused plus repository checks pass. Only then start the separate participation-model implementation plan.

## Execution checkpoint

Implemented explicit parsing, all 18 source bundle declarations, publish-time validation, Assignment detail filtering, reference/generation authorization, gateway per-request policy validation and Grafana whole-Match policy validation. Manufacturing preserves `entry-only + assignment`; fixture credentials remain permitted by explicit user instruction.

The gateway resolves visibility through `AssignmentRepository.GetVisibility(context.Context, string) (scenario.Visibility, error)` from the immutable revision; HTTP resolves the same parser through its scenario catalog. No database migration or modification of published revisions is performed. Old revisions without policy require republishing for new competitions; active old instances must finish on a compatible release.

Validation: full Go suite, focused race suite, `make check` and disposable PostgreSQL `make test-db` passed. Python: 402 passed, 3 skipped; one existing deployment parity test fails because the gateway declares `cap_add: [CHOWN]`. Normal build cannot obtain VCS status in this environment; a build without VCS stamping is checked separately. Real runtime acceptance has not run.

Remaining phase gate: resolve the pre-existing gateway capability/ownership deployment contract before proceeding to participation implementation. No claim that the entire multi-phase roadmap is complete.

Follow-up: gateway now creates artifacts as `0:10001` with all capabilities dropped. The deployment parity failure is repaired and isolated-container ownership verification passed. The remaining build environment limitation is VCS stamping.
