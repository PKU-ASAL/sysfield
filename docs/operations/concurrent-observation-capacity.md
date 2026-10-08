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

## Actual 2026-10-08 results

The final complete staircase passed in 227.99 seconds after fixing proc-open
feedback in the pinned source. All four concurrent readers had zero failures,
and source loss deltas were zero at every stage. Counts matched in archive,
Loki and authorized gateway.

| Stage | Actual exec/s | Markers | Loaded-team worst page P95/P99 | Drain |
| --- | ---: | ---: | ---: | ---: |
| 10 | 9.17 | 300 | 0.122/0.151 s | 1.25 s |
| 50 | 43.58 | 1500 | 0.092/0.144 s | 2.83 s |
| 100 | 81.69 | 3000 | 0.085/0.120 s | 23.79 s |
| burst | 210.47 | 500 | 0.018/0.018 s | 9.62 s |
| recovery | 8.67 | 100 | 0.116/0.138 s | 2.10 s |

This is not a stable 82 exec/s guarantee. The preceding strict run on the same
4-CPU/12-GiB shared host passed 9.33 and 43.12 exec/s, but failed at 78.10 exec/s:
2,819/3,000 markers and 18,101 subscriber drops, despite zero query failures.
The repeated passing medium tier around 43 exec/s is the conservative reference;
high-tier variability and source precommit loss remain a capacity limit to plan
around. The final run used discovery mode to reach burst/recovery, but all of its
stages independently satisfied the original pass conditions; earlier failures
were neither discarded nor relabelled as successful.

Earlier runs preserved in the evidence also show the feedback fault: the old
sensor received 215/300 low-tier markers with 991,732 subscriber drops. Fixing
only the inner sensor improved this to 253/300 with 153,801 drops while the old
host sensor still generated feedback. After updating the host sensor, a 20-second
idle diagnostic fell from 163,070 sensor events/19,996 drops to 731 events/zero
drops. Source lookup now reuses bounded read-only proc descriptors while reading
fresh cgroup contents; no ownership result is cached.

The initial test-only missing `/replay-metrics` request failed before any pressure
stage; it was fixed with a regression test. Private run logs and per-page samples
are retained under `.tmp/capacity-evidence-20261008`; published evidence includes
all measured success/failure stages without event payloads or session data.
