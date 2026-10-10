# Unified API security implementation plan

Goal: preserve the modular Go control plane, remove anonymous business routes and cookie-dependent Agent submission, and provide revocable opaque API credentials.

Architecture: core/identity contains transport-independent subjects and restrictions; app/authorization contains resource policy; app/credentials owns issuance and lifecycle. HTTP selects exactly one credential and converts it to a Principal. PostgreSQL stores hashes and current authority. Existing app/access continues to mean WireGuard access.

Constraints: no new identity server, cache, JWT implementation or policy DSL. Preserve existing uncommitted package document changes. Never log credentials. Append migrations; never edit historical migrations.

- [x] Add identity/policy tests for absent identity, cross-team access, limited token scope and generation. Implement policy as ordinary Go functions.
- [x] Introduce a protected API mux and explicit public authentication routes; test all previously anonymous sensitive routes and unknown API routes. Reject invalid Bearer without session fallback and distinguish unavailable storage from invalid credentials.
- [x] Implement token creation, listing, revocation, hash-only persistence and current-subject revalidation. Add additive migration and integration tests for expiry, revocation, member removal and reset.
- [x] Make submission accept Principal, authorize within its transactional store, remove handler pre-verification, and test closed campaigns and concurrent duplicate submissions.
- [x] Make team enrollment redemption transactional and explicit session selection; reuse authentication in gateway. Migrate collectors/CLI service authentication.
- [x] Add contestant credential controls and update generated Agent instructions and API documentation. Verify browser build.
- [x] Run Go suite, PostgreSQL integration tests, frontend build and architectural route checks. Review the final diff and record any deployment limitations.

Verification commands: go test ./...; PostgreSQL-backed tests with TEST_DATABASE_URL pointing only to an isolated test database; npm --prefix web run build; git diff --check.

Deployment handoff: images built and nginx validated; production intentionally unchanged. Configure the administrator-issued sampler credential during the documented migration before restarting collectors.
