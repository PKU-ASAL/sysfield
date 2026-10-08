# Prequeue filtering A/B acceptance

This comparison uses the same private Docker daemon, 4 CPUs/12 GiB, backend/web,
scenario and generated command counts, with a fresh owned stack per trial.
Production is not paused or modified. Before uses the cgroup-descriptor-fixed
sensor76d7a76; after uses the prequeue sensor d72da5b. The after image also has
stricter Docker response validation, so this is a version comparison, not a pure
single-switch benchmark. Both variants share the host kernel with production;
background variance is possible and CPU includes all sensor work.

Each stage emits300owned markers at requested10exec/s. The noisy stage adds
10000unrelated `/bin/true` commands from a control container at requested300/s.
Actual elapsed runtime and cumulative sensor CPU nanoseconds are measured;
average cores uses the actual first/last stats sample interval. Report total CPU
and cores separately because faster generators can complete the fixed workload
in different wall-clock times. Memory peaks are sampled, not absolute peaks.
Commit-lag values are snapshots of latest commit latency, not per-event percentiles.

Every stage requires300/300markers in committed archive, Loki and authorized
business pagination within120seconds, zero new loss counters and no unrelated
marker stored. After trials additionally require gate availability at all
sampled points, valid monotonic decision counters and positive exclusion under noise.
Unknown or inactive treatment cannot support a CPU benefit claim. Payloads,
credentials and query cursors are excluded from published evidence.

Final timing uses A/B/B/A (two runs each) with identical benchmark code. A1 was a
preliminary measurement before exact sample-window/treatment validity checks;
it is retained but excluded from the final paired calculation. No two-repeat
benchmark establishes a production SLO or zero loss under arbitrary load.

Separate after-only controls verify new-container exec/exit, querying after
container deletion, and temporarily unavailable Docker metadata. The latter
pauses only the verified private dockerd, with an independent recovery watchdog,
and checks the daemon remains stopped when the exact delayed `/bin/true` event
is committed. It exercises an already known owned identity, not unknown ownership
while Docker is unavailable. The churn container is a capture fixture with an
existing authorized topology, not a new Sysbox lifecycle acceptance.

The first fault probe was rejected as evidence after review found its generic
marker search could match the launching shell arguments before the delayed
executable ran. The corrected probe requires the exact `/bin/true` subject and
reads only synced manifest watermarks, then verifies dockerd is still stopped
before the watchdog deadline. Its rerun is the only accepted outage evidence.
