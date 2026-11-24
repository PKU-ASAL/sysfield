---
title: 经验
description: 已合并缺陷沉淀出的可检查规则。
---

# Lessons from merged work

Each entry is a rule extracted from a real bug, incident or review that was
missed once. The rule should be checkable during code review; the evidence
links the test or record that keeps it true.

## JSON presence and visibility

**A false value must not disappear when consumers distinguish it from absence.**
For administrator-only boolean fields, preserve both explicit values in admin
responses and omit the field for other identities. Test raw JSON presence as
well as value: decoding a missing field into a Go bool silently produces false.
Browser fixtures must reflect the serialized API, not just the database state.
Evidence: `TestCampaignTeamActivationStateVisibility`,
[team activation incident](../project/incidents/2026-11-21-team-activation-selection.md).

## Classification and retry

**A worker refusing admission is not a payload conflict.**
When Sysbox rejects an Apply before creating a Run (`capacity admission
rejected: ...`), nothing executed and the same request can succeed later. Keep
the apply `pending`, retry the same key and payload, and diagnose
`waiting_for_worker`. Only an idempotency key bound to a different request is a
payload conflict.
Evidence: `ErrApplyAdmissionRefused`, `e2e-worker-admission`,
[2026-11-19 incident](../project/incidents/2026-11-19-worker-admission-refused.md).

**One HTTP status is not one meaning.**
Parse the bounded error body or a structured class before choosing a behavior.
A 409 may mean capacity, an active operation, a stale placement or a genuine
payload conflict; mapping all of them to one action hides the defect.
Evidence: `services/match/internal/adapter/sysbox/apply_operations.go`.

**Unknown is not failure.**
Expired lease, lost response and a missing record do not prove that nothing
ran. Only a trusted observation, a signed stop receipt or authoritative catalog
absence may settle the outcome.
Evidence: [boundaries](../concepts/boundaries.md#释放证据).

## Execution closure and release

**A failed execution must close its run.**
A returned failed Apply or Destroy with stopped children closes the Run and
produces a host stop receipt, even if its actions remain uncertain. Otherwise
the execution grant stays open and the next cleanup gets a 409 forever.
Evidence: `FinishReturnedFailure`, `e2e-failure-recovery`,
[2026-11-16 incident](../project/incidents/2026-11-16-reset-stuck.md).

**Archive may abandon only a never-admitted apply, and only on catalog absence.**
A pending apply that a worker never admitted has no Run to observe. Archive
must ask the worker's trusted catalog; if the topology is absent, settle the
apply as `apply_not_admitted` and hand it to cleanup. A recorded run reference,
a present topology or unavailable evidence still blocks. A lone 404 is not
evidence.
Evidence: `abandonUnadmittedApply`, reconcile archive tests.

**A pending teardown is not a reset window.**
A switch-back can make an assignment active while its old suspend is still
pending. Admit reset only when `suspend_pending` is false; otherwise return
`reset_suspending`. A running reset that waits on a failed suspend blocks the
whole team and has no exit path.
Evidence: reset admission test, `e2e-multihost-failures`.

**Abandon is not release.**
An administrator may stop waiting for a reset, but the old generation remains
quarantined with its release intent. Do not clear `suspend_pending`, reuse its
subnet/flag, or mark it released to unblock a team. Only the worker's evidence
may settle it.
Evidence: reset abandon tests, `e2e-multihost-failures`.

**A release is a fact with two proofs.**
An existing topology needs a confirmed destroy Run, the matching cleanup
receipt and empty inventory. A missing topology needs a trusted Sysbox `gone`
answer (no workspace, state, in-flight Run or placement). Do not mix them, and
never infer release from a standalone 404.
Evidence: [boundaries](../concepts/boundaries.md#释放证据), `e2e-multihost-failures`.

**Retry the intent, not the failed row.**
A failed release keeps its run reference and topology; the next attempt is a
new row with a new key. An apply never retries in place after a verified
failure.
Evidence: `RetryFailedRelease`, `e2e-failure-recovery`.

## Identity and placement

**Evidence identity includes lifetime, not just an inode.**
Namespaces and policy records are reused; identify them by namespace lifetime
and fail closed when legacy evidence lacks it. A topology UID or inode alone
cannot prove ownership.
Evidence: Sysbox policy lifetime tests, [2026-11-16 incident](../project/incidents/2026-11-16-reset-stuck.md).

**Placement is decided once.**
Record the worker before the first Apply and send every later operation there.
A capacity refusal means wait or free space on that worker; it never means
re-place, and an unrecorded topology with several workers is an error.
Evidence: [distributed-runtime](../concepts/workers-and-placement.md), `e2e-worker-admission`.

**Switch does not mean the old environment vanished.**
The switch transaction revokes the old lease and invalidates its package
immediately; data-plane deletion may lag. Count the old topology as live until
release is proven, and never reuse an address before peer deregistration.
Evidence: [architecture](../concepts/architecture.md), `e2e-multihost-lifecycle`.

## Observation

**Tetragon is the only writer; a consumer never invents a prefix.**
Read committed manifests, bind continuation to the manifest prefix and exact
offset, and treat missing or truncated evidence as an error. `complete` covers
the whole snapshot, not one chunk.
Evidence: [observation](../concepts/observation.md), `e2e-observation-export`.

**Every export chunk is reauthorized.**
Read/export belongs to the current adversarial blue seat or offensive Match
observer, against the exact assignment generation. Old credentials and old
generations do not inherit access.
Evidence: [observation](../concepts/observation.md), `e2e-multihost-lifecycle`.

**Generation is part of telemetry identity.**
After a reset, the new generation has a new topology and flag set; export and
online reads must be scoped to it while the old committed archive remains
readable.
Evidence: `e2e-multihost-lifecycle`.

**A credential, cursor or signature another process stores must outlive its issuer.**
Do not sign what a consumer keeps with a per-process random key: the gateway
generated its export-cursor key at start, so one restart invalidated every
cursor the detection service had stored and every source stayed `rejected`
until the cursors were cleared by hand. Derive the key from deployment
configuration. When verification can still fail (key rotation), answer with a
status and body that cannot be confused with a caller mistake (`410
cursor_expired`, against `400` for a cursor that verifies but belongs to another
environment), and let the consumer heal from exactly that signal: drop the
checkpoint and read again, safe because ingestion is idempotent. A test that
restarts only the consumer proves nothing about the issuer; restart both.
Evidence: `test_an_expired_cursor_is_dropped_and_the_source_is_read_from_the_beginning_in_the_same_round`,
`test_rereading_after_a_reset_gives_the_alerts_of_an_uninterrupted_read`,
`test_only_a_410_cursor_expired_is_healed_everything_else_stays_rejected`,
`detection_survives_gateway_restart` in `e2e-multihost-detection`.

## Tests and harness

**A test environment is part of the system.**
A checkout under umask 077 leaves mounted configs unreadable; Loki/Prometheus
then crash-loop and the failure appears much later as a 502. Check readability
before starting compose. Guest temp paths must be unique per team and, for
WireGuard, a valid interface name.
Evidence: `Stack.start` preflight, `e2e-multihost-lifecycle`.

**A projection is not the team's own data.**
An observer page also lists the observed red match; count only `role=red` lanes
for the team's own progress.
Evidence: `test_progress.py`, `e2e-multihost-deploy`.

**Real suites are serial and owned-resource only.**
Never run two real data planes at once; never clean an unidentified instance.
Skipped or interrupted checks are not passes.
Evidence: [testing](../../tests/README.md), [E2E map](../../tests/e2e/README.md).

**A test that passes immediately proves nothing.**
Write the failing test, watch it fail for the reported reason, then fix. A bug
fix without an observed red test is unverified.
Evidence: [code standards](code-standards.md#tests).

**A rename of a common word is a code change, not a path change.**
Renaming the scenario tier `dev` to `test` also rewrote `ip … dev <interface>`
in the harness; every real-stack suite then failed before it started, and no
unit test pinned those arguments. Rename by path, read every non-path hit, pin
the argv of host commands in a unit test, and run one real-stack suite before
merging a harness-wide change.
Evidence: `test_tap_is_looked_up_by_device_name`,
`test_network_namespace_assigns_each_address_to_its_veth_device`.

**Capture failure evidence before the cleanup that destroys it.**
A suite's cleanup finalizer archives the campaign and removes the topologies, so
diagnostics taken at fixture teardown see an empty worker. Snapshot the
platform database, each worker's own topology view and timestamped container
logs at the moment a team fails (`MultiHostStack.capture_live_evidence`), and
keep enough log tail to cover the failing Apply.
Evidence: `tests/e2e/cases/multihost/test_multihost_detection.py`.

**A worker VM has no egress: preload what every scenario pulls.**
`worker-lab.json` preloads only the struts2 image; scenarios that need
`library/python` fail with `action outcome uncertain: docker pull ...
connection refused` and then `rebuild_exhausted`. Deployment and detection
suites use `worker-lab-deploy.json`. Read the topology condition on the worker
before blaming the platform.
Evidence: [E2E map](../../tests/e2e/README.md#多宿主).

**A harness helper that defaults to "the first" is wrong after a scenario switch.**
`prepare_package` provisioned `assignments[0]` while `solve()` promised the
active assignment; after a switch the first ordinal is suspended and the
platform correctly refuses it (403/409). Default to the active red assignment.
The same field was also misread (`total`) in two places; search for siblings.
Evidence: `tests/e2e/unit/test_package.py`.

**Do not poll what cannot change, and do not call "not deployed" an error.**
Reading every generation of every environment forever turned an undeployed
environment into hundreds of 404s reported as `HTTPError`. Use the trusted
generation catalog: unlisted is `pending`, released and fully read is `sealed`,
and a scorer must not require freshness from a sealed source.
Evidence: `services/detection/tests/test_discovery.py`,
`tests/python/test_detection_bscore.py`.

## Docs and review

**One fact, one owner.**
When a guide, code comment and PR body disagree, the owning guide wins. A
refactor that preserves the contract needs no prose change; a contract change
must update the owning guide in the same PR.
Evidence: [agent docs](README.md).

**Review the class, not the sample.**
For every bug, ask which sibling paths share the defect: other 409s, other
release intents, other mounted files, other suites with shared temp paths.
Evidence: [review checklist](README.md#review-a-change).

## Scenario process startup

**Reload must not become a second startup.**
Image ENTRYPOINT/CMD and provisioners can race. Apache `-k graceful` can start
a daemon before the image foreground process, causing PID1 to exit with
"already running" even though provisioning reports success. Wait for the
image primary PID (PID 1) and signal it; fail if the primary never appears
or signalling never succeeds. A prior PID-file check does not make a
start-capable reload command a signal-only operation.
Evidence: [scenario startup](../guides/scenarios.md#docker-主进程与初始化并发),
[Office incident](../project/incidents/2026-11-20-office-apache-startup.md),
`test_blog_reload_waits_for_the_container_main_apache`,
`test_blog_reload_fails_if_primary_never_starts`.
