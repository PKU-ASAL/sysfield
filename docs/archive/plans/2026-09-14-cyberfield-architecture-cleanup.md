# CyberField Architecture Cleanup Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Establish a single OAuth browser surface, clear domain boundaries, and independently testable lifecycle/provisioning/repository components.

**Architecture:** Preserve the core/app/adapter layering. First checkpoint current work, then remove duplicate frontend routes and legacy browser auth, centralize campaign lifecycle, split HTTP ports by feature, separate provisioning from package reads, consolidate PostgreSQL repositories, and finish with bundle/docs/test cleanup.

**Tech Stack:** Go 1.26, PostgreSQL/pgx, React 18, Vite, shadcn Base UI, TypeScript, Playwright.

## Global Constraints

- OAuth session is the only browser authentication mechanism.
- CTFd captain credentials remain backend-internal only.
- Campaign state transitions must go through one application-level lifecycle service.
- Package generation is an explicit provisioning operation; package download is a read operation.
- Every step keeps Go tests and frontend build green.

---

### Task 1: Checkpoint current work

- [ ] Run `go test ./...` and `cd web && npm run build`.
- [ ] Add all current source, migrations, docs, and tests; exclude `.env`, `web/node_modules`, and test artifacts.
- [ ] Commit as `chore: checkpoint pre-cleanup implementation`.

### Task 2: Remove duplicate frontend pages and old browser auth

- [ ] Route only `web/src/features` pages from `AdminApp.tsx` and `ContestantApp.tsx`.
- [ ] Delete unused `views/detail.tsx`, `views/contestant.tsx`, `views/workspace.tsx`, and `views/campaigns.tsx` after reference scan.
- [ ] Remove localStorage token helpers, password login forms, `/v1/admin/tokens` UI, and contestant bearer UI.
- [ ] Keep backend CTFd captain token storage isolated from browser auth.
- [ ] Add browser tests proving unauthenticated users reach OAuth and no legacy token form renders.

### Task 3: Centralize campaign lifecycle

- [ ] Create an application lifecycle service with `Open`, `Archive`, and `Expire` methods.
- [ ] Move expiry selection into the service and keep PostgreSQL as CAS persistence only.
- [ ] Run one worker for lifecycle expiry and reconcile cleanup.
- [ ] Add tests for open, closed, committed-expired, concurrent CAS, and idempotent archive.

### Task 4: Split HTTP ports

- [ ] Extract feature ports from `httpapi.Server` into campaign, identity, participant, access, dashboard, and assignment interfaces.
- [ ] Keep handler files dependent on the smallest interface they use.
- [ ] Build a single runtime wiring object in `cmd/cyberfieldd`.
- [ ] Add compile-time assertions and handler contract tests per feature.

### Task 5: Separate provisioning from package reads

- [ ] Add `POST /v1/assignments/{id}/provision` for CTFd challenge/captain/access preparation.
- [ ] Make package generation use persisted provisioning state and avoid CTFd side effects on repeated reads.
- [ ] Keep `GET /v1/assignments/{id}/package` and download content deterministic.
- [ ] Add retry, idempotency, and failure-state tests.

### Task 6: Consolidate PostgreSQL repositories

- [ ] Group campaign and assignment operations behind domain repositories while retaining transaction boundaries.
- [ ] Share error mapping and transaction helpers.
- [ ] Remove duplicate campaign reads and overlapping store interfaces.
- [ ] Preserve migration checksums and integration coverage.

### Task 7: Bundle, docs, and test cleanup

- [ ] Analyze bundle after duplicate pages are deleted; keep charts/table code split.
- [ ] Move stale design proposals to `docs/archive` and update current architecture/auth docs.
- [ ] Split browser tests into auth, navigation, dashboard, lifecycle, and package suites.
- [ ] Add stable preview-build test command and remove generated test artifacts from the working tree.
- [ ] Run `go vet ./...`, `go test ./...`, frontend build, and complete Playwright suite.
