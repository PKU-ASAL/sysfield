# Native query, source delivery and tunnel compatibility

> 历史审查记录：路径、命令与验收结论对应文档日期，不作为当前操作指南。现行文档见[文档导航](README.md)。
The Grafana gateway permits native read-only JSON POSTs to exactly
`/grafana/api/ds/query` and `/grafana/api/frontend-metrics`. It requires the
configured exact browser Origin, JSON media type, and same-origin (or absent)
Fetch Metadata; ordinary session, current Match, retirement and organization
checks still apply to every request. Other Grafana mutations remain denied.
`CYBERFIELD_AUTH_ORIGIN` must be an HTTP(S) origin without a path, query or user
info. This adapter does not disable the platform's CSRF or bearer checks.

Docker 28+ may drop unpublished bridge destinations in raw PREROUTING before
DOCKER-USER is evaluated. The WireGuard data plane owns one narrowly scoped raw
rule: only decrypted traffic entering cfwg0 from the tunnel pool to the campaign
pool can continue to ordinary filtering/NAT. Peer allowed-IP checks happen
before TUN injection; management and inter-team negative tests remain required.
The Docker guard on other interfaces is neither removed nor globally relaxed.
See https://docs.docker.com/engine/network/firewall-iptables/ .

Loki replay caches a verified committed-prefix manifest only for one pass, then
reloads it on the next pass. Batches are bounded by 2048 records and 1 MiB.
Sealed extent hashes, missing-file errors and durable cursor commits are
unchanged. Never reset a cursor, delete source files, or widen a committed prefix
to drain a backlog. Observe pending bytes until zero and check an old marker via
the authenticated query path before calling recovery complete.

Isolated E2E pre-open readiness accepts inactive queued assignments and
selected-but-absent gone assignments, with no outcome and an independent
authoritative cleanup-inventory probe. Active denotes selection, not resource
liveness; a projected phase alone is not proof that resources are absent.
Observation E2Es require E2E_OBSERVATION_STORAGE_ROOT on a dedicated disk and
bind-mount a fresh run-owned directory, retaining its logs after unmounting.

Offensive acceptance follows every canonical export continuation until the final
complete checkpoint. It verifies one immutable snapshot and unique event byte
positions, still requiring both generation markers, stale-flag rejection and
cleanup. A bounded first chunk is not assumed to be the entire snapshot.

Daemonized services may fork after their launcher execs and exits (for example
`php-fpm -D`). Process SLA therefore accepts verified native kprobe/tracepoint
subject activity as positive lifetime evidence, still requiring the exact node,
binary and optional arguments. Parent objects never establish liveness.
Terminal exec IDs are retained in version-4 consumer snapshots so delayed
activity cannot resurrect an exited process. The candidate terminal set is
bounded at 100000 identities; capacity failures preserve the cursor and fail
health explicitly rather than silently evicting evidence. Version-1/2/3 offsets
remain supported and are not rewound.

A forked service child can exec a helper without an EXIT for its inherited image.
Version-4 snapshots retain bounded per-topology/PID native image start-time floors:
a newer exec/kernel/exit subject replaces the old image, and older delayed activity
cannot revive it. PID reuse is admitted only with a newer native start time.
This fixes the reproduced java -> jspawnhelper -> git lifecycle; canonical
records and production consumer offsets are never rewritten or rewound.

Zero perf/ring/notify overflow does not prove complete native process metadata.
Acceptance also records the ProcessExit event-cache metadata-error delta; an
already-incomplete historical stream cannot reconstruct a missing exit.
Historical derived-state correction requires archived+cleanup-complete records,
authoritative empty Sysbox inventory and no Docker resources, with the original
snapshot and every consumer offset preserved. Never fabricate canonical exits.
The current-run clean lifecycle must converge without such a correction.
Downgrading the exporter requires its matching backed-up consumer snapshot:
old binaries need not understand version 4.
