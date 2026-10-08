# Source delivery acceptance — 2026-10-08

The sensor owns the canonical committed archive. The observation service is a
read-only downstream consumer. Real isolated acceptance passed all 12 scenarios
in 202.48 seconds, including stopping that consumer for 30 seconds while the
sensor continues committing, then verifying the same event IDs in Loki.

The tested sensor is `cyberfield-tetragon-source:491b897`, compiled with Go
1.26.1 from pinned Tetragon v1.0.0. Upstream, integration-tree and binary hashes
are recorded in the [machine-readable evidence](evidence/2026-10-08-source-capture-pressure.json).
The consumer image is `cyberfield:source-consumer-candidate`, built from
`f3604b3`; subsequent runtime code changes affect only the sensor integration.

## Measured load

This was a private nested Docker daemon capped at 4 CPUs and 12 GiB, not a
production capacity SLO. Rates count marked execs, not total captured events.

| Stage | Actual exec/s | Archive / expected | Loki / expected | Sensor losses | Drain |
| --- | ---: | ---: | ---: | ---: | ---: |
| Low | 9.17 | 300 / 300 | 300 / 300 | 0 | 1.19 s |
| Medium | 45.35 | 1500 / 1500 | 1500 / 1500 | 0 | 2.49 s |
| High | 83.66 | 3000 / 3000 | unknown | 0 | not verified within 120 s |
| Burst | 223.98 | 500 / 500 | 500 / 500 | 0 | 9.21 s |
| Recovery | 9.13 | 100 / 100 | 100 / 100 | 0 | 1.65 s |

The high stage had 11 timed-out Loki queries. Earlier runs also observed Loki
push 429 responses; checkpoints remain pending for retry. All 3000 high-stage
markers were committed, but this does not prove timely downstream completion.
The supported measured lower bound is 45.35 exec/s; no upper capacity boundary
was established. The short burst is not evidence of a sustainable 224 exec/s.

The measurement run used harness `f2ebd38`, which incorrectly returned exit 0
when discovery encountered unknown downstream results. The stored measurements
were reclassified with `46826ed`: `inconclusive=true`, `complete=false`,
`all_stages_verified=false`, `capacity_boundary_found=false`. Do not count that
original exit as a passing capacity acceptance. Regression tests now reject
unknown results, malformed success responses and deadline ambiguities.

Earlier external-consumer measurements are preserved in
[capture-pressure.md](capture-pressure.md); they are not results for this source
implementation. The final source showed zero observed precommit loss at every
measured stage. Sensor downtime, kernel/perf overflow and internal subscription
overflow before commit remain outside the durability guarantee.

## Subsequent query diagnosis and repair

The original high-stage outcome above remains inconclusive. Later analysis of
both retained Loki logs found an explicit transport error: the querier completed
in roughly 17–25 ms, but responses exceeding the default 4 MiB internal gRPC
receive budget could not reach the frontend. HTTP clients consequently timed out.
This is concrete evidence of a message-size failure, not a measured CPU or disk
capacity ceiling. Ingestion 429 responses remain a separate write-side symptom.

PR #60 sets finite 32 MiB send/receive budgets; PR #61 introduces authorized,
bounded query pages. An isolated same-input comparison now returns 3,000 records
and 6.2 MB in 0.156 seconds, and the real gateway reconstructs them across 20
pages without skipping timestamp ties. See
[query pagination acceptance](observation-query-pagination.md). These checks
repair and verify query delivery, but do not retroactively change the original
full capture staircase result or establish a new sustained capture SLO.
