# User Enrollment Implementation Plan

> **For agentic workers:** Execute tasks inline in the `dev` worktree, test-first, with each task independently reviewable. Do not use subagents unless explicitly requested.

**Goal:** Make an approved OIDC user the sole owner of one internal team per offensive Campaign, with idempotent enrollment and predictable first activation.

**Architecture:** Keep Match, Seat, Assignment, flags, and resource journal as the current aggregate model. The new enrollment service accepts a trusted user UUID, and its PostgreSQL port owns the Campaign capacity lock, status recheck, team binding, and existing aggregate writes in one transaction. Keep adversarial pairing administrator-owned.

**Tech Stack:** Go 1.26, pgx/PostgreSQL, React 18/Vite, Playwright, Python pytest.

## Global Constraints

- Work only in the `dev` worktree. Existing competition history is not migrated into this release; do not delete a live instance or alter published migration checksums.
- Normal users never submit a team ID, student ID, red seat, blue seat, or payee during enrollment.
- One `(campaign_id, member_user_id)` row is already enforced by `campaign_teams_user_membership_unique`.
- Offensive enrollment creates one Match, its red seat, ordered Assignments, generation-zero flag digests and creation events in one transaction; runtime resources start only after explicit `open` and activation.
- Adversarial Match seats are fixed at pairing creation. Offensive observers are revocable Match grants.
- Keep existing cookie/Origin/CSRF behavior and `useResource` identity boundaries.

## Task 1: Stabilize Existing `dev` Changes

**Files:** `internal/adapter/httpapi/import_teams.go`, `internal/adapter/httpapi/import_teams_test.go`, `internal/app/buildcampaign/build.go`, `internal/adapter/postgres/campaign_store.go`, `web/src/features/participants/import-dialog.tsx`, `api/cyberfield.v1.yaml`.

- [ ] Add a failing PostgreSQL-backed test showing a repeated roster row must not issue another team token and revoke the first token.
- [ ] Return an explicit `created` result from the Campaign store under its capacity lock; make the import handler count newly created teams separately from existing teams.
- [ ] Reject duplicate student IDs in one roster during preview and import; apply the same bounded request size to both routes.
- [ ] Run the focused HTTP/PostgreSQL tests, then `make check`, `go test ./... -count=1` and browser lifecycle tests.
- [ ] Commit the session, Match authorization, roster, and independent frontend changes in separate scoped commits.

## Task 2: Fresh-Instance Upgrade Contract

**Files:** `docs/operations.md`, `docs/roadmap/participation-model.md`, `docs/campaign.md`, `tests/python/test_make_suites.py` or a focused docs test.

- [ ] Add a check showing `make backup-db` is not a complete instance backup.
- [ ] State that migration 019 requires an empty competition database; old instances remain on a compatible release and are not reset by this command path.
- [ ] Document `./cyberfield state backup` and `state verify` for complete current-instance backups; keep the `make backup-db` label explicit.
- [ ] Run docs links, Python documentation/CLI tests and `make check`.

## Task 3: Persist Account Approval

**Files:** new `migrations/020_user_approval.sql`, `internal/adapter/postgres/migrate.go`, new `internal/app/userapproval/ports.go`, new PostgreSQL store and tests, `internal/adapter/httpapi/server.go`, new HTTP handlers/tests, `api/cyberfield.v1.yaml`, `web/src/features/platform/admin-management-page.tsx`.

- [ ] Write a failing disposable-PostgreSQL test: new OIDC contestants are `pending`; admins and bootstrap super-admins are `approved`; approved contestants can become `suspended`; state changes are audited.
- [ ] Add the append-only migration and checksum. Keep role separate from approval status and use database row locks for updates.
- [ ] Add administrator endpoints for listing, approving and suspending users. Require an authenticated administrator browser session and CSRF for mutations.
- [ ] Extend platform user management with pending/approved/suspended lists and explicit approve/suspend commands.
- [ ] Add negative tests for pending/suspended enrollment and credential issuance; run `make test-db` and affected browser tests.

## Task 4: Idempotent Offensive Enrollment

**Files:** new `internal/app/joincampaign/{service,ports}.go`, `internal/app/buildcampaign/build.go`, `internal/adapter/postgres/campaign_store.go`, PostgreSQL concurrency tests, `internal/adapter/httpapi/oauth.go`, new `internal/adapter/httpapi/campaign_join.go`, `internal/adapter/httpapi/server.go`, `api/cyberfield.v1.yaml`.

- [ ] Write a failing PostgreSQL test with two simultaneous joins for the same approved UUID. Both calls return the same team and Match; there is one Campaign team and no duplicate Assignment or flag.
- [ ] Implement one user-bound JoinCampaign transaction under the Campaign capacity lock. Recheck approval, state/window and existing user membership before capacity; reuse current offensive aggregate persistence, with no caller-selected team.
- [ ] Return a stable result containing Campaign ID, enrollment state, Match ID and Assignment count. A duplicate request reports the original result.
- [ ] Make `/auth/oauth/join` delegate to the same use case for its compatibility access-code path; add `POST /v1/campaigns/{campaign_id}/join` with no body.
- [ ] Add tests for full capacity, closed campaign, suspended user, a transaction failure after Match insertion, and route/OpenAPI parity.

## Task 5: Initial Events and Activation

**Files:** `internal/adapter/postgres/campaign_store.go`, `internal/adapter/postgres/matches.go`, focused event tests, `internal/adapter/httpapi/oauth.go`, `internal/adapter/httpapi/team_auth.go`, `internal/app/activate/service.go` or a narrow shared activation use case.

- [ ] Add a failing database test: every new Assignment has exactly one generation-zero creation event in the same transaction as its flag instances; forced event insertion failure rolls back the entire enrollment or pairing.
- [ ] Append the event transactionally in both offensive AddTeam and adversarial CreatePairing without claiming that runtime resources already exist.
- [ ] Add a failing OIDC HTTP test showing first selection of an open offensive Campaign activates up to `max_active_per_team`, in scenario order, without changing generation or extending an already active deadline.
- [ ] Reuse the existing activation use case for OIDC and team-token entry; keep committed Campaign environments inactive.
- [ ] Run focused tests, `go test -race` for new concurrent execution, `make test-db`, and relevant browser tests.

## Task 6: Contestant Campaign Hall

**Files:** `internal/app/campaignquery/ports.go`, `internal/adapter/postgres/campaign_queries.go`, new contestant HTTP handler, `api/cyberfield.v1.yaml`, `web/src/features/contestant/pages.tsx` or a separate campaign-hall page, `web/src/app/ContestantApp.tsx`, Playwright tests.

- [ ] Add a failing browser test for pending, available, joined, closed and failed-list states; a stale request for an old user/Campaign must not replace the current list.
- [ ] Add a contestant-safe Campaign listing endpoint with eligibility and own enrollment status; do not expose other teams or internal Match IDs in the hall response.
- [ ] Render a single Join command for eligible Campaigns. Successful join refreshes the session/membership and navigates to existing challenges.
- [ ] Keep admin roster/Match repair controls in admin pages only. Ordinary contestants must not see create-team, join-team or seat-binding actions.
- [ ] Run full browser tests, OpenAPI route parity, `make check`, `make build`, Go and Python suites.
