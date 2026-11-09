# Coded enrollment implementation plan

Goal: Require a current campaign code for first user enrollment, with idempotent reentry under the existing Campaign capacity lock.

Architecture: Both browser join routes normalize/hash codes and delegate to AddTeam. AddTeam passes a transient code digest to the PostgreSQL port; the port checks approved status, existing membership, code and capacity while holding the Campaign row lock. Code rotation uses the same row lock. No plaintext code is persisted or logged. Administrator roster enrollment remains separate.

1. Reproduce missing-code enrollment in `internal/adapter/postgres/user_join_test.go` using `make test-db`.
2. Add transient `AccessCodeHash` to `AddTeamInput` and `TeamSnapshot`, pass it through the use case, and compare with the locked Campaign row only for first user enrollment. Reject unconfigured, absent and incorrect codes without writes. Existing membership precedes code/capacity checks, but never bypasses status or lifecycle checks.
3. Require a bounded JSON body with `access_code` on `/v1/campaigns/{id}/join`, share attempt limiting with OAuth join, and recheck OAuth's lookup digest within the transaction. The common route supports any approved browser session with the required store ports.
4. Add campaign-specific code inputs using existing Field/Input primitives. Preserve useResource identity isolation and clear code state on user changes. Update OpenAPI and browser request assertions together.
5. Test wrong/unconfigured/rotated codes, retry, suspended users and concurrency against disposable PostgreSQL. Run focused Go/browser tests, full Go/Python suites, checks and build. Use the repository code-review gate before committing.

The adversarial waiting state and local registration/invitations are subsequent participation tasks; no OIDC trust or account-status policy changes are bundled here.

## Validation checkpoint

The no-code database regression failed on the previous implementation and passes with locked code validation. Full Go tests, disposable PostgreSQL integration tests, `make check`, 14 auth browser tests, and Python unit suites (404 passed, 3 skipped) pass. Build passes with `GOFLAGS=-buildvcs=false`; the environment still prevents normal VCS stamping. Independent review found no blocking issue. Real Sysbox/Tetragon E2E was not run.
