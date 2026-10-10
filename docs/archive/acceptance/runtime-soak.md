# Isolated runtime stability acceptance

Run the real workload on a private Docker daemon, not another Compose project on
the production daemon. CyberField's WireGuard names, environment subnets and
privileged Sysbox network operations require this stronger boundary.

## Runner

Build `deploy/soak/Dockerfile` as `cyberfield-soak-runner:local`. The runner needs
privilege for its own Docker/network namespaces, but has no host socket, host PID
namespace, host network or host netns mount. It receives only a read-only source
checkout and its own writable evidence directory. Its daemon listens only on its
Unix socket. Preflight compares Docker daemon IDs and network namespace identities
before creating any workload. Limits: 4 CPUs, 12 GiB RAM with no extra swap, 16384
PIDs and rotated container logs. Free disk below 8 GiB fails the run.

Use a new evidence directory outside `/tmp`, which DinD mounts privately. All
images must exist on the outer daemon; preflight records immutable local IDs and
imports them. Platform, web and authentication stub images are explicit, so no
source build happens during measurement. Remaining service image versions come
from the Compose definition. Example (replace tags with your accepted artifacts):

```sh
python scripts/soak/isolated_runner.py \
  --source "$PWD" --artifacts "$PWD/.tmp/soak-evidence/run-001" \
  --sysbox-image sysbox:verified \
  --platform-image cyberfield:verified --web-image cyberfield-web:verified \
  --mock-image cyberfield-soak-mock:verified \
  --load-image postgres:16 --load-image postgres:16-alpine \
  --load-image grafana/loki:3.3.2 --load-image grafana/grafana:11.2.0 \
  --load-image prom/prometheus:v2.54.1 \
  --load-image docker.1ms.run/vulhub/struts2:2.3.30 \
  --teams 10 --duration 1800 --workers 4
```

The 30-minute interval begins after initial readiness. Ten teams repeatedly
switch between distinct immutable scenario revisions and provision access;
one fast assignment resets each cycle. The first cycle holds one slow team's
check for 120 seconds and requires the other nine teams to become ready and
provision before releasing it. Controller/API restarts exercise recovery between
cycles. Agent process-kill effects are validated separately by the Sysbox crash
suite; these restarts are not represented as proof of arbitrary effect replay.

## Evidence and pass conditions

Every approximately five seconds the runner records journal ownership counts and
oldest age, PostgreSQL lock waiters, active leases/packages/subnets, service
RSS/FD/CPU/memory, scenario-container count and filesystem usage. Samples are
sequential; actual timestamps account for query overhead. Switching/provision and
reset durations are recorded by cycle. The final archive must pass authoritative
Sysbox, container and database cleanup checks, and final ownership counts must
all be zero. Failed/blocked operations or operations older than the 900-second
scenario/cleanup budget fail acceptance.

`runner.json` records isolation and image IDs; `samples.jsonl`, `cycles.jsonl`,
`slow-team-proof.json` and `soak-result.json` record bounded evidence. No access
package, credentials, private input or SQL query text is included. Database
history and raw service diagnostic logs remain private local artifacts.

A failed run retains its runner, databases and journal even if best-effort
resource cleanup succeeds. Do not prune the daemon. Inspect its labelled identity
and exact evidence, recover only its resources, then remove it explicitly. Only a
successful run with confirmed cleanup automatically removes the private runner
and its anonymous Docker data volume.

These results measure a capped nested environment. They prove lifecycle stability
for this workload, not production capacity, zero memory growth or a latency SLO.
Retained history naturally grows; resource leak checks concern active ownership
and actual external resources after archive. Compare steady-state samples before
setting production concurrency or broader load targets.

## Recorded first acceptance

The first 10-team/1800-second workload passed in 1957.44 seconds including
setup/cleanup, with 12 full switch/reset cycles and 218 samples (the final
post-archive ownership sample is asserted separately from the JSONL stream).
Nine teams became ready and provisioned while the slow team's gate remained held
for 120.52 seconds. Observed lock waiters and blocked operations peaked at zero;
all final ownership and resource cleanup assertions passed. Whole-cohort
switch/provision median was 68.76 seconds; reset median was 22.27 seconds.
The largest switch batch took 359.73 seconds, so this is not a low-tail-latency
claim. Exact images and distributions are in
[ten-team soak evidence](../evidence/2026-10-07-ten-team-soak.json).

Initial probes found and corrected identical scenario-revision deduplication,
API-order-dependent target choice, DinD's private /tmp mount and host-user access
to root-owned report directories. The completed workload passed; its outer
wrapper initially retained the empty runner because it could not traverse the
private result directory. Reading proof through the runner fixes that false
negative without weakening file permissions. The runner was removed only after
its successful result and empty inner-container inventory were verified.
