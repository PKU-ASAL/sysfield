# Durable observation capture: diagnosis and acceptance

This record belongs to CyberField PR #48. It separates source capture latency
from archive-to-Loki replay and process-consumer recovery. No production service
or CI configuration is changed by these isolated checks.

## Corrected baseline

The previously reported four failures described the earlier `observation-fixed`
run, which had seven passes and four failures. The latest completed historical
run (`observation-final2`, 315.31s) actually had ten passes and one failure.
Exporter restart/offline exit replay and Loki outage recovery passed there. The
remaining assertion timed out waiting for marker `cfobs-539eb80cbe12df58`'s exec
in a topology file, before attempting its Loki query.

A later read of the retained archive found that exact marker with three exec,
three exit and 148 kprobe records (file/TCP), at source time 12:53:14Z. Its first
record was at position 3487 in the topology's first segment. This proves late
capture for that marker, not permanent source loss or a Loki-only failure.
The sensor reported zero kernel losses in that run; this alone never proves
complete subscriber delivery.

The earlier image tagged `observation-12baf2f` was built from the integration
checkout before it incorporated that commit. Its version label is therefore not
proof of source content. All new candidate images in this investigation are built
directly from the observation branch and recorded by their actual source SHA and
image ID. The integration checkout is synchronized before running its tests.

## Changes and deterministic verification

The first bottleneck was a synchronous durability barrier for every event:
JSONL Sync, manifest Sync, rename and directory Sync. Each event also reread and
rewrote the manifest. Source reading could not advance until those writes ended.

Capture now groups at most 256 records or 1 MiB of input, with a 100ms flush
interval and EOF flush. Each topology's batch uses one JSONL/manifest/directory
commit sequence, preserving its event order and stable byte-position identities.
A single previously supported large record remains bounded at 64 MiB. These are
buffering limits, not a guarantee that a stalled disk completes within 100ms.
Events buffered before publication remain outside the durable guarantee.

A controlled Sync barrier regression confirms consumers see the previous
watermark until the entire batch is committed; three records require three Sync
calls rather than nine. Failed Sync keeps old watermarks and later writes use a
new segment, retaining the uncertain tail. Race regressions cover capture,
archive readers and the atomic process snapshot.

The first batched candidate exposed another bottleneck: caching transient lookup
failures had been removed, but authoritative Docker "container not found" was
also left uncached. A live 2.7-second process sample caught eleven inspect
subprocesses for the same absent container ID. Nested Docker cannot resolve all
container IDs in Tetragon's host-wide stream. Capture lag rose from approximately
49.5 to 232.7 seconds while only 32 more records committed. That reproducible
candidate was stopped and its evidence retained.

Docker lookup now has a five-second deadline and caches authoritative absent or
unlabelled results. Permission, daemon and timeout errors are not absence. A fake
CLI regression verifies one lookup for a repeated absent identity. Routing also
shares one decoded subject rather than decoding the same event up to nine times;
strict subject and PID-namespace attribution checks remain in force.

New bounded diagnostics are `cyberfield_observation_committed_events_total` and
`cyberfield_observation_last_commit_lag_seconds`. Lag measures source time to the
last completed batch, not an end-to-end percentile; it needs a parseable source
time and can retain its previous value while idle. Metrics no longer wait for the
writer's disk lock. No event, container or team identity becomes a metric label.

## Real verification

The throughput candidate `7191a87` passed all **11/11** original isolated tests in
**165.00 seconds**. The final code candidate `4229c05`, including independent
reader directory Sync, passed all **11/11 in 187.92 seconds**. These runs include
single-emission exec/exit/file/TCP evidence, team isolation, component restarts,
Loki outage/replay and recovery of the same exec plus its offline exit without
emitting a replacement event. The 90-second wait limit was unchanged.

Final image: `cyberfield:observation-4229c05`, local ID
`sha256:f64515cc411697d124e09d53210b5709528c9c13bf063729674426b044a56874`.
Sysbox dependency: `sysbox:crash-562dd97`. The private Docker daemon and network
namespace were independently verified; production was not changed. Logs/JUnit:
`.tmp/soak-artifacts/observation-final2/final-run.log` and `final-results.xml`;
the earlier throughput run is `lookup-run.log` / `lookup-results.xml`.

The read protocol also closes rename-before-directory-Sync visibility: after
validating a manifest, every consumer independently Syncs its parent directory.
Data and manifest files were synced before rename, so this makes the read version
or a later append-only version durable before consumption. Failed Sync returns no
manifest. Tests cover blocked writer publication, failed reader Sync, and a
concurrent append preserving the reader's durable prefix. This depends on single
writer and monotonic manifests, not arbitrary concurrent retention or rollback.

Full Go tests and affected-package vet passed. Race tests passed for capture,
archive and process-exporter packages. Python: **285 passed, 3 explicit skips**;
Prometheus rule tests passed after completing the new alerts' runbook links.
Database-dependent tests were not rerun against a live DB for this capture-only
patch; no schema/repository code changed. Earlier integration DB evidence remains
separate. Neither successful rerun proves that the upstream sensor never loses
events, nor that a blocked disk completes within the batching interval.
