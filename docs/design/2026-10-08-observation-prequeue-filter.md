# Competition event filtering before the archive subscription queue

Implement the approved narrow Docker-source optimization. VM/SysArmor telemetry,
new capture protocols, new WALs and lifecycle admission gates are out of scope.
The canonical archive and consumer/query contracts remain unchanged.

The pinned Tetragon archive subscriber installs an optional per-listener
predicate invoked before Notify attempts its channel send. The predicate
extracts only the event subject's typed container and namespace identity and
queries an immutable in-memory ownership snapshot. It performs no Docker/FS I/O,
JSON encoding or blocking registry updates. Other listeners keep upstream behavior.

A source-owned asynchronous registry refreshes bounded Docker inventory and
verifies full container IDs and namespace identity. A known unrelated container
with matching namespace may be excluded before queueing. Owned, unknown, new,
ambiguous-prefix, host-PID and expired/unavailable-identity cases continue to the
existing pre-storage ownership verification. Absence is not proof of unrelated
ownership. Errors invalidate negative evidence; the early filter fails open into
the current precise filter, never into unclassified durable storage.

This deliberately avoids a separate unknown-event queue and startup handshake.
It reduces known irrelevant container traffic before JSON encoding/queue use;
it does not promise that only competition records ever enter memory or that
unidentified host events/precommit overflow disappear. Final ownership checks
remain authoritative. Readiness/metrics distinguish archive capture from early
filter availability; bounded counters report allowed (including unknown) and excluded decisions
without IDs or error strings as labels.

Validation: red/green source registry tests for new and deleted containers,
namespace mismatch, ID prefix ambiguity, transient failures, expiry and bounded
state; pinned-upstream listener tests prove excluded traffic does not consume
channel capacity or overflow counters, and normal listeners are unchanged.
Build the pinned daemon and run real isolated observation and concurrent pressure
acceptance, explicitly confirm an unlabelled workload increases prequeue exclusion
without entering archive, and preserve failed stages. No fault injection on the
production data plane. Review before publishing the tested sensor image.
