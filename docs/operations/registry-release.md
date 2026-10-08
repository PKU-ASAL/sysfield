# Pinned registry releases

Source publishing repository: https://github.com/PKU-ASAL/cyberfield (private).
Gitea remains the development origin; mirror the reviewed `main` to the `github`
remote. CI was not modified by this release work.

The published immutable references and tested source identities are in
[evidence/2026-10-08-prequeue-release.json](evidence/2026-10-08-prequeue-release.json).
Use all four references from one accepted release:

- `CYBERFIELD_IMAGE`: shared backend binaries (controller, gateway and exporters).
- `CYBERFIELD_WEB_IMAGE`: corresponding web assets.
- `SYSBOX_IMAGE`: the same image for both Sysbox API and agent.
- `CYBERFIELD_TETRAGON_IMAGE`: the verified sensor with embedded durable source.

The backend/web image selectors are optional for development. When empty,
Compose retains project-local build tags; when releasing, set full
`ghcr.io/...@sha256:...` references. Do not use `latest` or overwrite an accepted
version tag to change its meaning. A local Docker image ID is distinct from the
registry manifest digest. The release manifest records both.

## Publish and verify

Authenticate Docker to GHCR with an existing approved credential helper or
password-stdin flow; never place a token in command arguments or commit it.
Build before the maintenance window, run isolated acceptance, and publish the
exact tested images. Read the digest returned by each successful push, then pull
that digest and compare its local image ID to the tested image. Mirror the source
commit and attach the manifest/checksums to a GitHub release. The repository and
packages need suitable visibility/permissions for target deployment hosts.

Before switching, confirm no unknown runtime ownership, make an offline backup
using `scripts/state_migration.py`, verify checksums and both dump catalogs, and
record current image IDs. Start the compatible Sysbox API and agent first,
verify capabilities, then start CyberField using digest references. An old binary
is not a safe rollback after incompatible schema or external effects; recover
with the compatible durable executor and lower worker count if necessary.

After switching, check the public readiness endpoint, original data preservation,
capture/source metrics and process state, and a dedicated ready/provision/archive
smoke campaign with authoritative cleanup. Record actual running image IDs and
journal/lease residuals. The service must not be considered healthy solely because
Compose launched its containers.

## Backup retention and drills

Backups contain private configuration and service identities: mode 0700 directory,
0600 files, never Git or public release assets. Preserve at least the backup before
each release until a subsequent release and recovery drill have passed. Keep seven
recent daily backups and four weekly verified backups when scheduling regular
maintenance snapshots; additionally retain every backup associated with an
unresolved incident. This is a retention policy, not automatic deletion permission.

The current backup tool intentionally requires a stopped, identified instance.
Do not schedule a timer that silently stops live competitions. Arrange maintenance
windows or introduce an independently reviewed coordinated online snapshot design.
Regular checksum verification may run without stopping services. Restore drills
must use a separate project/daemon and fresh data roots; do not restore over
production or reintroduce its live access leases.

A drill must validate schemas, representative row counts, preserved identities and
runtime reconciliation semantics—not just `pg_restore --list`. Record the source
backup checksum, test environment and results. Any automatic retention deletion
must require a verified recovery copy and explicitly exclude incident holds; it
is not implemented as part of the release selector.

Alert rules are loaded in Prometheus. No external notification destination has
been specified; adding a delivery receiver requires the actual approved channel
and credentials, rather than inventing recipients.

## Verified 2026-10-07 release

Gitea PRs CyberField #48/#49 and Sysbox #45 merged before publishing. The current
instance passed ready/provision/archive/cleanup smoke after the release; its
capture, runtime and process-consumer endpoints responded successfully. The
private GitHub repository was created and received `main`. All three GHCR image
pushes returned manifest digests recorded in the release evidence.

An actual recovery drill restored both pre-release databases into a no-network,
resource-limited disposable PostgreSQL instance. It recovered four campaigns,
19 assignments and eight migrations, zero unresolved operations/leases, and 48
Sysbox runs with no active run. Archive checksums were verified. This drill
validates backup readability/schema/data; it does not claim live external
resource restoration or replace the existing full isolated recovery E2E.

## Verified 2026-10-08 source release

CyberField PRs #52 (pressure/replay) and #53 (source delivery) were merged, and
implementation commit `33c8d2d` was mirrored to GitHub. All four image references
are published to GHCR; the source/build hashes and deployment evidence are in
[evidence/2026-10-08-ghcr-source-release.json](evidence/2026-10-08-ghcr-source-release.json).
The implementation commit and release documentation are mirrored to GitHub.
The [source release](https://github.com/PKU-ASAL/cyberfield/releases/tag/source-delivery-2026.10.08)
contains the prepared manifest and checksum assets. The follow-up `cyberfield-alerts-manifest.json` asset records the digest-pinned backend with replay backlog and commit-lag metrics deployed after this release. Production is running the
same verified GHCR digests; the release page is provenance and recovery material,
not a deployment dependency. Pulling the new
backend and sensor by digest reproduced the exact isolated-acceptance image IDs.

Before switching the identified production instance, all five campaigns were
archived and unresolved runtime operations were zero. A new offline backup,
`source-delivery-20261008`, passed checksums and both database dump catalog
checks. The old external consumer was stopped before the sensor became the
archive writer. The source perf-reader readiness gate and public `/ready` passed.
A dedicated smoke campaign then verified environment readiness, access-package
provisioning, new source commits, archiving and authoritative cleanup. All six
campaigns were archived afterward; unresolved operations remained zero.

The 12-scenario real isolated observation suite passed. Pressure tests establish
only the measured lower bound and short-burst recovery described in
[source-delivery-acceptance.md](source-delivery-acceptance.md). High-rate Loki
query timeouts remain inconclusive; do not label the entire staircase passed.
Sensor downtime and precommit overflow remain outside durability guarantees.
The labelled, empty private test runner was removed; evidence was preserved.

## Verified query delivery release

PR #60 fixes Loki's internal 4 MiB message limit; PR #61 adds authorized bounded
pagination. The deployed backend is pinned in
[evidence/2026-10-08-loki-query-release.json](evidence/2026-10-08-loki-query-release.json),
along with the actual Loki command and production smoke evidence. See
[observation-query-pagination.md](observation-query-pagination.md) for client
continuations, half-open time boundaries and explicit density errors.

After backend container recreation, restart the existing web proxy to refresh
Nginx's resolved upstream addresses. In this release, the initial login smoke
hit a stale upstream IP and was correctly rejected as a failed acceptance;
refreshing the proxy resolved it. The final real-login smoke read 11 new
environment events, provisioned access, archived its campaign and confirmed
resource cleanup. Zero unresolved runtime operations remained afterward.
The source sensor was not restarted for these query fixes.

## Stable positions within a timestamp

PR #63 extends the query cursor with a signed group fingerprint and occurrence
position. A timestamp containing more than one page can now be read across
multiple pages. The group is ordered deterministically and revalidated before
each continuation; changed content returns 409 instead of applying a stale
position. Ordinary pages still return complete prefixes efficiently.

Real isolated Loki acceptance recovered all 3,000 same-nanosecond records in
16 pages and 3.156 seconds, and all 3,000 mixed-time records in 17 pages and
3.037 seconds. The previous gateway returned 422 on the same input. See
[the pagination runbook](observation-query-pagination.md) for the 4999-record /
16-MiB group budget, single-page limits and live-read semantics.

The stable-position image is recorded in
[evidence/2026-10-08-stable-position-release.json](evidence/2026-10-08-stable-position-release.json).
Production real-login smoke read 12 new environment events across 6 authorized
pages with limit 2, then archived the campaign and confirmed cleanup. The final
runtime diagnosis reported zero unresolved operations. Deployment refreshed
Nginx's upstream resolution after backend recreation. No database schema or
source sensor changes were required.

## Capacity, alarm and archive-export follow-through

PR #65 repairs ownership-lookup proc-open feedback without caching cgroup text.
PR #66 records concurrent read/write capacity including the failed high tiers.
PR #67 repairs diagnostic/expectation semantics and verifies real alarm firing
and resolution with unchanged production hold durations. PR #69 provides
checkpoint-verified archive export independent of Loki and timestamp-group limits.

The final complete staircase passed, including81.69actualexec/s, burst and recovery;
an earlier78.10exec/s run lost source events, so no stable82exec/s SLO is claimed.
The repeated medium tier around43exec/s is the conservative measured reference.
Actual wall-clock alarm faults took887.27seconds; large-export HTTP fixtures
cover6000equal-timestamp records over16MiB, and real isolated export worked with
Loki stopped and other-team requests rejected.

Before production rollout, all8campaigns were archived and unresolved operations
were0. The new consistent offline backup `observation-complete-20261008` includes
both databases, canonical archive/ownership, consumer cursors, process state and
identities; checksums and both dump catalogs passed. Digest pulls matched the
actual acceptance images. The final real-login smoke read32events across16query
pages and exported3637canonical records with a final complete checkpoint, then
archived and cleaned its dedicated campaign. Six observation alerts are loaded,
expected/diagnostics are1 and pending bytes/errors/unresolved operations are0.
The labelled empty private runner was removed after evidence preservation.

See the [capacity](concurrent-observation-capacity.md),
[alarm](observation-alert-acceptance.md) and [export](observation-archive-export.md)
runbooks for evidence and precise limitations. External alert receivers remain
unspecified; loading/firing rules does not imply notifications were sent. CI was
not changed by this work.

## Prequeue competition scope filtering

PR #71 adds an archive-listener-only prequeue predicate using bounded asynchronous
Docker identity snapshots. Confirmed unrelated IDs/namespaces are rejected before
queue admission and JSON encoding; unknown, shared, host-PID or stale identities
still receive final pre-storage attribution. This is not kernel-wide filtering or
proof that all noncompetition events are excluded. VM telemetry is unchanged.

The pinned sensor passed13real observation tests and its actual upstream queue
regressions. Production capture and gate metrics report1; exclusion counters
advance. Real-login smoke read32events across16pages and exported3637records,
then archived and cleaned up; unresolved operations remained0. Only the sensor
image was replaced after confirming no active campaigns, with the previous
private environment saved. No storage format or database changes were required.
This acceptance establishes correct filtering, not a new throughput guarantee.
