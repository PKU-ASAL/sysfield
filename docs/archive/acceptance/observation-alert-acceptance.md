# Observation alarm fault acceptance

Observation expectation is a static deployment fact exposed independently by
resource-exporter `/observation-config`. The instance launcher derives it from
the enabled profiles. It does not depend on capture, replay or process-exporter
remaining online. An unavailable expectation endpoint has its own alert.

Replay scans use committed manifest watermarks, validate referenced files and
check cursor bounds. Failed scans mark diagnostics unavailable and retain prior
gauges as unknown. Loki delivery errors increment errors but do not invalidate a
successful backlog scan. A continuously nonempty backlog keeps its original
pending-since timestamp even when some checkpoints advance. Last-success records
actual durable checkpoint progress rather than an empty or incomplete poll.

The backlog expression requires age over five minutes, then a five-minute `for`;
therefore first firing requires roughly ten minutes plus scrape/evaluation delay.
Capture/replay unavailable alerts hold for two minutes. Existing commit-lag values
only count while new commits arrive, so an old delayed batch does not alarm forever
on an idle archive. Sensor loss uses new counter increases; quota remains >90%
for two minutes. These are operator defaults, not throughput guarantees.

## Validation layers

Go regressions cover manifest watermarks, unpublished tails, missing referenced
segments, malformed manifests, corrupt cursors, partial successful replay, and
unavailable Loki with a still-authoritative backlog. Promtool evaluates production
expressions and hold times with simulated input series for quota, active/idle
commit lag, continuous backlog and clearing, expected services missing together,
configuration endpoint failure and restoration, and disabled observation profiles.
These rule tests do not claim actual wall-clock service outages.

The separate real private-daemon test uses the verified source and actual
PostgreSQL/Loki/Prometheus/gateway. It stops only its own Loki, confirms a new
marker reaches the canonical archive, waits for the original ten-minute backlog
alarm, restores Loki, confirms marker queryability and zero backlog/alert removal.
Then it stops its own sensor, replay and process-exporter together, waits for
capture and replay availability alarms, and restores them to verify resolution.
Production services are never fault fixtures. All stopped services are restarted
in test cleanup, then campaign archive verifies authoritative resource removal.

## Actual acceptance

The real fault test passed in887.27seconds. Backlog fired at an actual age of
615.34seconds. After Loki restarted, the archived marker was queryable in20.49s,
and backlog/alert clearing followed in5.01s. With all three observation processes
stopped, capture and replay unavailable alarms fired after the normal holds
(capture observed at150.08s including sampling). Restarting them cleared both
alarms with valid capture/replay diagnostics in30.13s. Campaign/resource cleanup
passed and no internal test containers remained.

Two defects were caught before this successful run: delivery failures incorrectly
invalidated a trustworthy scan, suppressing backlog alerts; a manifest containing
missing segment references could be mistaken for empty inventory. Both have
red/green regressions. The initial live candidate was interrupted and cleaned up;
it is not counted as a passing run. The successful run used unmodified production
expressions/hold times, not shortened test thresholds.

Evidence: [observation alert faults](../evidence/2026-10-08-observation-alert-faults.json). Full Go tests and
focused race/vet passed; combined affected Python suite354passed/3skipped.
Promtool rule fixtures additionally verify active/idle lag, quota firing/recovery,
sensor new loss/reset handling, disabled profiles and expectation service loss.
Those fixture cases use simulated time and are not described as real outages.
