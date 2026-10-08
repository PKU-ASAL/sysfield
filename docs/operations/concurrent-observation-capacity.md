# Concurrent observation capacity acceptance

This acceptance combines the real source archive, Loki ingestion and authorized
business query pages. Run it only through the private Docker daemon harness;
production resources are not fixtures. Use the release's verified backend,
Sysbox API/agent, web and sensor images, recorded by immutable image IDs.

The workload retains the existing requested 10/50/100 exec/s stages, 500-exec
burst and 10-exec/s recovery control. Measured rates use actual elapsed emission
time; an exec is a marked command, not one captured event. Team 0 emits markers.
Each team has two independent cookie-authenticated readers, so team 0 measures
reads under write pressure while other teams are isolation/read controls, not
additional writers. All readers run during each emission stage and terminate
under explicit traversal, page, iteration and join budgets.

Evidence includes individual successful page latencies, response bytes, per-team
and per-reader P50/P95/P99, success and failure sample counts, failure reasons,
source loss counters, capture lag, archive size and replay backlog. Quantiles
cover successful pages only: consult the failure rate alongside them. Small
sample P99 values must not be presented as statistically strong production SLOs.

A stage passes only when source loss counters do not increase, every reader has
completed traversals without errors, and the archive, direct Loki query and
complete authorized gateway pagination return exactly the generated marker set
within the original 120-second drain window. Unknown, malformed, failed or late
queries are not zero records and never count as a complete result. A stopped
reader before write completion fails the run. The default run requires every
stage; optional discovery mode does not turn unknown evidence into capacity.

The benchmark's socket timeout is five seconds and traversal deadlines are
checked before and after each page. A socket timeout is not a hard streaming
wall-clock deadline. The trusted gateway has its own 15-second upstream budget;
late responses fail measurement rather than extending the drain acceptance.

The isolated host budget is 4 CPUs and 12 GiB with no extra swap. These short
staircase stages certify the observed workload and recovery, not a 30-minute
capture soak or a universal production capacity limit. Keep the separate prior
10-team/30-minute lifecycle acceptance distinct from this query workload.
