# Capture pressure acceptance

Use only the existing proven private Docker daemon runner. The module verifies
its daemon and network namespace before its observation fixture creates a stack.
Keep ordinary host capture disabled as an execution target.

Generate harmless `/bin/true` invocations carrying unique sequence arguments in
one owned challenge node. Exercise 10, 50 and 100 requested exec/s for 30 seconds
each, paced in 100 ms buckets, then a bounded 500-exec burst. Report actual elapsed
input rate, since shell scheduling and container CPU may undershoot requests.
Count unique marker sequence IDs in committed manifests and Loki. Compare
sensor loss counters and collector commit counts/last-commit lag before/after;
sample collector diagnostics every two seconds. Allow at most 120 seconds for
backlog drain, retaining missing sequence totals as failure evidence.

Only aggregates and test-owned marker sequences enter the pressure report.
Archive scanning respects committed watermarks; HTTP queries use exact topology
and marker filters. Report only the highest completely verified offered stage,
not a production capacity SLO or proof that global sensor events never drop.

Add a separate Go durable-writer benchmark using 1/16/256-record batches to
measure local fsync-inclusive throughput. Existing publication barrier and quota
regressions remain mandatory. Neither benchmark nor mocks replace real sensor
acceptance. Failure preserves the isolated runner and diagnostics.
