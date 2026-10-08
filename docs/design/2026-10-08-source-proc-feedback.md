# Source ownership lookup without file-open feedback

The concurrent pressure run at requested10exec/s (actual9.27) archived only
215 of300markers and reported991732subscriber drops, with no kernel/ring queue
loss. Authorized query readers had no failures; loaded-team P99 was0.10–0.13s.
This is a precommit source failure, not the previously repaired Loki transport.

A separate20-second read-only diagnostic while the isolated workload was stopped
observed163070sensor-binary events,21693other events and19996subscriber drops on
the existing host sensor. The router's PID fallback reopened `/proc/PID/cgroup`
for each unresolved event. Those opens are themselves traced by the configured
security_file_open probe and can feed events back into the subscriber queue.

The repair caches only read-only file descriptors, never ownership conclusions
or cgroup text. Keys include trusted event ExecID, PID and PID namespace. Each
lookup uses a fresh offset-zero read and preserves namespace checks. At most64
handles are retained for a fixed one-second lifetime; errors, eviction and source
shutdown close handles. Missing or oversized ExecIDs are not cached. Reads grow
on demand up to64KiB, avoiding a fixed64KiB allocation for ordinary short records.
No process is excluded by binary name, host namespace or path; host-PID scenario
containers remain supported. This is not a general solution to all PID-reuse
races in the pre-existing fallback identity checks.

Unit/race regressions cover fresh content, key separation, expiry, cache limits,
read errors, size limits and shutdown. A real Linux probe in an explicitly
private cgroup namespace moved only its own sleep child between its root and an
owned temporary child cgroup. The same open proc descriptor observed the new
membership and then the original membership after return. The labelled temporary
container and child group were removed. `scripts/diagnostics/proc_fd_migration_probe.py`
repeats this probe without production mounts or networking.

Candidate sensor validation and the repeated identical pressure workload must
be recorded separately; do not infer restored capacity from the unit tests alone.
