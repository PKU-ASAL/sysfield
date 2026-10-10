# Prequeue A/B acceptance

Run version comparison serially in one private 4-CPU/12-GiB daemon using fresh
labelled stacks: before, after, after, before. Both sensor versions include the
proc-descriptor feedback repair. The after version additionally has prequeue
filtering and stricter Docker response validation; this is version A/B, not a
perfect single-switch experiment. Never change production for these trials.

Each run measures quiet and unrelated-noise stages:300owned marker execs at
requested10/s, plus10000unrelated execs at requested300/s for noise. Capture
actual generator completion, cumulative sensor CPU seconds over equal stage
windows, sampled memory peak, commit lag, fixed loss counters and gate decisions.
Wait at most120seconds after emission for exact archive/Loki/gateway marker-set
agreement. Missing evidence and timeouts fail; retain all failed trials.

Compare CPU and latency by stage and execution order, not aggregate unrelated
and owned query rates. Two repeats are indicative, not a production SLO. Prove
identity churn and inventory unavailability cannot classify unknown as unrelated
with dedicated ownership tests and isolated runtime controls. Report exactly
which checks are real kernel/runtime tests versus unit fault injection.
