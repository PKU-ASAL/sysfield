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

CyberField backend/image source `825da6d`, Sysbox `93d67ed`. Full Go on fresh
PostgreSQL, affected race regressions and `make check` passed. Python passed 278
with three explicit skips before the additional sensor configuration tests.
Sysbox full Go/vet plus SQLite and real PostgreSQL API/agent/controlplane race
suites passed, including loss of the successful claim HTTP response after commit.

The first real 17-case run completed with **16 passed / 1 failed**, 1149.88s.
Core flow, switching, access isolation, process metrics, component restarts,
Loki outage, backup restore and same-operation API recovery passed. The first
combined observation probe lacked its process_exec in the topology file.
Tetragon reported 592 kernel ring losses; this does not uniquely explain that
particular missing marker.

With the kernel ring raised to a bounded 1MiB per CPU, a full observation rerun
had **9 passed / 1 failed**, 444.68s. This time exec/exit/file passed but TCP was
missing; kernel loss was zero. A diagnostic run retained only the exact harmless
probe marker from an independent raw stream and sampled sensor counters. It
passed **10/10**, 230.12s, and proved startup user-space subscriber overflow:
`tetragon_notify_overflowed_events_total=32459`. That count did not increase during
the probe. Raw and archived events both contained all required types. Because
instrumentation changes timing, this diagnostic pass is not the final unmodified
acceptance result. Subscriber buffering is now explicitly bounded to 65536 items,
with internal loss metrics/alerts; the uninstrumented rerun passed **10/10 in 191.86 seconds**, using the
original one-shot assertions without the diagnostic plugin. Logs:
`/tmp/cyberfield-runtime-observation-isolated-e2e`. A preceding resumed run was
blocked at startup by the shared host Blackbox port; E2E now allocates its own
port and Prometheus configuration. Final Python: **283 passed / 3 skipped**.
Prometheus production-version rule tests passed. No CI changes were made.

Two earlier starts were refused by test resource-ownership guards before business
execution. A configuration regression red test had unintentionally launched an
empty test stack; its project labels and temporary test path were verified before
removal. The unit test now explicitly forbids real Compose/network mutation.
No production stack was stopped for these test retries.

## Fixed-cohort provider samples

All three samples passed, total 188.02 seconds. Same four-team Struts workload,
single sample per worker setting; readiness is observed by polling, not precise
provider timing. Every sample passed authoritative resource cleanup and journal
metric scraping. Raw safe summaries are committed in
[runtime capacity evidence](../evidence/2026-10-07-runtime-capacity.json).

| Workers | Whole cohort ready | Cleanup |
| --- | --- | --- |
| 1 | 27.62s | 7.43s |
| 2 | 29.93s | 7.69s |
| 4 | 27.54s | 7.54s |

This small workload does not show a throughput benefit from additional workers.
Production starts at one worker using the same durable executor. Cross-team
isolation under a deliberately slow operation is covered separately by the real
recovery scenario. These measurements are not production capacity guarantees.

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

## Completed production release

CyberField #46 and Sysbox #44 merged into main. Production project `cyberfield`
was switched after stopping its identified non-database services and creating an
offline checksummed backup of both databases, state, configuration and identities:
`.cyberfield-backups/cyberfield/runtime-consolidation-20261007` (private, not Git).
Both dump catalogs were validated. No migration checksum or historical competition
was removed. Migrations 005–008 applied; the original three campaigns remain
archived, with one additional archived release-smoke campaign.

Actual running CyberField image matches the release manifest. Sysbox API and
agent run the same recorded image. Worker count is 1 and no execution-mode
selector exists in the controller environment. The public `/ready` endpoint is
healthy. Production smoke `release-smoke-731e0387` reached ready, issued a usable
package, archived, and passed authoritative cleanup. Final inspection: zero
unfinished journal operations, zero underegistered access leases, 19 complete
assignment cleanup records. Runtime and Tetragon Prometheus jobs are up and all
six journal/sensor alert rules are loaded.

The final uninterrupted observation rerun passed 10/10 in 191.86s. Final Python
regression after test Blackbox isolation passed 283 tests with 3 explicit skips.
Test Blackbox now uses a per-stack listener and scrape configuration rather than
sharing production's host port 9115. The interrupted observation run is not
counted as complete acceptance. CI remained outside this task.

The release is installed on this host with local image IDs; no remote image
registry was specified or claimed published. Single-controller/single-API remains
the support boundary. Claims replay only while the original lease is live;
process-crash recovery and arbitrary provider effects are not exactly-once promises.
