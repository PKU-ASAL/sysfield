# Filtered durable Tetragon source

The pinned sensor owns the existing CyberField observation archive. The
`cyberfield-obs` process is a reader only; no second live-capture fallback ships.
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
durable. See the source-delivery design for loss counters, attribution limits
and the required real collector-stop acceptance test.

Storage safety requires `CYBERFIELD_OBS_HOST_PATH` (exact host mount point),
`CYBERFIELD_OBS_MOUNTINFO` (host PID 1 mountinfo), and `CYBERFIELD_OBS_VOLUME_ID`
matching `.cyberfield-observation-volume` on the dedicated filesystem. Missing,
system-device, read-only, overlay and memory-backed mounts refuse capture.
`CYBERFIELD_OBS_MIN_FREE_BYTES` defaults to 128 MiB as a warning threshold.
Private `/health` returns source/storage readiness and immutable capacity
snapshots; the monitor revalidates every five seconds outside queue callbacks.
Rebuild this pinned integration before rollout. See the operations storage gate
for provisioning and the sampling/retention limitations.

The source now runs a retired-segment sealing pass every minute while holding
exclusive archive ownership. Open segments are skipped; hashes run outside the
append mutex. Shutdown joins this maintenance loop before releasing ownership.
Sealing errors are retried and reported by `cyberfield_observation_seal_failed`;
PostgreSQL and compression are never part of the source callback.
