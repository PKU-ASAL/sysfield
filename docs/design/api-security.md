# API authentication and authorization

CyberField remains a modular Go monolith. UAAA proves an external identity using the existing OIDC code/PKCE flow; local mode proves the bootstrap administrator with a persisted Argon2id password hash. CyberField owns the stable internal user UUID, roles, memberships, resource permissions and competition state. OIDC profile fields never grant authority. No authorization server, JWT issuer, Redis or policy engine is introduced.

## Organization

- `core/identity`: Principal and credential resource bounds; no HTTP or SQL.
- `app/authorization`: explicit action/resource checks. API token scopes always restrict authority, including administrator authority.
- `app/credentials`: random opaque token creation and lifecycle; persistence ports.
- `adapter/authentication`: shared API/gateway credential selection and browser CSRF checks.
- `adapter/postgres`: hashes, session/current-membership lookup, credential transactions and security events.
- `app/access`: continues to mean WireGuard access, not authorization. Grants and environment reset now require a Principal. Internal access revocation remains an orchestration operation for lifecycle/provisioning cleanup.
- Submission accepts a Principal and performs ownership, scope, generation, membership and lifecycle checks in the scoring transaction. There is no handler-side global flag identification before the use case.

## Request boundary

The outer router exposes only the reviewed `/auth/*` endpoints and `/health`. All `/v1/` requests enter authentication before route dispatch, including unknown routes. Route-inventory tests exercise every registered API endpoint anonymously. Existing administrator endpoints remain role-protected; contestant browser pages use current membership. Assignment reads and gateway observations share resource policy.

Explicit Authorization always takes precedence: malformed or invalid Bearer is rejected without cookie fallback. Two different browser identity cookies are rejected by the API; completing a login clears the other cookie. Browser mutations require exact configured Origin and CSRF. Team login requires exact Origin and JSON, and exchanges a reusable team token for a fresh session in one transaction. Storage failures fail closed with 503.

## Credentials

Team login credentials use the `cf_team_` prefix and are reusable until their
campaign close, revocation, or rotation. Each login exchanges the credential
for a fresh HttpOnly team session; the token is not used as a general API
Bearer. Agent credentials use the `cf_` prefix, remain assignment-scoped, and
are accepted only on explicitly permitted API operations. Prefixes are routing
hints and user-facing diagnostics, never the authorization decision; the
server validates the stored hash and credential type.

`POST /v1/credentials` (browser session only):

```json
{"name":"赛题 Agent","assignment_id":"assign-example"}
```

Default scope is `flag:submit`; `environment:read` can also be requested. Assignment bounds and current generation are resolved on the server. Expiration defaults to the earlier of campaign close or 30 days. Only the owner can delegate contestant authority. No credential can create another credential.

The response returns metadata and a `cf_` secret once, with `Cache-Control: no-store`. Only SHA-256 of 256 random bits is stored. List with `GET /v1/credentials?assignment_id=...`; revoke with `DELETE /v1/credentials/{id}`. Listing never returns secrets. Team issuers are bounded by campaign as well as team ID.

Tokens are checked against current membership, campaign eligibility and generation on each request. Archive/expiry/reset disable environment credentials. Revocation affects subsequent authentication; an already executing operation may finish. Session logout does not revoke independently issued API credentials. Rotating a team login token revokes that token but does not revoke already-created sessions; use explicit session revocation for that.

WireGuard leases carry an expiry at the campaign close time. The access worker revokes expired leases and retries peer deregistration until the data plane deletion is confirmed. A single assignment may have multiple historical peers; cleanup handles all of them.

## Agent submission

## E2E runner

The live end-to-end suite uses a dedicated opaque service credential with the
`e2e:run` scope and subject `e2e-runner`. Its management access is limited to
campaigns whose IDs begin with `e2e-`; it cannot manage platform administrators,
authentication settings, or ordinary campaigns. The runner may publish the
test scenario with `scenario:publish`, but it does not receive `scenario:read`
and therefore cannot use the scenario detail endpoint to read unrelated flags.

The credential is created by the operator CLI with an existing administrator
cookie file, then stored as a `0600` file. The test command reads it from
`E2E_TOKEN_FILE` and connects to the explicit `E2E_BASE_URL`. It never changes
the target's OIDC configuration or uses a browser cookie.

Set `CYBERFIELD_API_TOKEN` on the trusted machine running the Agent. Keep it out of target environments, task files, repositories, command traces and logs. Generated AGENTS.md and skills describe the API and contain no credential.

```http
POST /v1/contestant/assignments/{assignment_id}/submit
Authorization: Bearer <CYBERFIELD_API_TOKEN>
Content-Type: application/json

{"flag":"..."}
```

200 returns correct/incorrect/already_solved; 401 means invalid credentials; 403 means insufficient permission; 409 means closed/not-yet-started; 429 means retry after the indicated interval. Fixed scoring behavior is preserved. Concurrent duplicate correct requests produce one award.

## Service consumers and rollout

An administrator may create an independent service credential:

```json
{"name":"SLA sampler","service":"sla-sampler","scopes":["scenario:read"],"expires_at":"<RFC3339 within 30 days>"}
```

External service credentials support `scenario:read` and `scenario:publish`; they remain administrator-issued, scoped and expiring. Scenario import accepts `CYBERFIELD_API_TOKEN`.

Built-in SLA and process samplers are deployment-owned, not user-owned. Compose mounts a dedicated `cyberfield-service-tokens` volume: the API writes it; samplers mount it read-only. On first boot the API atomically generates a 256-bit random credential with mode 0600, under a directory owned by UID 10001. Restarts reuse the credential. No user token, administrator membership, .env secret or periodic manual renewal is required. These credentials have only `scenario:read`; the API still authenticates every request. The reserved `cf_internal_` format selects this verifier explicitly, without falling back to browser authentication. No gateway or contestant container receives this mount.

This is a static deployment secret, without automatic expiration. Rotation/revocation is an operator action: replace or remove the file on the API's writable mount; removal fails authentication closed until a new identity is initialized. Samplers read the file for each metadata request. Do not remove the persistent volume during ordinary deployment. A future secret manager can replace the file provider without changing application authorization.

Deploy API, collectors and web using the updated Compose definitions. Identity v2 replaces the historical migration chain with one baseline and deliberately refuses old databases; every existing installation must back up and explicitly rebuild its CyberField database before deployment. There is no sampler credential bootstrap step in the UI. API/gateway ports default to loopback; collectors address the API through the Compose network. Check explicit old environment overrides.

In-process bounded rate budgets protect credential issuance and flag submission; login and authentication have global overload budgets. These are safeguards for the current single control plane, not a distributed rate-limit service. Persistent authority and revocation always come from PostgreSQL.

## Verification

Unit tests cover credential selection, CSRF, default route denial, scopes and generation. PostgreSQL tests cover revocation, membership changes, archive/reset invalidation, reusable team token rotation, session creation and concurrent scoring. Browser tests cover one-time Agent credential display/revocation and package downloads. Run DB tests with `CYBERFIELD_TEST_DATABASE_URL` targeting a disposable database; ordinary `go test` skips integration tests without it.

## Validation record

Validation is maintained by the Go, PostgreSQL, Python CLI and Playwright suites. After the identity-v2 reset release, future production deployments apply additive migrations before restarting the control plane; health checks cover the same-origin API and browser session endpoint.

## Browser flag submissions

The assignment page offers single-flag and multiline submission. A batch contains at most 20 nonempty lines, processed through the existing single submission endpoint with concurrency limited to two. Each result remains independent; successful and incorrect entries are never automatically retried. Network/server failures can be retried individually. The browser uses its current session and CSRF header, not an Agent credential. Raw flag values are kept only in component memory for the active batch, never in local storage or the URL.

`GET /v1/contestant/assignments/{assignment_id}/progress` returns ordinal checkpoints, solve timestamps and awarded scores. Current ownership is checked before any progress is returned. Internal canary names, values and digests are not disclosed. Progress reads use one consistent database snapshot and refresh after a batch and every 15 seconds, including when an Agent submits outside the browser. Resetting an environment does not erase existing solve awards.
