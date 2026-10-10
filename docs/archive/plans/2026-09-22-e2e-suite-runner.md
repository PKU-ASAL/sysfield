# Unified E2E Suite Runner Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use inline execution with the approved design and verify each task before moving to the next.

**Goal:** Add a single `make test SUITE=...` selector, rename the isolated suite to `e2e-allinone`, and add a restricted `e2e-live` client that drives the same competition flow with a Service Account.

**Architecture:** Keep `CompetitionFlow` as the only competition orchestrator. `e2e-allinone` supplies the existing OAuth-backed admin client; `e2e-live` supplies an HTTP Bearer client. Add one `e2e:run` service scope, restrict it to service subject `e2e-runner` and `e2e-*` campaign IDs, and expose campaign-scoped scoreboard reads so the service cannot enumerate unrelated competitions.

**Tech Stack:** GNU Make, Python 3/pytest, existing stdlib HTTP harness, Go HTTP API, PostgreSQL migrations.

## Global Constraints

- `make test` remains local-only by default and must not connect to a user-provided platform.
- `e2e-allinone` and `e2e-live` share the existing `CompetitionFlow`.
- `e2e-live` requires explicit `E2E_BASE_URL` and `E2E_TOKEN_FILE`.
- Service credentials remain opaque Bearer tokens; logs and artifacts must not contain secrets.
- The old suite names `e2e-platform` and `e2e-deployed` are not public aliases.

---

### Task 1: Make suite selection explicit

**Files:**
- Modify: `Makefile`
- Rename: `tests/e2e/test_platform.py` to `tests/e2e/test_allinone.py`
- Modify: `tests/e2e/test_allinone.py`
- Modify: `tests/e2e/README.md`
- Modify: `.github/workflows/*` references if present
- Test: `tests/python/test_make_suites.py`

- [ ] Write tests that assert `make -n test SUITE=unit`, `make -n test SUITE=e2e-allinone`, `make -n test SUITE=e2e-live`, and `make -n test SUITE=all` select the expected pytest/Go commands, while an unknown suite exits non-zero and lists legal values.
- [ ] Run the selector tests and observe failure because `Makefile` currently has one fixed `test` dependency and the old `e2e-platform` name.
- [ ] Add a Make conditional dispatch table. Keep the no-`SUITE` default as `test-unit test-db test-module`; map `all` to local suites plus `e2e-allinone`; map `e2e-allinone`, `e2e-live`, and `e2e-dsh` to their dedicated pytest targets.
- [ ] Rename the test module and update docstrings, target names, help text, and references from `e2e-platform` to `e2e-allinone`.
- [ ] Run selector tests and `python3 -m pytest tests/e2e/unit -q`.
- [ ] Commit `test: add explicit suite selector`.

### Task 2: Add a reusable Bearer AdminClient and live test entrypoint

**Files:**
- Modify: `tests/e2e/harness/api.py`
- Create: `tests/e2e/harness/live.py`
- Create: `tests/e2e/test_live.py`
- Modify: `tests/e2e/harness/campaign.py`
- Test: `tests/e2e/unit/test_live_client.py`

- [ ] Write unit tests for reading `E2E_TOKEN_FILE`, rejecting missing/empty files, rejecting non-HTTP(S) URLs, and attaching `Authorization: Bearer ...` without cookies or CSRF headers.
- [ ] Run the tests and observe failure because `APIClient` has no bearer mode or live configuration loader.
- [ ] Extend `APIClient` with an optional bearer token used by all requests; preserve cookie/CSRF behavior for existing clients.
- [ ] Implement `LiveAdminSession` that validates `E2E_BASE_URL` and `E2E_TOKEN_FILE`, reads the token once with restrictive error handling, and returns a bearer `APIClient`.
- [ ] Make the shared flow use campaign-scoped scoreboard/history endpoints and campaign detail cleanup polling.
- [ ] Add `test_live.py` that runs the same reference contestant flow against the supplied endpoint and fails clearly when required environment is absent.
- [ ] Run unit tests and the existing harness unit suite.
- [ ] Commit `test: add deployed endpoint e2e client`.

### Task 3: Permit only the restricted e2e-runner service

**Files:**
- Modify: `internal/app/authorization/policy.go`
- Modify: `internal/adapter/postgres/api_credentials.go`
- Modify: `internal/adapter/httpapi/auth.go`
- Modify: `internal/adapter/httpapi/server.go`
- Modify: `internal/adapter/httpapi/build.go`
- Modify: `internal/adapter/httpapi/admin.go`
- Modify: `internal/adapter/httpapi/dashboard.go`
- Modify: `internal/adapter/httpapi/handlers.go`
- Test: `internal/app/authorization/policy_test.go`
- Test: `internal/adapter/httpapi/security_test.go`
- Test: `internal/adapter/postgres/security_test.go`

- [ ] Write policy tests for `identity.Service{SubjectID:"e2e-runner", Scopes:["e2e:run"]}` allowing only the e2e operator action, rejecting non-e2e service subjects, and rejecting non-`e2e-*` campaign bounds.
- [ ] Run policy tests and observe failure because `e2e:run` is not defined and admin routes require `IsAdmin()`.
- [ ] Add `E2ERun = "e2e:run"` and a small `isE2ERunner`/`requireCampaignOperator` helper. It must accept normal admins unchanged, but accept services only when subject is `e2e-runner`, scope contains `e2e:run`, and any campaign path starts with `e2e-`.
- [ ] Validate build request campaign IDs before committing them; reject service-created non-`e2e-*` IDs. Keep scenario publishing gated by `scenario:publish`.
- [ ] Allow only `e2e:run` and `scenario:publish` service scopes for the reserved `e2e-runner` subject in the credential repository.
- [ ] Replace management routes used by `CompetitionFlow` with the operator wrapper, while leaving user/admin-only routes unchanged.
- [ ] Add campaign-scoped scoreboard and history routes; keep global scoreboard routes admin-only. Add cleanup state to the campaign detail projection used by live polling.
- [ ] Run Go authorization, HTTP security, and credential tests.
- [ ] Commit `feat: add restricted e2e runner service access`.

### Task 4: Verify end to end and document commands

**Files:**
- Modify: `tests/e2e/README.md`
- Modify: `docs/reference/api-security.md` if the service scope contract needs recording
- Modify: `Makefile`

- [ ] Run `make test SUITE=unit`, `make test SUITE=contract`, and the E2E harness unit tests.
- [ ] Run `make -n test SUITE=e2e-allinone` and confirm it invokes `tests/e2e/test_allinone.py`.
- [ ] Run `make -n test SUITE=e2e-live` without configuration and confirm it fails before any HTTP request with the required variable names.
- [ ] Run the isolated full flow when Docker, Sysbox, and WireGuard are available.
- [ ] Review the diff for old suite names, secret logging, implicit CI detection, and unscoped service routes.
- [ ] Commit `docs: document unified e2e test commands`.
