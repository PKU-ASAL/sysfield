# sysfield monorepo migration validation

## Implemented boundary

- Three independent Vite apps: website (`/`), benchmark (`/benchmark/`), match (`/match/`). Public sites have no AuthProvider or private competition API dependency.
- Shared UI primitives, visual tokens, and public site shell are workspace packages. Match owns authentication and the competition API client; no unnecessary shared authentication package was introduced.
- Match Go module, API specifications, migrations, architecture and contract tests moved intact into `services/match`.
- Root Go module retains scenario build inputs and E2E helper programs. `go.work` includes the root and match modules; `make test-unit` is the canonical service test entry.
- Root pnpm lockfile and pinned pnpm 10.20.0; deployment builds three independent artifacts and nginx routes them on one origin.
- Legacy browser routes redirect to match/benchmark. Server auth and API endpoints keep their existing paths. Runtime database, Compose, credential and archive identities are unchanged.
- Benchmark schema and offline reviewed-JSON publisher are implemented; no live match export integration or fabricated benchmark results.

## Validation completed

- Original baseline: Go tests pass; Python 484 passed, 3 skipped; portal/environment browser 27 passed.
- Migrated Go service: `go test ./... -count=1` passes, including architecture and API route parity tests. PostgreSQL tests without an explicit URL are not counted as integration validation.
- `make test-db`: disposable test-project PostgreSQL integration passes; container cleanup uses the existing target. No production database was used.
- Migrated Python: 484 passed, 3 skipped.
- Match production-preview browser suite: 286 passed. OAuth compatibility correction subsequently verified by 16 focused tests.
- Public app and environment browser tests: 22 passed.
- Sensor source-path and proxy/deploy focused regression tests: 16 passed.
- All historical migration source files compared against baseline, zero byte differences.
- Root build, lint, type and documentation checks executed. In this environment `/tmp/.git` is injected read-only and Go attempts to stamp that directory; `GOFLAGS=-buildvcs=false` was used only for local build validation, not added to project configuration.
- Benchmark schema and immutable-publish tests: 4 passed.

## Explicit release limits

- No live Docker/Sysbox/WireGuard/Tetragon E2E run: an isolated idle host and verified Sysbox image were not established for this migration.
- nginx configuration syntax passes in a disposable network-disabled official nginx container. The full frontend multi-stage image and live upstream routes have not been validated; artifact-preview tests and proxy parity checks do not replace staging deployment.
- Remote repository rename, module-path rename and runtime identity rename are separate release operations. Legacy module path and runtime service names remain intentionally compatible.
- Website currently presents an explicit unpublished competition-announcement state; authenticated competition discovery belongs to match. No public current-event data was invented.
- Review generated static routes and production proxy configuration in staging before deployment. Branch integration is not deployment approval.

## Follow-up release work

1. Verify frontend image build and nginx routing on staging, including raw asset 404s and all legacy auth return paths.
2. Run serial real-environment E2E on the designated isolated runner.
3. Agree the final remote repository location before changing Go module imports and release image namespaces.
4. Connect an approved match-results export to benchmark snapshots when scoring/version/publication policy is defined.
