# Sensor-owned durable observation archive

Status: implemented; release and pressure results belong in the acceptance
records. This document defines behavior, not a claim that every offered load
has passed. Updated 2026-10-08.

## One source, one archive

The patched Tetragon process is the sole writer of
`campaigns/observations/<topology>/events-*.jsonl` and its committed manifest.
There is no separate source WAL copy, capture-consumer cursor or second archive.
`cyberfield-obs` reads this canonical archive for Loki delivery and reference
registration. `process-exporter` is another independent reader. Neither opens
an external live Tetragon subscription or holds the Docker socket.

Stopping the CyberField observation consumer does not stop sensor capture. The
sensor and its persistent instance data volume must remain available. Stopping
the sensor, overflowing its kernel/listener queues, or crashing before the first
archive commit can lose events; no cursor can recover an event never committed.
Source health and loss counters make these boundaries observable.

Sysbox continues to own environment resources. It does not acquire sensor,
archive or event-delivery responsibilities.

## Pinned provider integration

`integrations/tetragon/upstream.json` fixes Tetragon v1.0.0 at commit
`90c0769a694bea9ab495a4bb4384c6128b57a858` and verifies its source tarball hash.
`prepare.py` copies the repository's canonical `observationarchive` and
`observationsource` packages into that upstream tree, rewriting only the module
import prefix. There is no separately maintained copy of their implementation.
The integration hooks the in-process `Server.GetEventsWG` stream before external
gRPC service startup; `Send` propagates pipe/write failure. Native unfiltered
file export is refused. The build reuses matching BPF/runtime assets by digest
and records source-tree and static-binary hashes in `source-build.json`.

Readiness requires all of: the internal subscription, the archive capture loop,
no current ownership lookup failure, and actual observer readiness. The pinned
observer hook sets readiness only after `perf.NewReader` succeeds, and clears
it when `RunEvents` returns. A subscribed stream or Tetragon's default gRPC health
alone is insufficient. Source `/ready`, `/metrics` and `/capabilities` are served
on internal port 2113. Archive/source failure cancels the sensor process;
`cyberfield-obs` forwards source metrics and reports unavailable when that request
fails, rather than inferring capture health from its own process being alive.

## Attribution before storage

Only the event subject's `process` is used; parent or arbitrary nested fields
cannot confer ownership. The pinned protobuf JSON namespace field is
`process.ns.pid.inum`, not `process.namespaces`. Docker inspection uses bounded
HTTP GET over the local Unix socket. A prefix must resolve to a full 64-character
container ID with that prefix; its `sysbox.topology` label must satisfy the
CyberField topology grammar before event payloads reach disk.

Verified full-ID ownership is persisted separately under `campaigns/source-ownership/`
as container ID and topology only. Repeated identical metadata is not rewritten;
a conflicting attribution fails closed. This supports late exits after a
previously resolved container disappears and across sensor restart. Unknown
ownership is never guessed, and unclassified raw payloads are never spilled to
disk. Lookup failures are counted; the implementation does not promise replay
of events rejected before attribution.

Short-ID positive aliases are process-local and keyed by `(prefix, event PID
namespace)`. Before creating one, Docker's full ID is verified and its reported
init PID namespace is read twice and must match the trusted event namespace.
The event's numeric PID need not be visible in a private Docker daemon's `/proc`
view. Missing/mismatching namespaces and `is_host=true` cannot create or use a
positive alias; they retain authoritative inspection. Positive aliases expire
after five minutes and have a 10,000-entry cap. Authoritative 404/unlabelled
negative entries have a separate 10,000-entry cap and 30-second expiry. Transport,
permission and daemon failures are never cached as absence.

The nested Sysbox PID/cgroup fallback remains stricter: the subject PID must be
visible and its namespace inode must match before and after reading its cgroup.
A dead PID, namespace mismatch or missing identity rejects fallback. This is
separate from alias verification and cannot be replaced with PID-number matching.

## Commit, identity and capacity

One sensor holds the archive writer flock. Normal batches contain at most 256
records or 1 MiB of input; a single oversized record remains bounded to 64 MiB.
A soft 100 ms timer triggers idle flush; attribution and filesystem latency are
not included in that interval. The source syncs JSONL, syncs a temporary manifest,
renames it and syncs directories. Consumers read only manifest byte watermarks
and complete their own directory sync after validating the manifest. This closes
the rename-visible-before-writer-sync window. Failure yields no consumable
watermark. The protocol assumes one writer, append-only manifests and monotonic
watermarks; deletion/GC is not part of it.

Segments have monotonically increasing per-topology sequence numbers. Restart
and reopen allocate a new segment and never reuse unpublished orphan filenames.
Stable event IDs derive from topology, segment, byte offset and raw input, so
re-reading a committed record preserves identity. No extra epoch UUID is required.

The default retained JSONL quota is 8 GiB, including historical and unpublished
JSONL. Quota or sync failure preserves evidence and stops capture. There is no
automatic deletion of unconsumed records. Metadata has its own limits; IDs and
raw error messages do not become metric labels.

## Independent consumers and recovery

`cyberfield-obs` mounts `campaigns` read-only. Its writable Loki state is under
`observation-consumers/loki`, configured by `CYBERFIELD_OBS_REPLAY_STATE_DIR`.
It imports existing sidecar offset/time files read-only when needed; every new
checkpoint goes to the separate state directory. Historical evidence remains
readable without retaining an old capture executor.

Loki checkpoints advance after successful delivery and durable checkpoint save.
A lost response or crash between acceptance and cursor commit can resend the
same event ID, payload and timestamp: delivery is at least once. Backlog progress
triggers another fair bounded pass immediately; idle and failure waits do not
artificially rate-limit catch-up. Process-exporter commits its process set,
service metadata and source positions in one snapshot in its own state volume.

Backups include both databases, `campaigns` (archive and ownership metadata),
`observation-consumers`, Sysbox home, configured service identities and the
process-exporter state volume. A normal consumer restart does not reset cursors.
To restore into an empty Loki, stop the restored copy's consumer and remove
`.loki-offset` files from both `observation-consumers/loki` and the historical
sidecars beside `campaigns/observations` segments. Preserve `.loki-time` in both
locations, JSONL and manifests, then restart that consumer. Removing only the
new cursor imports the historical offset again and skips the backlog. Perform
this reset only on the stopped restoration copy, never the original instance.

## Evidence and acceptance boundary

Upstream v1.0.0 `events.proto` has no Docker-ID filter or GetEvents cursor/ACK.
Its label filter refers to Kubernetes pods. `server.go` drops a full listener
queue and increments overflow metrics; the in-process sink does not eliminate
that boundary. Adjacent SysArmor `20503725` uses GetEvents → channel → downstream
SQLite telemetry spool, which cannot replay events emitted while its subscriber
is absent. These verified constraints motivated the embedded source.

Acceptance must stop the actual CyberField consumer for at least 30 seconds
while the sensor continues, then verify marker retention and stable IDs after
catch-up. Also test host/parent-only exclusion, namespace mismatch, source failure,
quota exhaustion, restart and retained cursor recovery. Pressure results must
record offered and actual rates, source commits, downstream deliveries and
kernel/subscriber losses; do not infer capacity from a single successful marker
or replace lost markers with retries. Final measured limits belong in the
acceptance records, not invented guarantees in this design.
