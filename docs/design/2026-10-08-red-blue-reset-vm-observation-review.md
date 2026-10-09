# Cross-team reset, scoring and VM observation review

Status: superseded model proposal; read-only findings retained as historical evidence.
The implementation design is [2026-10-09 competition modes](2026-10-09-competition-modes-and-observation.md): Offensive may also have a read-only blue seat, environments belong to matches, and blue submissions are writeups only initially. The user has
confirmed that red teams attack assigned blue-team environments. This supersedes
any assumption that red/blue are roles within one team. Do not change production
or the two active QEMU test VMs based on this proposal.

## Verified current behavior

- Reset keeps assignment ID and increments runtime generation. Canary derivation
  uses master key, assignment ID and flag name, not generation. Award uniqueness
  is assignment/scoring_key; the flag scoring key is assignmentID:flagName.
  Existing same-team repeated correct submissions after reset cannot create
  another award. Previously obtained unsubmitted flags remain valid if the
  submitting identity is still authorized and the campaign window is open.
- Current FlagSubmit authorization requires environment ownership by the same
  team. The store credits assignment.team_id. This is not cross-team red scoring:
  merely relaxing the authorization check would credit the wrong team and let
  one attacker consume another attacker's single award slot.
- Reset is admin-only today. There is no contestant reset/cooldown/allowance
  policy, explicit attack-target relationship or independent blue telemetry role.
- Reset revokes old leases/packages and confirms peer deregistration before the
  generation CAS. These are multiple steps; failure can leave the old generation
  present but access revoked. The generation transaction does not currently
  append a reset lifecycle event, so a self-service workflow needs durable intent
  and audit rather than exposing the existing admin endpoint unchanged.
- A ready generation may remain as live resources until campaign archive after
  manual reset; failed Apply ownership follows different cleanup handoff logic.
  Keeping archives and keeping running old environments are different policies.
- Old generation observation references can be registered, but current stream
  and export routes derive only the assignment's current generation topology.
  Existing cursor scope deliberately prevents accidental use against a new
  generation. Stored history is not yet a complete blue-team history interface.
- Current L3 VM HCLs reference fixed Firecracker kernels and vm-oci rootfs files.
  The inspected current production deployment lacks the explicit VM artifact
  mount; the inspected host artifact directory has L1/Ubuntu bases, not those L3
  vm-oci files. Selected offline base-image paths did not show SysArmor. No guest
  was logged into and no running QEMU disk was examined. Thus installed/running/
  integrated SysArmor in the actual L3 guests remains unverified, not disproved.

Source anchors: internal/core/canary/canary.go; internal/app/reconcile/executor.go;
internal/adapter/postgres/scoring_store.go:95–180;
internal/adapter/postgres/assignment_store.go:333–369;
internal/app/reset/reset.go; internal/app/access/reset_revocation.go;
internal/app/authorization/policy.go; internal/adapter/httpapi/server.go:183;
internal/adapter/postgres/observations.go; cmd/cyberfield-gateway/handler.go and
export.go. No flag values or credentials were read during this review.

## Common model: separate persistent objectives from replaceable runtime

Keep the modular monolith, PostgreSQL and existing durable execution journal.
No new broker, generic workflow engine or separate scoring service is needed.

- Campaign + target assignment + immutable scenario revision define the stable
  blue-owned target. A reset does not create another target assignment.
- An explicit attack-target grant binds a red team to a blue assignment, with
  campaign/time window/status. It is authorization, not ownership transfer.
- Runtime generation identifies resource topology, network access and evidence
  source lifetime. It changes on reset, not on a repeated client request.
- Objective key identifies a scoring opportunity. Fixed-objective scoring is
  unique per (campaign, red team, target assignment, objective). Generation must
  not be part of that uniqueness key. If round-based scoring is later enabled,
  a separate round/score epoch enters the key; do not infer rounds from resets.
- Observation generation and node identity distinguish old/new environments.
  A source session and enrollment epoch distinguish transport/storage lifetimes
  within a generation. Boot ID identifies the guest clock/process lifetime. These
  are not interchangeable: ordinary restart need not create a new enrollment,
  and sequence persistence must follow the verified SysArmor implementation.
  Per-source sequence numbers are not globally ordered.

## Red-team flags and blue-team reset

Recommended first policy: fixed objectives for a campaign. Preserve current
per-target deterministic flags across reset and preserve all awards. A valid
old flag not yet submitted remains eligible for the authorized red team; a
previously scored objective produces already_solved with score_delta=0. This
avoids a blue reset erasing a red team's already obtained evidence. If flag
rotation is required, introduce flag validity separately from award uniqueness
and explicitly define grace for pre-reset captures; rotation never creates a
new scoring opportunity on its own.

Award recipient must be authenticated red-team identity, never caller-supplied
team ID or target owner. Verify the active grant and the target's canary inside
the transaction. Different red teams may score the same objective independently
unless the campaign explicitly uses a first-blood-only rule. Submission attempts
are audit events; score_awards alone determines points. Clarify response fields
for current delta versus previously awarded points. A fixed flag cannot prove
independent exploitation by two attackers; flag-sharing prevention is a separate
competition policy, not solved by a reset or uniqueness constraint.

Recommended permission separation:

| Action | Red team | Owning blue team | Operator/observer |
| --- | --- | --- | --- |
| Attack target network | Valid explicit target grant and current runtime lease | Own management policy | Explicit operator policy |
| Submit flag | Authorized target; reward red team | Not an attack award by default | Separate adjudication permission |
| Reset target | Request only; cannot directly execute/auto-approve or consume blue quota | Own target, policy/cooldown/quota | Administrator override with reason |
| Environment secrets/admin controls | No | Own permitted controls | Explicit operator policy |
| Current and old-generation telemetry/export | No by default | Own assignment history | Explicit scoped read permission |

Do not grant red teams EnvironmentRead merely to let them attack a target: that
currently opens observation reads. Add narrow attack access and flag-submission
policy, with separate blue telemetry read/reset permissions. Authentication can
stay shared; target grants do not copy blue service credentials to red teams.

Self-service reset needs one durable request ID, policy checks, reset audit and
CAS: repeated or concurrent clicks must not advance multiple generations or
consume quota twice. Request acceptance is not resource completion. Apply
cooldown/quota per target, a bounded pending state, visible failure reason and
operator override. Restrict ordinary reset to an open campaign within its window.
Declare that reset restores the immutable baseline and may erase blue repairs.
Do not erase SLA measurements or reward state during downtime; whether approved
maintenance counts against defense scores must be an explicit campaign rule.
Any exemption requires bounded approval, not repeated resets that erase penalties.

Recommended runtime sequence:
1. Authorize owner reset; persist intent/idempotency and audit in one transaction.
   Fence the old desired generation with the pending reset intent so reconciliation
   cannot recreate it during cleanup. Do not destroy a still-unfenced desired VM.
2. Revoke all old-generation attack and management leases, invalidate packages,
   confirm peer deregistration through the existing retry/ownership machinery.
3. Bound observation drain, preserve committed watermarks and record final known
   source status. If the guest is dead/unreachable, record an unconfirmed gap;
   never report lossless closure or block reset indefinitely waiting for logs.
4. Retire old resources via the durable cleanup journal. Preserve committed logs.
   Keep an old VM snapshot only under an explicit time/space-bounded forensic
   retention policy, not an indefinitely running reachable environment.
5. Publish the next runtime generation and fresh source identity and credentials,
   provision resources, verify resource/required telemetry readiness, then issue
   new access packages. Failure is recoverable from persisted intent; do not
   manually resurrect old credentials or remove journal ownership.

## Blue telemetry across reset

Expose a trusted generation inventory with state, start/end/reset reason,
node/source coverage, last committed watermarks and known gaps. Validate that a
requested generation actually exists; deriving arbitrary g<=current is not a
historical authority check. Use an append-only generation record or a narrow
projection of journal/history with explicit preservation guarantees.

Keep the current paths and add explicit selection semantics:
- GET assignments/{id}/observations/generations (proposed)
- GET assignments/{id}/observations/stream?generation=G&... (extend)
- GET assignments/{id}/observations/export?generation=G&... (extend)

Default initial query chooses current generation, then the continuation pins
that generation. Reset must not silently switch a historical cursor to new
resources. A valid blue history reader may continue reading a pinned old snapshot;
runtime-bound red/guest credentials cannot obtain that history authority. Every
page/chunk reauthorizes actual assignment and selected generation. Cross-team,
unknown/future generation and forged topology/path are rejected. Retained events
are readable after resource destruction according to campaign retention rules.

The blue UI/API/CLI should show source health separately from events. Empty,
lagging, disconnected, stopped by reset, historical and unknown are different
states. Reuse existing Loki pages for exploration and canonical archive export
for complete evidence, including when Loki is offline. Bound a merged timeline
by explicit generations/time; no unbounded all-generation default query.

## VM SysArmor findings and minimum integration

Adjacent SysArmor already supplies a managed Tetragon backend, canonical events,
local persistent storage and DataBatch/DataAck StreamBatches contracts. Reuse
these, not a second guest sensor or a full Manager/Kafka deployment. Evidence:
- release/endpoint/systemd/sysarmor-agent.service:5: standard binary/config paths.
- release/endpoint/standalone.yaml:1,17: local storage, managed sensor and observe_only.
- packages/contracts/proto/event/v1/event.proto:32: CanonicalEvent schema.
- packages/contracts/proto/dataplane/v1/dataplane.proto:8,56,85: agent/host/batch/enrollment
  identity, sequence ranges, loss counters, accepted/duplicate/retryable ACKs.
- apps/endpoint/internal/adapters/sqlite/events.go:15–38: QueryEvents retains latest N
  results after sequence filtering, so CLI polling can omit older backlog.
- apps/endpoint/internal/bootstrap/runtime/network_runtime.go: local storage and
  managed-enrollment delivery wiring are different modes; a protocol definition
  alone does not prove standalone durable remote export works without enrollment.
- Sysbox pkg/vsockrpc/protocol.go currently has management operations only.

First verify ONE new isolated VM with the actual selected kernel/rootfs hashes:
installed agent version, real service path/status, sensor capabilities (BPF/BTF,
probe/permission), controlled exec/exit/connect and local durable sequence. Never
infer guest readiness from VM boot, sysbox-init ping, or Docker sensor readiness.
Do not inspect/alter the two active user QEMU machines to run this pilot.

Recommended route: a narrowly scoped SysArmor DataPlane adapter feeding the
existing authoritative archive writer, then existing Loki/query/export consumers.
Start with existing TLS gRPC over a restricted guest-management path if the current
network topology supports it; otherwise explicitly implement/verify a transport
bridge. vsock is transport isolation, not an already implemented durable protocol
or proof of authenticated identity. Do not choose an ad-hoc exec tail/watch loop.
If standalone mode lacks durable external delivery, add that narrow binding in
SysArmor, reusing its spool/sender contract rather than replacing it in CyberField.

Bind a per-node credential/enrollment to trusted campaign, blue assignment,
generation, Sysbox node/VM instance and source session. Never accept topology or
team attribution from guest-provided labels. Reject old credentials for new
generations; old-session drain, if allowed, can write only to its old generation
and a bounded recorded grace interval. Use a separate post-reset enrollment so
cloned rootfs snapshots do not reuse agent identity and sequence namespace.

Align HOW blue teams read telemetry, not pretend the payloads are identical.
Expose common event ID/time, process/behavior and trusted assignment/generation/
node/source metadata. Preserve SysArmor source event ID, enrollment epoch, sequence,
raw_ref and schema version. Map supported process.exec/process.exit/connect
semantics for existing consumers; keep original payload/source fields and mark
unavailable fields rather than synthesizing Tetragon facts. SysArmor detection
signals are distinct from raw events and are not automatic scoring authority.
VM monotonic clocks are local to boot; retain event and receive times plus source
sequence, and report skew instead of globally ordering by monotonic time.

Current AGENTS requires the embedded Tetragon to be the sole canonical writer.
Adding VM ingestion must explicitly extend that source/writer boundary: a narrow
receiver submits to the same single commit interface, never another process
opening the same manifest. No parallel VM archive and no new generic event bus.
ACK only after durable canonical commit; persist or reconstruct batch/sequence
acknowledgment state so a crash after commit/before ACK safely replays. DataBatch
field presence is not evidence of durable deduplication: test the commit/ACK
interleavings, including partial batches, stream deadlines and sender spool GC.

A compromised guest root can disable or forge guest telemetry. Cryptographic
channel identity proves source attribution, not completeness/truth of a
compromised guest. Display gaps/agent loss, keep host network/lifecycle evidence
as independent context, and do not use agent-reported events as the sole source
of scoring truth. The pilot does not promise capture before first durable commit.

## Parallel tracks and acceptance gates

Agree first on one shared short contract: cross-team grant, award uniqueness,
reset authority, runtime generation history and source binding. These are the
integration points; do not let two tracks invent conflicting generation semantics.

Track A: (A1) cross-team authorization/award attribution and reset-submit DB tests;
(A2) durable owner reset request, cooldown/idempotency and safe lease handoff;
(A3) blue current/history observation reads and immutable export cursor scope.
Track B: (B0) real image/service audit; (B1) one-VM SysArmor local capture;
(B2) authenticated durable batch receiver into the single archive writer;
(B3) reuse the same blue query/export, then reset/reconnect integration.

Minimum end-to-end matrix:
- Red R attacks blue B only via its grant; unrelated red/blue teams cannot read
  or reset B or submit a flag outside their target relation.
- R solves objective, B resets repeatedly, R resubmits: award count and total
  remain unchanged. Two reds have independent awards under the chosen rule.
- Pre-reset unsent flag behavior matches declared policy; old runtime tokens are
  rejected independently of flag validity. Reset/submit transaction races do not
  double-credit. Duplicate reset requests create one generation and one audit.
- Blue reset never clears red awards, advances score epochs, extends the campaign
  deadline or revokes attack leases for unrelated target environments.
- Reset interrupted at revocation/cleanup/provision/telemetry handshake recovers
  from durable intent; cannot revive old peers or silently extend competition time.
- Blue reads G0 after reset to G1, while new live reads identify G1; late G0 events
  cannot pollute G1. Red cannot read either. Historical export remains scoped.
- One VM produces known exec/exit/connect markers; local durable storage, host
  archive, Loki and blue APIs agree by stable identity. Disconnect/reconnect,
  ACK loss, receiver restart and duplicate batches do not silently omit data.
- Kill the guest/agent during reset: state/gaps honest, no fabricated completion.
  Resource destroy and evidence retention validated separately.

This review is not a claim that these cross-team features are already implemented
or that all historical VM images lack SysArmor. No implementation/deployment or
live VM mutation was performed for this design request.
