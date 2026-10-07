# R2–R7 resource execution acceptance

Date: 2026-10-07. **Historical R2–R7 acceptance snapshot.** CyberField PRs
#39–#45 and Sysbox #43 subsequently merged into main. The mode/default and
claim-loss limitations below describe that tested revision; current operation
follows [the single-path release guide](resource-execution-rollout.md).

## Delivery map

| Phase | Pull request | Boundary |
| --- | --- | --- |
| R2 | [#40](https://git.pku.edu.cn/oslab/cyberfield/pulls/40) | Ordered lifecycle/ownership row locks, eligibility guards, intent revisions, atomic archive invalidation |
| R3 | [#41](https://git.pku.edu.cn/oslab/cyberfield/pulls/41) | Bounded strict Destroy/Observe/Inspect/Delete ports; modern cleanup retains server safety checks |
| R4 | [#42](https://git.pku.edu.cn/oslab/cyberfield/pulls/42) | Intent-scoped operation identity, CAS steps, unfinished-topology exclusion, retry backoff and deletion recovery |
| R5 | [#43](https://git.pku.edu.cn/oslab/cyberfield/pulls/43) | Fair campaign/team coordinator, explicit inner ports and peer-specific package compensation |
| R6 | [#44](https://git.pku.edu.cn/oslab/cyberfield/pulls/44) | Bounded fair scheduling, shared cross-entry ownership, durable Apply recovery and capability-gated modern execution |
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
- A reset followed by suspension of the replacement generation selected the
  wrong cleanup intent for an older failed Apply. Old generations now use
  rebuild cleanup; only the current generation uses its suspension revision.
- Sysbox legacy repair/reset/resume could bypass active keyed operation
  admission. They now share the topology lock and reject conflicting admission.
- Queued reconcile snapshots were read outside admission. A single-ID reload now
  occurs inside the resource scope; cancellations become explicit results.

These corrections are normal additional commits, not hidden amendments to
published migration history. No PR in this stack has been merged. Migrations
006/007/008 are new, while 001–005 remain unchanged.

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
- R6 full Go and affected race suites passed. Modern Apply/Create/Rebuild use
  persisted admission and recovery; startup checks the strict Sysbox capability
  contract before database connection or migration. Assertion failures retain
  their existing no-automatic-rebuild policy.
- R7 combined R2–R6 fresh PostgreSQL full Go suite, vet and make check passed.
  All affected application, HTTP and command race suites passed. Python CLI and
  harness tests: **269 passed, 3 explicit skips**.
- Upgrade rehearsal creates its own random database, applies 001–005, seeds a
  pending suspension, applies 006/007/008 twice, and recovers the original run/key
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
load but does not prove its precise cause. Both runs are retained. These two runs cover legacy mode.

The final scoring/credential lock-order patch was then integrated and verified
with its real PostgreSQL race regression plus a fresh database full Go suite.
It changes only lock ordering; the provider E2E SHA above intentionally remains
explicit rather than claiming the later commit was the one run there.

Both E2E stacks were removed: no E2E containers, networks, volumes, cfwg0 or
reference-contestant namespaces remain. Other deployment resources were not
removed. Temporary unit-test PostgreSQL is scoped separately from deployment data.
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

## Modern provider acceptance

Sysbox prerequisite [#43](https://git.pku.edu.cn/oslab/sysbox/pulls/43), commit
`217888b`, implements keyed durable Apply, input rehydration, authoritative cleanup
inspection and capability negotiation. Both API and agent use the tested image
`sysbox:durable-apply-217888b` (local image ID
`sha256:cbf301a7a5678f070d59034f20f736b731d74d4bf22001ce0c7cf4df81f026cf`).
CyberField implementation head `121fc4a` was tested with enabled mode and 4 workers:

- Core competition and access isolation: **5/5 passed**, 418.04 seconds.
- Real cross-team progress and Sysbox API restart: **1/1 passed**, 109.70 seconds.
  A slow team holds a node check while another team resets, reaches ready and
  provisions access. API restart preserves journal ID, key, run, input digest and
  deadline. Replay rehydrates the same run, then both teams archive and all
  generations satisfy cleanup assertions. The proof artifact contains safe
  identities and booleans, never private inputs.

Logs: `/tmp/cyberfield-resource-r7-modern-e2e` and
`/tmp/cyberfield-resource-r7-concurrency-e2e`. The complete modern suite on the same implementation/image passed **17/17**
in **1169.96 seconds** (19m29s), including observability, offline backup restore
and the new concurrency/restart case. Log and JUnit:
`/tmp/cyberfield-resource-r7-modern-final-e2e`.

After final review, CyberField `cf460be` includes the old-generation cleanup
correction; Sysbox `75a66f4` closes legacy repair/reset/resume admission bypasses.
The final pinned image is `sysbox:durable-apply-75a66f4`, local image ID
`sha256:c72834bea31491e18496f7788ad191dcaf8b8a6c9159427185c2fb733c99ec3c`.
The real concurrency/API-restart case passed again with this exact pair:
**1/1 passed in 129.00 seconds**, artifacts in
`/tmp/cyberfield-resource-r7-release-e2e`. Final CyberField full Go with a fresh
PostgreSQL database and `make check` passed; final Sysbox full Go passed, along
with targeted repair/reset/resume race tests. The 17-case result above remains
at its stated earlier revision; it is not relabelled as a full final-image run.
The fixture's diagnostic-failure cleanup regression failed before the fix and
passes after ensuring stack stop in a nested finally block.

Remote Forgejo checks were still pending at handoff; local results are not
reported as remote CI success. Test stacks and the dedicated temporary database
were removed after validation; existing deployment resources remain intact.

## Deployment boundaries

The previous Apply protocol blocker is addressed by the separate Sysbox PR and
CyberField migration 008 / recovery integration. Deploy the compatible Sysbox API
and agent before explicitly enabling CyberField modern mode. Defaults remain
`legacy` and one worker. Legacy startup refuses unfinished journal operations;
old binaries also refuse newer schema versions. Do not erase journals or migration
history to force rollback.

Execution is single-controller and single agent-connected API; rehydration must
reach that API. Same-key ledger atomicity across APIs does not imply shared
filesystem execution or arbitrary multi-API support. Agent claim response loss
*after* lease commit remains a separate pre-existing protocol limitation; these
changes cover Apply admission replay, not that claim-loss case. Synthetic p95
measurements above are not production capacity guarantees.

See [protocol requirements](../design/sysbox-apply-admission-requirements.md) and
[rollout/rollback procedures](resource-execution-rollout.md). All PRs remain open;
no production deployment or merge is part of this acceptance run.
