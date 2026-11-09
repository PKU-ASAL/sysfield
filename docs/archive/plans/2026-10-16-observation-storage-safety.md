# Observation storage safety implementation

Goal: Prevent canonical capture on an absent/different/system filesystem, expose bounded capacity diagnostics, and retain explicit failure reasons without changing manifests or cursors.

1. Add Linux mount preflight in observationarchive. Match the configured host campaign root against host mountinfo, reject the host root device and memory/overlay filesystems, require rw, compare the mounted device to the container-visible archive root, verify a bounded marker identity, and test actual writable storage with a temporary file and sync. Production Tetragon always runs preflight before starting the source; fixtures keep direct Source construction independent of host mount setup.
2. Sample capacity outside the append/queue path. Publish atomic snapshots of filesystem total/free/available, retained JSONL bytes and quota, recent growth rate and estimated time to capacity. Revalidate mount identity periodically. Reason codes distinguish missing mount, read-only/invalid marker, low capacity, quota exhaustion, capacity probe errors and source unready. Queue-path source filtering remains unchanged.
3. Expose private source /health plus existing Prometheus metrics; no public host paths or credentials. Capture readiness requires sensor/perf readiness and valid capacity evidence. Keep existing loss metrics rather than inferring no loss from storage health. Stop the source on an unsafe filesystem transition; low capacity alone reports warning while bytes remain.
4. Wire explicit host path/mountinfo and marker identity through the Tetragon Compose service without moving archive paths. Document mount provisioning, immutable archive migration prerequisites, default 8 GiB quota, buffer sizing and actual limitations. Update roadmap to separate this delivered safety gate from future seal/compression/remote/reclamation work.
5. Verify simulated mount failures, real temporary-filesystem probes, immutable snapshot races, source status/reason metrics and pinned source preparation/build where source archive is available. Full checks and unit suites; no runtime deployment or destructive cleanup.

Retention durations (24h remote outage, 48h cache, 180d remote retention) remain sizing targets pending measured workload evidence. No local reclamation is enabled in this stage.

## Completed checkpoint

Implemented strict production preflight, five-second background capacity sampling, immutable diagnostic snapshots, source /health, stable failure reasons and retained-byte metrics at idle restart. Source queue filtering and committed manifest/cursor formats are unchanged. No seal/compression/upload/reclamation or public operator UI is claimed.

Verification: focused archive/source tests with race, complete Go suite, make check, Python (405 passed, 3 skipped), and build with VCS stamping disabled passed. The final pinned Tetragon build and embedded cmd/server tests passed; source tree SHA-256 is `8af5d4f00421140333aa751b60a05618f290e97fce84b2c45eec7d0176ff7684`, binary SHA-256 is `6662bd3281934ffdc1091845f8606097a59dc76883f665fc22e03f6d9ed1c696`. Independent review's idle-restart metric finding was fixed and rechecked.

No deployment or real disk-failure E2E was performed. Existing observe instances need an explicitly provisioned dedicated mount, volume marker and rebuilt sensor before rollout. Mount checks prove a separate persistent filesystem/device, not physical disk redundancy. Runtime changes are detected on sampling, not atomically with each append. Retention-duration targets remain unverified sizing goals.
