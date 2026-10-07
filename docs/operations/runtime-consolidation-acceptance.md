# Single-path runtime release acceptance

This record tracks the follow-up to merged CyberField R1–R7 and Sysbox durable
Apply. CI changes are explicitly excluded. Production target is the current
host's `cyberfield` Compose project, as authorized by the user.

## Scope

- One CyberField durable execution path; no mode switch or blocking compatibility
  executor. Worker count affects concurrency only.
- Sysbox durable same-agent/same-claim live lease replay. Unknown HTTP delivery
  retries keep identity, lease expiry and attempt stable; conflicts stay fenced.
- Independent bounded journal metrics, Prometheus alerts and fixed-cohort real
  capacity sampling.
- Current operational guidance and a checksummed local release/backup manifest.

## Validation record

Implementation and release validation are in progress. Final image identities,
Go/PostgreSQL/race results, full real E2E and capacity samples will be recorded
before switching the identified production instance. Earlier R2–R7 results remain
in the historical resource-execution-acceptance.md and are not relabelled as this
release's evidence.

Python harness removal regressions first failed four cases and then passed 51
focused tests. Initial full Python pass: 272 passed / 3 explicit skips before
metrics integration. Journal exporter and repository tests passed with race and a
real disposable PostgreSQL database. Prometheus 2.54.1 rule tests passed for healthy
empty state, scrape failure/absence, blocked ownership and stalled operation.

## Deployment inventory

Before mutation, the target had three archived campaigns, 18 destroyed
assignments and migrations 001–004. Its Sysbox API and agent used different image
versions. Upgrade must align their images and apply 005–008 without changing
historical rows or migration checksums. Keep both databases and all corresponding
state/identity volumes in the restricted backup; never record secret values here.

Registry publication was not configured. This host can use verified local image
IDs; a local ID is not an OCI registry manifest digest. External distribution
requires an explicitly chosen registry. Multiple controllers/APIs remain outside
supported deployment semantics.
