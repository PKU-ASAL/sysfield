# R2–R7 resource execution acceptance

Date: 2026-10-07. Status: **review branches, not merged or deployed**.

## Delivery map

| Phase | Pull request | Boundary |
| --- | --- | --- |
| R2 | [#40](https://git.pku.edu.cn/oslab/cyberfield/pulls/40) | Ordered lifecycle/ownership row locks, eligibility guards, intent revisions, atomic archive invalidation |
| R3 | [#41](https://git.pku.edu.cn/oslab/cyberfield/pulls/41) | Bounded strict Destroy/Observe/Inspect/Delete ports; modern cleanup retains server safety checks |
| R4 | [#42](https://git.pku.edu.cn/oslab/cyberfield/pulls/42) | Intent-scoped operation identity, CAS steps, unfinished-topology exclusion, retry backoff and deletion recovery |
| R5 | [#43](https://git.pku.edu.cn/oslab/cyberfield/pulls/43) | Fair campaign/team coordinator, explicit inner ports and peer-specific package compensation |
| R6 | [#44](https://git.pku.edu.cn/oslab/cyberfield/pulls/44) | Experimental bounded fair scheduling, in-scope indexed reads, shared cross-entry ownership, production admission blocked |
| R7 | [#45](https://git.pku.edu.cn/oslab/cyberfield/pulls/45) | Integrated tests, upgrade rehearsal, rollback checks, synthetic isolation measurement and release documentation |

R1 remains [#39](https://git.pku.edu.cn/oslab/cyberfield/pulls/39), the shared
consumer-protocol baseline. Stacked PRs include explicit dependency branches;
review and merge foundation PRs before retargeting their consumers.

## Corrections found during integration review

Initial isolated tests were insufficient. Review reproduced and corrected:

- A same-generation second suspension reused a completed destructive key. Keys
  now include durable suspension revision; reactivation preserves the old
  suspension revision while advancing business intent.
- Package build and compensation reacquired the same non-reentrant scope.
  Assembly now calls explicit inner grant/revoke and compensates only its peer.
- Predicate checks did not lock lifecycle rows against concurrent archive.
  Writers now hold campaign/team/assignment locks through commit.
- Scoring and credential issuance acquired assignment before team, the reverse
  of activation. A real PostgreSQL wait-graph test reproduced both inversions;
  their lock ordering was corrected without changing business policy.
- New runtime observations lacked strict operation-kind/identity and trailing
  payload validation. Modern methods now validate identity and bounded bodies;
  modern metadata deletion does not force removal of live resources.
- Queued reconcile snapshots were read outside admission. A single-ID reload now
  occurs inside the resource scope; cancellations become explicit results.

These corrections are normal additional commits, not hidden amendments to
published migration history. No PR in this stack has been merged. Migrations
006/007 are new, while 001–005 remain unchanged.

## Executed validation

- R2 full Go on fresh PostgreSQL passed; full database race suites passed.
  Latest scoring/credential inversion regression first failed both cases,
  then passed; its fresh PostgreSQL race suite took 14.929 seconds.
- R3 focused adapter/contract tests passed, including malformed
  responses, identity mismatch and non-force metadata cleanup semantics.
- R4 real PostgreSQL operation identity/CAS/unfinished topology/retry tests and
  application crash-point/cancellation tests passed under race detection.
- R5 actual Server → provision → grant wiring tests cover successful build and
  failed save with exact peer cleanup. Coordination panic/cancel/fairness tests
  and affected race suites passed.
- R6 full Go and affected race suites passed. Modern Apply/Create/Rebuild tests
  prove refusal rather than successful execution. API startup rejects enabled.
- R7 combined R2–R6 fresh PostgreSQL full Go suite, vet and make check passed.
  All affected application, HTTP and command race suites passed. Python CLI and
  harness tests: **245 passed, 3 explicit skips**.
- Upgrade rehearsal creates its own random database, applies 001–005, seeds a
  pending suspension, applies 006/007 twice, and recovers the original run/key
  through a new repository. This passed on real PostgreSQL.
- A separate executable compiled from `382c468` used the old migration runner
  against the new disposable schema and correctly rejected unsupported 006/007.
  No migration rows or runtime records were removed to force a downgrade.

## Real provider E2E

The first auxiliary run began on the R2–R5 integration and continued while R6
integration was finishing. It is not final-head evidence. Result: **14 passed,
2 observability failures**, 1119.25 seconds. Competition, switching, access
isolation, restart recovery and backup restore passed. The failed assertions
were a missing process_exec marker in the topology file and an exited process
metric remaining nonzero.

Tetragon diagnostics recorded `lost=9832` in that sensor run; the affected
sleep had exec but no exit, while later restart probes had both. This supports
event loss/startup delivery as a cause candidate, but does not distinguish kernel
loss from consumer subscription timing. A pre-existing host blackbox port also
conflicted with the test blackbox; that job does not explain the process-event
failures. No production service was stopped to make tests pass.

A second, frozen-head run on `de4feac` completed with **16/16 passed** in
1033.52 seconds (17m13s). There was no concurrent build/test workload during
observation, and assertions and one-shot probes were unchanged. Both initial
failures passed on the new stack; this is consistent with delivery loss under
load but does not prove its precise cause. Both runs are retained. Neither run
proves modern-mode readiness.

The final scoring/credential lock-order patch was then integrated and verified
with its real PostgreSQL race regression plus a fresh database full Go suite.
It changes only lock ordering; the provider E2E SHA above intentionally remains
explicit rather than claiming the later commit was the one run there.

Both E2E stacks were removed: no E2E containers, networks, volumes, cfwg0 or
reference-contestant namespaces remain. Other deployment resources were not
removed. Temporary unit-test PostgreSQL is removed after final validation.
Raw local logs: `/tmp/cyberfield-resource-r7-e2e` and
`/tmp/cyberfield-resource-r7-final-e2e`; only sanitized summaries are committed.

## Synthetic resource isolation

`BenchmarkResourceTeamProgress`, 20 iterations per group, exercises only ready
assignments with in-memory ports and one 2ms delayed Observe. It does not call
Apply or real providers. For one team the measured target is that same team;
for 10/50 teams it is another team. Results from one run:

| Teams | Workers | Target observation latency p95 |
| --- | --- | --- |
| 1 | 1 / 2 / 4 | 2.284 / 2.355 / 2.326 ms |
| 10 | 1 / 2 / 4 | 2.330 / 0.120 / 0.215 ms |
| 50 | 1 / 2 / 4 | 2.924 / 0.346 / 0.485 ms |

This demonstrates scheduling isolation under the fixture, not production SLOs
or evidence that more workers are always faster. R1's global-gate baseline is
retained for comparison. Correctness tests use barriers/channels, not p95 values.

## Release blockers

1. Sysbox Apply needs a verified durable immutable attempt/replay contract,
   plus a CyberField persisted unknown-admission state and recovery handling.
2. Modern archive must safely consume prior cleanup evidence when a suspension
   already removed metadata, and handle never-created generations without
   treating arbitrary 404 as completion.
3. Modern real provider E2E and performance acceptance have not run because
   production enablement is intentionally refused.

See [public protocol requirements](../design/sysbox-apply-admission-requirements.md)
and [rollout/rollback procedures](resource-execution-rollout.md). Removing the
startup gate alone is not a valid fix. No multi-controller guarantee is made.
