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
and checks the daemon remains stopped when the exact delayed `/bin/true` command
has executed. Whether it is committed during that pause is recorded separately.
It exercises an already known owned identity, not unknown ownership
while Docker is unavailable. The churn container is a capture fixture with an
existing authorized topology, not a new Sysbox lifecycle acceptance.

The first fault probe was rejected as evidence after review found its generic
marker search could match the launching shell arguments before the delayed
executable ran. The corrected probe requires the exact `/bin/true` subject and
reads only synced manifest watermarks, then verifies dockerd is still stopped
before the watchdog deadline. The strict rerun did not observe the actual event committed during the pause;
that failure is retained and establishes a real-time delivery limitation. A
separate recovery run checks actual execution during pause and exact exec/exit
commit after restoration; passing recovery must not overwrite the strict failure.

## Measured comparison

| Trial | Version | Quiet CPU seconds | Noisy CPU seconds | Noisy average cores | Markers quiet/noisy |
| --- | --- | ---: | ---: | ---: | --- |
| A2 | before | 24.06 | 50.12 | 1.013 | 300/300 in both |
| B1 | after | 24.97 | 38.32 | 0.768 | 300/300 in both |
| B2 | after | 21.91 | 35.56 | 0.716 | 300/300 in both |
| A3 | before | 26.44 | 47.72 | 0.964 | 300/300 in both |

Mean CPU consumption for the fixed noisy workload fell from48.92 to36.94CPU
seconds (24.48%), and average sensor CPU from0.989 to0.742cores (24.96%). Quiet
CPU averaged25.25 versus23.44seconds (7.15%), with overlapping observations;
this does not establish a strong quiet-workload benefit. Sampled noisy memory
was about409–410MiB before versus400–406MiB after. Maximum sampled commit lag
was1.16/1.72seconds before versus1.87/0.20seconds after: no consistent delay
improvement is claimed. Sampling is not an event-latency percentile measurement.

All eight final stages verified300owned markers in archive, Loki and gateway,
zero increments of all three loss counters, no query errors and no stored noise
marker. The after runs confirmed valid gate samples and positive exclusions.
Thus this experiment shows a CPU benefit under unrelated container noise without
observed owned-event loss at this tested load, not universal losslessness or an
increased sustainable high-load throughput ceiling. Original evidence and both
repeats are retained in [prequeue A/B evidence](../evidence/2026-10-08-prequeue-ab.json).

## Inventory outage limitation

The strict fault test (`faults2`) failed its requirement to observe the delayed
`/bin/true` record durably committed before Docker resumed. Read-only postmortem
found the exact process_exec and process_exit in the completed archive afterward.
The prequeue gate becoming unknown does not eliminate Docker dependencies in final
attribution: pending unrelated identity lookups can delay processing of owned
events. Therefore this release does not guarantee real-time durable delivery
while Docker is inaccessible. A finite outage can recover; a prolonged outage
may still overflow the precommit queue. The additional recovery test records
this distinction explicitly rather than declaring the failed requirement passed.

Final recovery/churn acceptance (`faults4`) passed2tests in80.03seconds. Docker
was confirmed paused for12.05seconds while the delayed executable succeeded;
the exact event had not committed at that instant. After restoration, both
exact exec and exit records committed, the exact executable was queryable and
the gate became available again. New-container exec/exit and query after deletion
also passed. This validates recovery, while explicitly confirming the lack of
real-time durable delivery during the simulated Docker outage. The test uses
cached known ownership; it makes no guarantee for newly discovered identities
while Docker is unavailable. Production was not changed during these tests.
