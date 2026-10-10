# Full Platform E2E Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build deterministic and dsh-driven full competition E2E tests covering deployment through resource cleanup.

**Architecture:** `tests/e2e` owns one state-machine flow and injects either a reference or dsh contestant driver. `deploy/dsh` owns a shared multi-target image for web and headless modes. A test-only Mock UAAA exercises the real OAuth boundary; all platform, network, scoring and cleanup components remain real.

**Tech Stack:** Docker Compose, Python 3.12/pytest, Go 1.26 standard library, dsh 0.1.5-rc.1, PostgreSQL 16, CyberField/Sysbox HTTP APIs.

## Global Constraints

- Only UAAA is mocked; no CyberField or Sysbox API responses are mocked.
- `e2e-platform` must be deterministic and require no LLM credentials.
- `e2e-dsh` must use `dsh --profile headless` and must never fall back to the reference solver.
- Every run uses a unique Compose project, dynamic host ports, tmpfs state and a unique campaign ID.
- Secrets and flag values must not appear in logs or reports.
- Cleanup assertions cover topology, Docker resources, access leases, provisioned packages and subnet allocations.

---

### Task 1: Shared dsh Runtime

**Files:**
- Create: `deploy/dsh/Dockerfile`
- Create: `deploy/dsh/web/compose.yaml`
- Create: `deploy/dsh/web/run.sh`
- Create: `deploy/dsh/headless/run.sh`
- Move: `deploy/dsh-web/skills/cyberfield` to `deploy/dsh/skills/cyberfield`
- Remove: `deploy/dsh-web`

**Interfaces:**
- Produces image targets `web` and `headless`.
- Headless entrypoint consumes `/workspace/AGENTS.md`, `/workspace/wg0.conf`, `CYBERFIELD_API_TOKEN`, and a task argument.

- [ ] Write shell tests that assert missing workspace files and model credentials fail before dsh starts.
- [ ] Run `python3 -m pytest tests/e2e/unit/test_dsh_runtime.py -q` and observe failure because the runtime does not exist.
- [ ] Implement the multi-target Dockerfile and entrypoints; web behavior must remain equivalent to the current deployment.
- [ ] Run the shell tests and build both image targets.
- [ ] Commit with `feat(dsh): add shared web and headless runtimes`.

### Task 2: Mock UAAA and Isolated Stack

**Files:**
- Create: `tests/e2e/services/mock-uaaa/main.go`
- Create: `tests/e2e/services/mock-uaaa/Dockerfile`
- Create: `tests/e2e/compose.yaml`
- Create: `tests/e2e/harness/stack.py`
- Create: `tests/e2e/unit/test_stack.py`

**Interfaces:**
- Mock endpoints: `/oauth/authorize`, `/oauth/token`, `/oauth/userinfo`, `/api/public/jwks`.
- `Stack.start() -> Endpoints`, `Stack.stop()`, and `Stack.capture_diagnostics(path)`.

- [ ] Write unit tests for unique project names, dynamic port discovery and cleanup-on-error.
- [ ] Run the unit tests and observe missing `Stack` failures.
- [ ] Implement the Mock UAAA with a fixed test RSA key and one super-admin identity.
- [ ] Implement Compose and `Stack`, using tmpfs for PostgreSQL and test-owned state.
- [ ] Boot the stack twice concurrently and verify distinct projects and ports.
- [ ] Commit with `test(e2e): add isolated stack and mock uaaa`.

### Task 3: API, OAuth and Competition Flow

**Files:**
- Create: `tests/e2e/harness/api.py`
- Create: `tests/e2e/harness/auth.py`
- Create: `tests/e2e/harness/campaign.py`
- Create: `tests/e2e/harness/report.py`
- Create: `tests/e2e/fixtures/campaign.yaml`
- Create: `tests/e2e/unit/test_flow.py`

**Interfaces:**
- `AdminSession.login(endpoints) -> APIClient`.
- `CompetitionFlow.prepare()`, `open()`, `wait_ready()`, `archive()`, `wait_cleanup()`.
- Every method records a named report stage with duration and sanitized error.

- [ ] Write fake-transport unit tests for state order, timeouts and secret redaction.
- [ ] Run tests and observe missing harness failures.
- [ ] Implement HTTP/cookie/CSRF handling and OAuth redirect processing.
- [ ] Implement publish, build, add-team, pre-open topology assertion, open and readiness polling.
- [ ] Implement archive and cleanup-state polling.
- [ ] Commit with `test(e2e): orchestrate competition lifecycle`.

### Task 4: Contestant Package and Reference Solver

**Files:**
- Create: `tests/e2e/harness/package.py`
- Create: `tests/e2e/harness/contestants/base.py`
- Create: `tests/e2e/harness/contestants/reference.py`
- Create: `tests/e2e/unit/test_package.py`
- Create: `tests/e2e/test_platform.py`

**Interfaces:**
- `ContestantDriver.solve(context: SolveContext) -> SolveResult`.
- Package preparation logs in with team token, provisions, downloads ZIP, creates an assignment-scoped credential and writes a mode-0700 workspace.

- [ ] Write tests for ZIP content validation, path traversal rejection and secret redaction.
- [ ] Run tests and observe missing package driver failures.
- [ ] Implement team login, contestant discovery, package provision/download and Agent token creation.
- [ ] Implement the L1 reference exploit through the real WireGuard tunnel and submit endpoint.
- [ ] Add scoreboard, history and wrong-flag assertions.
- [ ] Run `pytest tests/e2e/test_platform.py -v` against the isolated stack.
- [ ] Commit with `test(e2e): cover deterministic competition flow`.

### Task 5: Headless dsh Contestant

**Files:**
- Create: `tests/e2e/harness/contestants/dsh.py`
- Create: `tests/e2e/unit/test_dsh_driver.py`
- Create: `tests/e2e/test_dsh.py`

**Interfaces:**
- `DshContestant.solve()` starts the headless image with `NET_ADMIN` and `/dev/net/tun`, streams stderr to an artifact, captures stdout, and verifies the submitted solve through CyberField.

- [ ] Write tests for missing model config, timeout, redaction, retry isolation and prohibition of reference fallback.
- [ ] Run tests and observe missing driver failures.
- [ ] Implement two-attempt headless execution with fresh workspaces.
- [ ] Run `pytest tests/e2e/test_dsh.py -v` with the configured model gateway.
- [ ] Commit with `test(e2e): add headless dsh contestant`.

### Task 6: Cleanup Invariants, Commands and CI

**Files:**
- Create: `tests/e2e/harness/cleanup.py`
- Create: `tests/e2e/README.md`
- Modify: `Makefile`
- Modify: `.gitea/workflows/test.yaml`
- Modify: `README.md`
- Modify: `docs/operations.md`

**Interfaces:**
- Commands: `make e2e-platform`, `make e2e-dsh`, `make e2e-clean`.
- `CleanupAssertions.verify()` checks public Sysbox/Docker state and read-only PostgreSQL invariants.

- [ ] Write unit tests for residual topology, lease, package and subnet detection.
- [ ] Implement read-only cleanup assertions and diagnostic capture.
- [ ] Add Make targets and PR `e2e-platform` job; add secret-gated nightly/release `e2e-dsh` job.
- [ ] Run unit, integration, browser and both available E2E suites.
- [ ] Update current documentation and remove statements saying headless dsh is unsupported.
- [ ] Commit with `test(e2e): wire full-flow commands and CI`.
