# Filtered durable Tetragon source

The pinned sensor owns the existing sysfield-match observation archive. The
`observation-consumer` service (`cyberfield-obs` binary) is a reader only; no second live-capture fallback ships.
`prepare.py` copies the repository's canonical archive/source packages into the
pinned upstream build tree and changes only their module import prefix. The
small startup adapter subscribes inside the sensor before external gRPC is
served. Native unfiltered file export is explicitly refused.

Build the daemon without rebuilding upstream BPF programs:

```sh
curl -L https://codeload.github.com/cilium/tetragon/tar.gz/refs/tags/v1.0.0 -o /tmp/tetragon-v1.0.0.tar.gz
python3 integrations/tetragon/build.py /tmp/tetragon-v1.0.0.tar.gz /tmp/source-candidate
```

The tool verifies the archive SHA256, bounds Go compilation to two workers,
compiles a static binary and runs the embedded sink failure regression. Output
`source-build.json` records upstream identity, integration tree hash and binary
hash. The Dockerfile reuses matching BPF/runtime assets by digest and replaces
only `/usr/bin/tetragon`. Image construction and deployment are separate steps.

Runtime configuration:

- `CYBERFIELD_OBS_DIR`: canonical root, normally `/data/campaigns`.
- `CYBERFIELD_OBS_MAX_BYTES`: retained JSONL quota, default 8 GiB.
- `CYBERFIELD_HOST_PROC`: read-only host process view, normally `/host/proc`.
- Docker socket: read-only mount; ownership lookup uses HTTP GET only with a
  five-second timeout. No docker CLI or event payload logging is used.
- Port 2113 serves `/ready`, `/metrics`, `/capabilities`. Source readiness
  requires the internal subscription, capture loop and the upstream perf-reader
  readiness callback. Default gRPC health is not used as startup proof. Failure closes the
  source and cancels the sensor, letting its service supervisor restart it.

The consumer requires `CYBERFIELD_OBSERVATION_SOURCE_URL=http://tetragon:2113`
and forwards authoritative capture diagnostics; its own process liveness never
implies capture availability. Keep source archive and ownership metadata on the
persistent instance data volume. Preserve independent downstream cursor state.

A stopped sensor still means missing capture; only committed archive records are
durable. See the [observation contract](../../docs/architecture.md#观测归档) for loss counters
and attribution limits; source downtime requires separate isolated acceptance.

Storage safety requires `CYBERFIELD_OBS_HOST_PATH` (exact host mount point),
`CYBERFIELD_OBS_MOUNTINFO` (host PID 1 mountinfo), and `CYBERFIELD_OBS_VOLUME_ID`
matching `.cyberfield-observation-volume` on the dedicated filesystem. Missing,
system-device, read-only, overlay and memory-backed mounts refuse capture.
`CYBERFIELD_OBS_MIN_FREE_BYTES` defaults to 128 MiB as a warning threshold.
Private `/health` returns source/storage readiness and immutable capacity
snapshots; the monitor revalidates every five seconds outside queue callbacks.
Rebuild this pinned integration before rollout. See the [storage guide](../../docs/observation-storage.md)
for provisioning and sampling/retention limitations.

The source now runs a retired-segment sealing pass every minute while holding
exclusive archive ownership. Open segments are skipped; hashes run outside the
append mutex. Shutdown joins this maintenance loop before releasing ownership.
Sealing errors are retried and reported by `cyberfield_observation_seal_failed`;
PostgreSQL and compression are never part of the source callback.

Final attribution is also performed on typed, dequeued events before protobuf
JSON encoding. This is the same authoritative ownership/PID resolver used by
capture, not a new pre-queue filter: unknown/shared subjects still enter the
queue and the queue callback remains IO-free. The capture loop checks ownership
again and remains the sole durable writer. The pre-encoding decision counters
are diagnostic only; upstream queue and perf-buffer loss counters remain the
capture-loss evidence. Record before/after deltas under load, not just counters
reset by restarting a sensor.

Owned process records carry `process.cyberfield_node` only when Docker's
`sysbox.resource_type=sysbox_node` and `sysbox.resource_name` labels establish
it. The field is reserved, overwritten from verified ownership and omitted when
unknown; neither container-name guesses nor event-supplied values are trusted.
Persisted ownership records permit additive node enrichment for old full IDs,
without changing a known topology/node. Process SLA consumers require this node
identity and retain every matching service per exec ID, including overlapping
service declarations; exit removes that exec ID's associations only.

A real 45-node cold start also exposed durable-writer backpressure on the
independent data disk. Capture now groups up to 2048 records / 8 MiB per commit,
retaining data fsync → manifest fsync → directory fsync publication. The 100 ms
flush timer starts with a nonempty batch and is disarmed after a flush: a tick
that expires during slow disk IO must not immediately force another tiny
commit. No record, checkpoint or integrity check is skipped.

The bounded subscriber queue is 262144 entries. Its Go runtime uses GOGC=200
and a 4 GiB soft memory budget to limit repeated scanning of queued protobufs.
These absorb bursts, not substitute for throughput: acceptance must recreate
all 45 nodes and compare loss counters within the same sensor process. Failed
load-run metrics and committed logs must be retained separately, not erased by
a restart or presented as a successful acceptance run.
