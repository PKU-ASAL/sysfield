# CyberField contributor guide

CyberField is a competition control plane: campaigns, teams, immutable scenario
revisions, assignment environments, access credentials, scoring and observation.
It is a Go modular monolith with PostgreSQL and a React 18 / Vite 5 frontend.
Sysbox converges topology resources; WireGuard provides isolated access;
Prometheus and Loki provide metrics and logs. This is not a form builder.

## Layout and ownership

- `cmd/`: service configuration and dependency assembly. Keep business policy out
  of entrypoints.
- `internal/core/`: pure domain decisions and invariants, no I/O.
- `internal/app/`: application services and their narrow ports. No adapter or
  database-driver imports. Shared application contracts must be explicitly
  allowed by architecture tests.
- `internal/adapter/`: HTTP, PostgreSQL, Sysbox, WireGuard and authentication
  implementations. HTTP uses application contracts, not PostgreSQL row types.
- `web/src/app/`: router, auth gates, navigation and layout.
- `web/src/features/`: business pages, requests and feature state. Platform
  administration belongs in `features/platform`.
- `web/src/components/ui/`: shadcn/Base UI primitives. Preserve primitive APIs.
- `api/`: HTTP consumer contracts. `/v1` route declarations and OpenAPI operations
  must match in both directions.
- `migrations/`: embedded append-only SQL migrations. Never edit a published
  migration or replace its checksum.
- `campaigns/scenarios/`: scenario bundles, not control-plane application code.
- `deploy/`: Compose and deployment assets. `scripts/` owns operational CLI tools.
- `tests/`: architecture, contract, Python and real E2E tests. Go unit tests live
  alongside the packages they exercise; browser tests live in `web/tests`.

## Lifecycle and persistence

Keep domain decisions pure and put transaction boundaries around real invariants.
Campaigns transition draft → committed → open → closed → archived. Committed
freezes configuration; explicit open enables runtime resource creation.

Switching assignments is an application use case. In one transaction, switch the
active assignment, persist old lease revocation and invalidate old packages.
Reuse the existing revoked-but-not-deregistered queue for retries. Successful
state change does not imply the data plane has already confirmed peer deletion.
Never release an address before confirmed deregistration.

Suspension preserves generation and subnet. Reactivating a ready assignment
clears its old runtime result; failed assignments require explicit reset.
Durable pending suspension must finish before an environment can be recreated,
including after cancellation or restart. Duplicate activation must not extend
its readiness deadline. Archiving must not be undone by activation.

Commit lifecycle state and its event in the same PostgreSQL transaction. CAS
losers must not append events, and failed event inserts must roll back state and
resource bookkeeping. Diagnostic events around external I/O have different
semantics; do not claim cross-system exactly-once delivery.

Migrations 006/007 add intent revisions and a durable runtime-operation journal.
Modern operation identity includes the suspension intent, so repeating a
suspend/resume cycle cannot reuse a previously completed destructive request.
Only confirmed run completion and empty inventory authorize metadata cleanup;
the modern metadata endpoint does not use force deletion.

Resource-scoped execution is experimental and production startup explicitly
rejects `CYBERFIELD_RESOURCE_EXECUTION=enabled`. Unknown Apply admission and
absent-topology cleanup handoff are unresolved release gates. Do not remove
that check merely because unit tests pass. See
`docs/operations/resource-execution-rollout.md` before changing this boundary.

The control plane remains a single instance. Shared operation locks coordinate
lifecycle, provisioning and reconciliation; they do not provide multi-replica
isolation. Follow the operations → access mutation lock order. Detached cleanup
or terminal writes need bounded contexts.

## Frontend and contracts

Use the existing cookie/CSRF API client and `useResource` identity boundaries.
An old response must not replace data for a newly selected assignment/campaign.
Render explicit loading, empty and failed states; a failed read is not an empty
resource inventory. Avoid duplicate feature requests and keep business logic
out of router components.

Use strict TypeScript, Hooks dependency checks and repository formatting tools.
Fix stale dependencies instead of suppressing them. Keep mechanical formatting
separate from behavior changes. UI primitives are third-party-derived code;
feature architecture rules apply to application code, not primitive internals.

When adding/changing an API, update the OpenAPI operation, its schemas and
consumer tests. Do not add nonliteral route registration that silently evades
the route inventory check. Preserve authorization and wire behavior when moving
DTOs between packages.

## Development and validation

- `make build`: Go plus TypeScript/Vite build (`npm --prefix web ci` first).
- `make check`: Go vet and frontend lint, format and type checks.
- `make fmt`: Go and frontend formatting.
- `go test ./... -count=1`: unit, architecture and contract tests.
- `make test-db`: disposable PostgreSQL integration instance, automatically
  removed afterwards. Never point integration tests at production data.
- `make test-integration CYBERFIELD_TEST_DATABASE_URL=...`: explicit disposable
  database only. Without that variable, repository tests skip; skipping is not
  successful integration verification.
- `python3 -m pytest tests/python tests/e2e/unit -q`: CLI/harness unit tests.
- `npm --prefix web run test:browser`: production-preview Playwright tests.
- `make test SUITE=e2e-flow`, `e2e-access`, `e2e-observability`, `e2e-recovery`:
  real Docker/Sysbox/WireGuard paths. Serialize these on a host because the data
  plane and sensor stack cannot run concurrently. Use isolated labelled stacks.
- VM validation is separately configured; browser mocks do not prove Firecracker
  runtime behavior.

Before a bug fix, demonstrate the failure; then verify the repaired behavior.
Run focused tests before full affected suites. Check new concurrent code with
`go test -race`. Keep database fault injection inside disposable test fixtures.

## Git, review and operations

This repository uses Gitea/Forgejo at git.pku.edu.cn and `.gitea/workflows`, not
GitHub Actions. Use independent branches/worktrees for parallel changes. Assign
shared files a single owner; merge dependency PRs before rebasing their consumers.
Every PR describes the problem, final behavior, validation and material limits.
Do not bypass branch protection or failing required checks.

Never print secrets from environment/config files. Deployment credentials are
not test fixtures. Never run cleanup/reset against an unidentified instance.
Archiving preserves historical results and events; only completed cleanup proves
that runtime resources were released.

Authoritative background: `docs/architecture.md`, `docs/operations.md`,
`docs/design/api-security.md`, and `docs/operations/state-and-recovery.md`.
