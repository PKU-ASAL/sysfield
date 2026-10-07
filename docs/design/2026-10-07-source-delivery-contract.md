# Sensor-local durable observation delivery

Status: approved implementation, candidate validation in progress. Production
switch requires a separately verified image and collector-stop test.

## Decision

Use a small, pinned Tetragon v1.0.0 exporter patch running **inside the sensor
process**, with a CyberField-specific source WAL adapter. Do not replace Sysbox,
and do not add sensor responsibilities to its resource-execution protocol.

The adapter must run before any raw file export. It resolves trustworthy subject
container ownership, rejects host/unowned events, commits bounded batches to a
local WAL and exposes only committed segments to CyberField. CyberField's
collector becomes a resumable consumer of those segments rather than a live
`tetra getevents` subscriber. The existing downstream archive/Loki/scoring
consumer boundaries remain separate.

This is the smallest route that covers a stopped CyberField collector while the
sensor is still running. A second external Go subscriber would merely move the
same disconnection gap to another process. Native unfiltered Tetragon file export
would persist host events before ownership filtering and is not acceptable.

The sensor process being stopped still means no user-space capture. This design
must report that interval as unavailable and expose kernel/subscriber overflow;
it cannot reconstruct events the sensor never accepted. Durable delivery starts
at the successfully committed source WAL record, not at the kernel syscall.

## Verified source evidence

Pinned upstream Tetragon v1.0.0 sources were read directly, without running a
container or modifying a live stack:

- [events.proto](https://github.com/cilium/tetragon/blob/v1.0.0/api/v1/tetragon/events.proto#L32):
  `Filter` supports binary/namespace/PID/event/pod/arguments/pod-label fields.
  It has **no Docker container-ID filter**. `labels` refers to Kubernetes pod
  labels and never matches an event without a pod; it does not inspect Docker
  `sysbox.topology` labels.
- The same file's `GetEventsRequest` contains allow/deny/aggregation/field
  filters only. There is no source cursor, acknowledgement or replay request.
- [cmd/tetragon/main.go](https://github.com/cilium/tetragon/blob/v1.0.0/cmd/tetragon/main.go#L581):
  `startExporter` constructs a rotating `lumberjack.Logger`, wraps it in
  `NewProtojsonEncoder`, then starts an in-process exporter with a
  `GetEventsRequest`. This is the concrete integration point. Native file
  rotation is not a consumer-acknowledged WAL, and the shown wiring does not
  establish fsync/commit publication.
- [pkg/server/server.go](https://github.com/cilium/tetragon/blob/v1.0.0/pkg/server/server.go#L93):
  the internal listener has a bounded memory channel; `Notify` drops on full and
  increments `NotifyOverflowedEvents`. `GetEventsWG` calls `server.Send` for each
  filtered event and returns on a Send error. Thus a custom in-process
  `FineGuidanceSensors_GetEventsServer.Send` sink can propagate WAL failures;
  its supervisor must terminate/report unhealthy if that listener stops.
  The listener queue remains explicitly outside the WAL guarantee.
- [pkg/filters/filters.go](https://github.com/cilium/tetragon/blob/v1.0.0/pkg/filters/filters.go):
  static allow/deny filters are parsed at construction; PID-set support is
  explicitly classified as test/development because PID reuse is unsafe.
- The locally cached v1.7.0 API includes a `container_id` filter, but this is
  **not** evidence that the deployed v1.0.0 binary supports it. Upgrading the
  sensor solely to obtain a static allowlist would still leave dynamic
  membership, Sysbox nesting and WAL commit semantics unresolved.

Adjacent SysArmor repository `20503725` was inspected read-only:

- `apps/endpoint/internal/adapters/sensor/tetragon/grpc_events.go` calls
  `GetEvents`, loops over `Recv`, applies scope filters and sends events to an
  ordinary channel. No source acknowledgement or cursor is present.
- `apps/endpoint/internal/adapters/telemetry/spool.go` wraps SQLite batch storage
  and delivery checkpoints, downstream of that subscription.
- `apps/endpoint/internal/bootstrap/runtime/telemetry_runtime.go` appends batches
  to the spool. This can protect already received telemetry, but cannot replay
  Tetragon events generated while the endpoint/subscriber is absent.

Therefore adopting SysArmor's telemetry sender is not a solution to this exact
source-boundary problem. Its spool design is reference material, not a promised
sensor capability.

## Ownership filter before storage

The filter reads only the event's subject process, never parent ancestry as a
substitute. For direct Docker identity, resolve a full immutable container ID
through the local Docker API and require a `sysbox.topology` label with an
accepted CyberField topology grammar. Cache successful ownership by the full ID;
retain it for late exits after container removal. A short prefix must resolve to
exactly one full container ID before entering that cache.

For nested Sysbox processes, reuse the existing subject PID plus PID-namespace
inode check against the host `/proc`, then resolve cgroup identity to the outer
container. Reject dead/reused PID ambiguity. Trusted ownership metadata may be
persisted separately (full container ID, topology, namespace identity and
capture epoch), but never the unclassified raw event. Refresh Docker metadata
from its event stream plus a startup inventory; lookup failures are unknown,
not an authoritative negative cache result.

Unresolved events may wait in a strictly bounded in-memory queue for short
metadata delay. Exceeding its limit increments an explicit loss counter; it must
not spill host/unclassified payloads to disk. This is an honest failure boundary,
not permission to guess attribution. The source readiness endpoint reports
Docker lookup unavailability or metadata subscription loss.

## Source WAL contract

1. One writer owns a persisted source epoch UUID and monotonic segment sequence.
2. Filter the subject before serializing payload to any disk writer or logger.
3. Each record contains schema version, epoch, segment/offset or sequence,
   verified topology, stable event ID and the original allowed event payload.
4. Commit at most 256 events / 1 MiB per normal batch; document a separately
   bounded oversized-record policy. A soft 100 ms timer bounds idle batching,
   not Docker lookup or disk stalls.
5. Sync the segment, sync the temporary manifest, rename, sync directory and
   ancestors for first creation. Readers use the independently synced manifest
   protocol already established in `observationarchive.Load`.
6. Assign event IDs from persisted source coordinates, not consumer archive
   offsets. Restarting or retrying the same source record preserves its ID.
7. Read errors, partial lines, invalid checksums and cursor discontinuities fail
   closed. Quota exhaustion preserves unconsumed evidence and marks capture
   unavailable; never rotate away an unacknowledged segment.
8. There is one durable capture-consumer cursor. Downstream Loki/scoring cursors
   remain independent and do not acknowledge source data on their own.

The WAL may initially reuse the versioned archive format and stable-ID logic,
but it must live under a distinct source-owned directory. Copying into a second
archive must preserve IDs; it must not derive a fresh ID from the second file.

## One canonical source archive

The approved implementation simplifies the original proposal: the sensor owns
and writes the existing versioned `observations/<topology>/manifest.json` archive.
CyberField has no second capture/archive copy and no new source-consumer cursor.
Its observation service performs only Loki replay, reference projection and
source-health forwarding; process-exporter remains another independent reader.
Existing per-consumer durable cursors already reference canonical segment bytes
and stable event IDs. Stopping or restarting any consumer cannot stop this writer.

There is exactly one writer, enforced by a nonblocking filesystem lock. The
sensor commits through the canonical `observationarchive` Go package copied at
build time from this repository, not a divergent provider fork. Reader-visible
manifest durability still uses `Load`'s directory fsync. No source GC is added;
quota exhaustion preserves prior evidence and terminates capture. Consumers
cannot create fallback unfiltered live subscriptions.

Verified full Docker container identities are persisted separately in
`source-ownership/` (container ID and topology only) for late exits after sensor
restart. Unresolved lookups never store raw payloads and increment a bounded
metric. The source's bounded internal listener still has upstream overflow
counters; no claim of recovering never-accepted kernel events is made.

## Repository and build shape

Keep the provider integration in CyberField under a narrow directory such as
`integrations/tetragon/`:

- a pinned upstream commit and checksum;
- a minimal startup hook immediately before external gRPC `Serve` and a small in-process filtered WAL package;
- a reproducible sensor Dockerfile/build script producing an explicit image;
- protocol tests and an upstream-patch applicability check.

Do not vendor the whole SysArmor endpoint or change Sysbox runtime ownership.
Use the verified `Server.GetEventsWG` in-process stream interface directly with
a custom `Send` implementation; do not assume the stock JSON encoder propagates
errors correctly. (Fetching `pkg/exporter/exporter.go` timed out during audit.)
A WAL write failure must stop/mark unavailable the capture path, not only log an
encoding error and continue silently. Disable aggregation/rate limiting on this
WAL path because both can change event completeness before commit.

CyberField changes belong in `cmd/cyberfield-obs`, a reusable archive adapter,
Compose sensor mount/image wiring, readiness/metrics and contract/E2E tests.
The source directory is writable only by the sensor; consumer mounts are
read-only except for their separate cursor/destination directories.

## Acceptance matrix

- Collector stopped for 30 seconds, sensor alive: marker events are filtered,
  committed source-side, then consumed after restart with unchanged IDs.
- Kill consumer after Loki acceptance but before its cursor: stable event IDs
  permit deduplication and no committed canonical event is lost.
- Restart the sensor: epoch and sequence continuity survive; a partial tail is
  never published; sensor-down time is reported as unavailable.
- Host marker and parent-only container marker: neither appears anywhere on
  disk, including source WAL and diagnostic logs.
- Container removal followed by delayed exit: cached exact ownership is used;
  PID reuse, missing namespace or multiple ID matches never cross topology.
- Docker API unavailable, source fsync failure and quota full: explicit failure
  status/counters, no silent skipped acceptance or unacknowledged deletion.
- Slow downstream Loki has no effect on source commit or archive catch-up.

A real test must stop the **CyberField collector process/container**, not merely
pause Loki. A unit test moving records between two Go readers is not sufficient
proof of the source boundary.
