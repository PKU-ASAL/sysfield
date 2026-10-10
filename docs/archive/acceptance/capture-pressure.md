# Capture pressure and drain acceptance

This suite measures event delivery, not business lifecycle throughput. It runs
inside the proven private Docker daemon from `scripts/soak/isolated_runner.py`;
production's socket, network and PID namespace are not mounted.

Select `--suite capture-pressure` with the same verified platform, Sysbox, web,
mock-auth and observation images used by the normal isolated suite. It emits
harmless `/bin/true` processes in one owned challenge node: nominal 10, 50 and
100 execs/s for thirty seconds each, then a 500-exec burst and a low-rate recovery
control. Actual input rate is measured; spawning processes and scheduling can
make it lower than the requested rate. Each stage has distinct marker sequences.
These are exec rates, not total sensor events/s: file-open and exit events amplify
the workload, and Tetragon sees host activity outside the test node.

The report compares exact subject marker sequences with committed manifest
ranges and Loki query results. It records committed-event deltas, capture lag,
source kernel/ring/subscriber loss counters and bounded drain time (120 seconds).
Malformed responses, missing diagnostics or a failed generator fail the test;
HTTP success alone is never completion evidence.

Default mode requires all stages to satisfy complete delivery and zero loss.
Explicit `--capture-discovery` measures the overload boundary: high stages may
record `verified=false` and continue, but the first low-rate control and final
recovery control must pass. `complete` means all measurements completed;
`all_stages_verified` is a separate result. Never present successful discovery
execution as a claim that every input rate is supported. Sensor counters describe
all observed activity, so observed loss is not attributed to one marker without
additional evidence.

## Recorded baseline and replay correction

Evidence: [capture pressure baseline](../evidence/2026-10-07-capture-pressure-baseline.json).
The original live-subscription version delivered all 300 markers at actual
9.13 execs/s with no observed source losses, but took 63.97 s after generation to
drain. At actual 45.46 execs/s, all 1500 markers reached the committed archive, while
only 1471 reached Loki within 120 s. Source loss counters remained zero. This was a
downstream backlog, not failure of initial durable capture.

The replay loop imposed a one-second delay after each 256-record/1 MiB segment
batch even when it advanced a checkpoint. It now immediately starts the next
fair pass after progress, sleeps only when caught up, and retains bounded
backoff on failures. A deterministic 600-record regression proves the backlog
is delivered before the first idle wait; checkpoints remain post-ack and
cancellation is checked between sends. One malformed segment still causes a
pass-level backoff; per-segment error scheduling is not claimed solved here.

With continuous replay, the low-rate drain fell to 5.24 s with complete marker
coverage and no source loss. The next actual 41.47 execs/s stage reached 1455/1500
in both archive and Loki and reported 13611 subscriber losses. This is a real
capacity limit under that constrained run, not proof that durable writes lost
already committed events. Higher-rate stages were not reached in this strict
run. Source-local persistence candidates must rerun the same workload and report
both loss and backlog, not reuse the business soak result as capture evidence.

Source kernel loss and downtime before first commit remain outside replay
recovery. More buffering only changes burst tolerance; sustained production
rates require measured headroom, drain time and monitoring. Local batched-fsync
microbenchmarks are available in `observationarchive/pressure_test.go`, but do
not include sensor, attribution, Docker lookup, Loki or disk contention costs.
