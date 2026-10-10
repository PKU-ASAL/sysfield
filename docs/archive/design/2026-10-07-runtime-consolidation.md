# Runtime consolidation and release acceptance

User-approved scope: complete remaining work except CI, with no legacy execution
path. Keep the modular monolith and the CyberField/Sysbox ownership boundary.

## Design

CyberField always persists operation identity before runtime admission and uses
campaign/team coordination. Worker count changes parallelism, never execution
semantics. Remove the execution-mode selector, synchronous compatibility ports,
and global resource gate. Capability checks are unconditional and additionally
require durable claim replay. Historical migrations and acceptance evidence stay
immutable; historical reports are explicitly labelled as such.

Sysbox agent generates a claim identity once per execution delivery. Retrying a
lost response uses that identity; the durable backend returns the original live
lease only to the same agent/claim. Replays cannot extend expiry or increase the
attempt. Different claims, stale leases and terminal runs remain fenced. Network
errors and incomplete responses retry within bounded delivery handling. Sensitive
inputs remain memory-only and require the existing API rehydration flow.

The resource exporter serves an independent, bounded journal metrics scrape.
Aggregate labels use only a finite intent/status vocabulary. Backlog, oldest
unresolved age and error/backoff states support operational alerts; no private
inputs, diagnostic error strings, assignment IDs or team IDs become labels.

Existing full provider suites run through the sole execution path. Add real
multi-team capacity samples with fixed workloads and recorded worker count,
completion times and exact revisions; report observations rather than inventing
production SLOs. Final acceptance uses the final CyberField/Sysbox image pair.

## Implementation and validation

- [x] Remove legacy Go assembly/ports/execution branches; preserve lifecycle,
  compensation, per-generation cleanup and deterministic race regressions.
- [x] Add durable same-claim replay and lost/truncated response tests in Sysbox;
  verify SQLite and PostgreSQL atomicity, expiration and conflicting claims.
- [x] Remove mode selection in Compose, examples and E2E harness; all suites use
  a verified runtime image and the sole execution path.
- [x] Add aggregated journal metrics, bounded scrape and actionable alerts.
- [x] Run focused red/green regressions, full Go/PG/race, Python and quality checks.
- [x] Build final images and run serial isolated full provider E2E plus capacity
  samples; keep artifacts scoped and clean up owned resources.
- [x] Rewrite current guidance/rollout instructions, mark historical plans and
  acceptance snapshots, publish concrete release manifest and PR descriptions.

CI configuration is unchanged. Multiple active controllers/APIs are unsupported;
this task does not introduce distributed execution coordination. Production
registry/instance selection is collected separately while implementation proceeds.
