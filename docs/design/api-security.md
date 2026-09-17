# API authentication and authorization

CyberField remains a modular Go monolith. UAAA proves personal identity using the existing OIDC code/PKCE flow. CyberField owns memberships, resource permissions and competition state. No authorization server, JWT issuer, Redis or policy engine is introduced.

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

Explicit Authorization always takes precedence: malformed or invalid Bearer is rejected without cookie fallback. Two different browser identity cookies are rejected by the API; completing a login clears the other cookie. Browser mutations require exact configured Origin and CSRF. Team join requires exact Origin and JSON, and consumes the invitation in the same transaction that creates the session. Storage failures fail closed with 503.

## Credentials

`POST /v1/credentials` (browser session only):

```json
{"name":"赛题 Agent","assignment_id":"assign-example"}
```

Default scope is `flag:submit`; `environment:read` can also be requested. Assignment bounds and current generation are resolved on the server. Expiration defaults to the earlier of campaign close or 30 days. Only the owner can delegate contestant authority. No credential can create another credential.

The response returns metadata and a `cf_` secret once, with `Cache-Control: no-store`. Only SHA-256 of 256 random bits is stored. List with `GET /v1/credentials?assignment_id=...`; revoke with `DELETE /v1/credentials/{id}`. Listing never returns secrets. Team issuers are bounded by campaign as well as team ID.

Tokens are checked against current membership, campaign eligibility and generation on each request. Archive/expiry/reset disable environment credentials. Revocation affects subsequent authentication; an already executing operation may finish. Session logout does not revoke independently issued API credentials. Resetting an invitation does not mean revoke all sessions or API credentials.

## Agent submission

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

Service scopes currently supported are `scenario:read` and `scenario:publish`; this intentionally does not grant platform administrator access. Service credentials become invalid when their issuing administrator loses the administrator role. Put the sampler token in `CYBERFIELD_SAMPLER_API_TOKEN` in the deployment environment. Collectors receive it as `CYBERFIELD_API_TOKEN`. Rotate before expiration. Scenario import accepts `CYBERFIELD_API_TOKEN`; existing interactive administrative scripts may still use an explicitly supplied protected OAuth cookie file.

Production rollout has an explicit bootstrap step: pause the two collectors, update the API (which applies additive migration 018), then create the sampler credential through the new API while signed in as an administrator. Configure the secret and update the gateway, both collectors and web. If uninterrupted sampling is required, stage the new API privately first and issue the credential before switching traffic. Do not deploy collectors with an empty token: scenario discovery will correctly be denied. No production data cleanup is needed. API/gateway host ports now default to loopback; collectors address the API through the Compose network. Explicit old environment overrides must also be checked.

In-process bounded rate budgets protect credential issuance and flag submission; login and authentication have global overload budgets. These are safeguards for the current single control plane, not a distributed rate-limit service. Persistent authority and revocation always come from PostgreSQL.

## Verification

Unit tests cover credential selection, CSRF, default route denial, scopes and generation. PostgreSQL tests cover revocation, membership changes, archive/reset invalidation, atomic one-use invitation redemption, rollback on failed session creation and concurrent scoring. Browser tests cover one-time credential display/revocation and package downloads. Run DB tests with `CYBERFIELD_TEST_DATABASE_URL` targeting a disposable database; ordinary `go test` skips integration tests without it.

## Validation record

2026-09-17: the full Go suite passed with a dedicated PostgreSQL 16 database; the subsequent ambiguous-session regression passed in the HTTP package. The targeted browser suite passed 25 tests (OAuth, access/environment, packages, Agent credentials), and the CLI suite passed 13 tests. Frontend/backend Docker images built successfully, Compose configuration validated, and nginx syntax checked inside the built frontend image. Independent review findings were addressed. Production containers and their database have not been migrated or restarted by this change.
