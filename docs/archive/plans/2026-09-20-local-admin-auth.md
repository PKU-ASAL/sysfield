# Local Administrator Authentication Implementation Plan

**Goal:** Allow an offline deployment to use a persistent local super-administrator instead of OIDC, with the existing browser authorization model.

**Architecture:** Select `oidc` or `local` explicitly at startup. Bootstrap exactly one local administrator from environment variables into PostgreSQL with an Argon2id password hash. Reuse browser sessions and CSRF, but bind sessions to their authentication mode. Password changes and operator resets revoke sessions.

**Tech Stack:** Go 1.26, pgx/PostgreSQL, x/crypto/argon2, React, Vitest/Go tests.

## Global Constraints

- Never log or persist a plaintext password; do not overwrite a bootstrapped password on restart.
- Keep existing OIDC and team-token behavior intact. No default credentials or silent authentication fallback.
- Never mutate an existing migration; pin the checksum of each new migration.

---

### Task 1: Persistent local identity and password hashing

- [ ] Add failing password hash/verification tests and bootstrap/rotation repository tests.
- [ ] Add an append-only `local_admin_credentials` migration and pin its checksum.
- [ ] Implement Argon2id hashing, atomic first-run bootstrap, login and rotation with session revocation.
- [ ] Run focused Go tests and integration tests against a disposable database.

### Task 2: Authentication mode and browser session

- [ ] Add failing tests for invalid mode configurations, local login, mode-specific sessions, CSRF and logout.
- [ ] Add explicit `CYBERFIELD_AUTH_MODE` validation and local bootstrap wiring.
- [ ] Factor shared browser-session operations out of the OAuth-only runtime, add local login/password-change routes and request limits.
- [ ] Run focused Go tests and full `go test ./...`.

### Task 3: Web and deployment

- [ ] Add a failing browser test for the local login form and update it after implementation.
- [ ] Display the provider-specific login interface from `/auth/session` without changing team-token login.
- [ ] Pass mode/bootstrap variables through Compose, document bootstrap and rotation, add operator reset command.
- [ ] Run front-end checks/build/browser tests and `git diff --check`.
