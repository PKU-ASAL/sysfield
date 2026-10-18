# Match Aggregate Implementation Plan

> **For agentic workers:** Execute inline in this session. Each task has a focused red/green check before broader verification.

**Goal:** Make a Match the administrator-facing red or red-blue competition unit containing ordered Assignment environments, with authorization derived from the current Match binding.

**Architecture:** Keep existing per-Assignment `matches` and `match_seats` as immutable scoring/reset records during migration. `match_groups` becomes the administrator-facing aggregate, with one red team for offensive and one fixed red-blue pairing for adversarial. Environment operations stay Assignment-scoped. Published migrations remain append-only.

**Tech Stack:** Go, PostgreSQL/pgx, OpenAPI, React/Vite, Playwright.

## Global Constraints

- Existing scores, reset requests, leases, observations, and archive cursors remain valid.
- Blue observation rights are checked against the current aggregate and the exact child Assignment on every request.
- No adversarial group may contain environments with different blue seats.
- Do not alter the unrelated `docs/campaign.md` or the `dev` worktree.

### Task 1: Close the Existing Authorization Gap

**Files:** `internal/adapter/postgres/matches.go`, `cmd/cyberfield-gateway/handler.go`, `internal/adapter/postgres/shared_match_create_test.go`, `cmd/cyberfield-gateway/handler_test.go`.

- [ ] Add a failing integration test: a second scenario for one red group with a different blue team is rejected atomically.
- [ ] Add a failing gateway test: a child Assignment not present in the selected aggregate cannot inherit its blue grant.
- [ ] Reject inconsistent blue seats in the repository transaction and fail closed on missing aggregate membership.
- [ ] Run focused tests, then commit the safety fix.

### Task 2: Pair-Aware Aggregate Identity

**Files:** `migrations/016_match_pairing.sql`, `internal/core/campaign/assignment.go`, `internal/adapter/postgres/campaign_store.go`, `internal/adapter/postgres/matches.go`, `internal/adapter/postgres/observations.go`, `cmd/cyberfield-gateway/handler.go`, `internal/adapter/postgres/migrate.go`.

- [ ] Add tests for offensive red identity and adversarial red-blue identity; different blue teams must yield different aggregate IDs.
- [ ] Append a migration allowing multiple adversarial pair aggregates per red team while retaining historical rows and uniqueness for each pairing.
- [ ] Stop precreating empty adversarial aggregates when teams are imported.
- [ ] Resolve observation tenant and gateway authorization through `match_group_environments`, never by deriving a red-only group ID.
- [ ] Verify migration and database integration on disposable PostgreSQL, then commit.

### Task 3: Match Creation Contract and Scripts

**Files:** `internal/app/buildcampaign/build.go`, `internal/adapter/httpapi/match_create.go`, `internal/adapter/httpapi/match_groups.go`, `internal/adapter/postgres/matches.go`, `api/cyberfield.v1.yaml`, `scripts/campaign.py`, `scripts/lib.py`.

- [ ] Add focused tests for atomic creation of a fixed pairing and ordered scenario environments.
- [ ] Add aggregate creation and scenario assignment endpoints; route registration must be literal and OpenAPI must match.
- [ ] Create offensive roster environments in scenario order after team import; adversarial pairing creation chooses its scenario set once.
- [ ] Preserve old per-Assignment pairing rows for scoring/reset while new writes use one aggregate per intended pairing.
- [ ] Update CLI consumers and contract tests, then commit.

### Task 4: Replace the Administrator Page

**Files:** `web/src/features/participants/pages.tsx`, `web/src/types.ts`, `web/src/features/dashboards/pages.tsx`, `web/tests/participant-focus.spec.ts`.

- [ ] Add browser tests for offensive auto-created Match, adversarial fixed pairing, empty/loading/error states, and environment links.
- [ ] Replace the duplicate overview/list with one Match inventory and an environment detail view.
- [ ] Use mode-specific creation controls; never expose per-environment blue selection.
- [ ] Check responsive layout, TypeScript, formatting, browser tests, then commit.

### Task 5: Cross-Module Verification

**Files:** `docs/competition.md`, `docs/architecture.md`, `docs/operations.md` and focused test files touched above.

- [ ] Run `make build`, `make check`, `go test ./... -count=1`, `make test-db`, and Python unit/contract tests.
- [ ] Verify adversarial A/B and A/C have isolated tenants and no cross-Match export, including cursor continuation.
- [ ] Verify old awards and reset requests still resolve their immutable per-Assignment seat records.
- [ ] Update current documentation, review diff, and commit.
