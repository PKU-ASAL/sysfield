# Account registration and participation implementation plan

Goal: Complete approved-user participation with local registration, single-use platform invitations, trusted OIDC enrollment and adversarial waiting state.

1. Add migration 022 with ordinary local credentials (unique username/user), digest-only registration invitations and registration audit. Preserve bootstrap admin credentials. Serialize username creation with bootstrap using its existing advisory lock. New password-user browser sessions use explicit `password` provenance and are accepted with either configured provider; bootstrap `local` and OIDC sessions retain provider isolation.
2. Implement local registration (pending without invitation, approved with valid unexpired invitation), atomic redemption, and administrator issuance with current role/status revalidation. Reuse Argon2id hashing and session revocation for password changes. Never link OIDC and local accounts by name/email.
3. Add bounded same-origin registration endpoint and admin/CSRF invitation endpoint. Login supports ordinary users and returns the appropriate destination. Attach local user credentials in OIDC deployments without enabling bootstrap admin login there.
4. Approve only newly verified OIDC accounts. Existing pending/suspended accounts remain under administrator control. Add transaction/audit and suspension regression tests.
5. Allow coded adversarial registration to persist one internal team without Match/Assignment/flags. List both modes with explicit waiting state based on fixed Match membership. Keep seat creation administrator-only.
6. Extend existing auth and user-management components with registration, invitation issuance, approval and waiting states. Update OpenAPI and current guides. Verify PostgreSQL concurrency/rollback, HTTP origin/CSRF/role/status, browser flows, full Go/Python/build checks and review before commits.

## Completed implementation

- Added append-only migration 022 with pinned checksum, ordinary password credentials, one-use invitation digests and registration audit.
- Shared bootstrap username lock prevents collisions; ordinary accounts remain distinct from OIDC identities. Password sessions work in both deployment modes, while bootstrap sessions remain local-only. Current password changes revoke browser sessions.
- New OIDC identities are approved only after configured issuer verification. Existing status is preserved; suspended identities neither consume administrator invitations nor acquire roles through login.
- Registration, administrator issuance, password change and approval UI are wired to the existing cookie/Origin/CSRF client. Invitation plaintext is returned once with no-store responses.
- Adversarial registration creates only an internal team. Fixed seats remain administrator-owned; waiting state derives from current Match seats and disappears after pairing. No login-driven adversarial activation.

Validation: full Go suite, make check, PostgreSQL integration and database race suites, Python (404 passed, 3 skipped), and production-preview browsers (118 passed). Build passed with VCS stamping disabled for this environment. A concurrent initial Go scan hit Playwright's test-results cleanup; sequential rerun passed. Real Sysbox/WireGuard/Tetragon E2E was not run. Independent review findings about anonymous OpenAPI security and password-change UI were resolved.
