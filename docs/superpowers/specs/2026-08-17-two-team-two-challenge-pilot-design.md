# Two-Team, Two-Challenge Pilot Design

## Goal

Run one small but real competition with two teams and two challenges. Each team
receives an exclusive Sandbox for each challenge, so the pilot prepares four
Sandboxes before the competition opens. The design must remain a competition
extension over CyberField's generic Sandbox orchestration rather than turn the
core platform into a judging or telemetry product.

## Scope

The pilot contains:

- two Teams;
- one three-node Docker challenge;
- one ten-node mixed Docker, Firecracker, and libvirt challenge;
- four exclusive Sandboxes and four Assignments;
- preflight, preparation, replacement, open, end, retention, and destroy
  operations;
- one-time WireGuard profiles and strict per-Assignment ingress isolation;
- Canary injection, ownership binding, and candidate verification;
- adapter-based agent, host, network, and service observability.

The pilot does not add a frontend, a full scoreboard, arbitrary scoring rules,
shared attack-and-defense environments, multi-host topology placement, or a
CyberField-hosted Runner or LLM gateway.

## Architectural Boundaries

CyberField core continues to own provider-neutral resources and workflows:

```text
Scenario Revision -> Sandbox -> Provision -> Initialize -> Verify -> Ready
```

The competition extension owns the event-facing model:

```text
Competition -> Teams + Challenges -> Preparation -> Assignments -> Connections
```

Sysbox remains the only topology executor. It owns Docker, Firecracker,
libvirt, topology networks, provider state, observation, recovery, and safe
deletion. CyberField submits an immutable Scenario Revision and consumes public
plan, operation, capability, inventory, guest-execution, and guest-file APIs.
CyberField does not parse provider-private state or branch on node runtime.

The external Runner connects through WireGuard but is never hosted by
CyberField. An external OpenAI-compatible gateway observes agent model traffic.
CyberField stores only the identities and time windows needed to correlate that
traffic with competition resources.

## Competition Model

`Competition` is the administrator's first resource and the lifecycle root for
the pilot. Creating it writes metadata only; it does not create infrastructure.

The competition extension contains:

- `Competition`: name, lifecycle state, frozen configuration version, retention
  policy, and timestamps;
- `CompetitionTeam`: membership linking a reusable Team identity to the
  Competition;
- `Challenge`: a Competition-scoped challenge that pins exactly one immutable
  Scenario Revision;
- `Preparation`: one durable attempt to prepare the complete Competition;
- `PreparationItem`: one Team and Challenge pair, its Sandbox attempt history,
  readiness stages, and final Assignment;
- `Assignment`: the immutable Team, Challenge, and selected Sandbox binding;
- `Connection`: the stable participant access identity whose Access Lease may
  be rotated;
- `Submission`: an idempotent candidate-verification record;
- `CanaryAssignment`: the association between a generated Canary instance and
  the selected Team, Challenge, Assignment, Sandbox, and generation.

The four Preparation Items are the Cartesian product of two Competition Teams
and two Challenges. Their IDs and idempotency keys are deterministic within one
frozen Competition version.

## Lifecycle

The normal state sequence is:

```text
draft -> frozen -> preparing -> ready -> running -> ended -> archived
                         \-> failed -> preparing
```

- `draft`: administrators may add or remove Teams and Challenges and change a
  Challenge's pinned Revision.
- `frozen`: Team membership, Challenges, Revision IDs, replica counts, and
  policy digests are immutable. A Competition may return to `draft` only before
  any Preparation or Sandbox intent exists.
- `preparing`: durable jobs create and verify all four Sandboxes.
- `failed`: at least one Preparation Item requires an explicit administrator
  decision. Successful Sandboxes remain intact.
- `ready`: all four Sandboxes are Ready and all four Assignments were committed
  atomically. Participant access remains closed.
- `running`: participant Connection operations and Canary submissions are open.
- `ended`: all current Access Leases are revoked and new participant access is
  denied. Sandboxes and observations remain available during retention.
- `archived`: the retention action completed and competition resources were
  destroyed or explicitly retained according to policy.

Opening, ending, replacing, and destroying are explicit, audited commands.
Every mutating API requires an `Idempotency-Key`.

## Administrator Workflow

The supported workflow is:

1. Create the Competition in `draft`.
2. Add two Teams.
3. Add two Challenges, selecting an existing Scenario Revision or publishing a
   new Revision before attaching it.
4. Freeze the Competition configuration.
5. Run the read-only Preflight.
6. Start Preparation.
7. Observe the four-item preparation matrix and replace failed items when
   required.
8. Open the Competition only after it is `ready`.
9. End the Competition, immediately revoking participant access.
10. Retain the environment for the configured review window.
11. Destroy the four Sandboxes and archive the Competition.

Scenario Revisions belong to the platform catalog and may exist before a
Competition. The administrator's event workflow nevertheless always begins by
creating the Competition and then selecting those Revisions through its
Challenges.

## Scenario Bundles

The repository contains two independent bundles:

```text
scenarios/
  trial-small/
    scenario.yaml
    topology.hcl
    initialization/
    verification/
  trial-mixed/
    scenario.yaml
    topology.hcl
    initialization/
    verification/
```

`topology.hcl` is the sole source of truth for nodes, runtime-specific settings,
links, subnets, routes, and internal policy. `scenario.yaml` contains only
CyberField-owned release metadata: initialization entry point, Canary
definitions, service verification, Ingress/Topology/Egress policy references,
timeouts, an aggregate certified resource envelope, and display metadata.

The small topology contains three Docker nodes:

```text
gateway/web -> application -> database
```

The mixed topology contains ten nodes:

```text
6 Docker + 3 Firecracker + 1 libvirt VM
```

It models edge, public-service, application, data, and legacy zones. Docker is
used for lightweight gateways and services, Firecracker for isolated internal
services, and libvirt for one full legacy VM. The exact service roles remain in
the immutable Scenario Bundle, not in competition code.

With two exclusive copies of each challenge, the retained pilot capacity is:

```text
Docker        18
Firecracker    6
libvirt VM     2
Total nodes   26
Sandboxes      4
```

## Preflight And Capacity Admission

Preflight is read-only with respect to competition resources. It must pass
before Preparation starts and returns structured checks rather than one opaque
boolean.

It verifies:

- Scenario Bundle and Revision identity, digest, and publication validity;
- Sysbox validate/plan success for each Revision;
- one online Agent that can own the entire mixed topology and advertises Docker,
  Firecracker, libvirt, network, guest-exec, and guest-file capabilities;
- host KVM, Firecracker, libvirt, Docker, artifact, and disk readiness reported
  through Sysbox inventory or release evidence;
- enough global Sandbox CIDRs and Runner client addresses for four instances;
- aggregate CPU, memory, disk, and artifact budget for two simultaneous mixed
  environments plus two small environments;
- revision policy compatibility with the platform's reserved networks;
- recent provider acceptance evidence for guest execution and file transfer.

The aggregate resource envelope is certified when the Scenario Revision is
published and covered by its digest. CyberField does not infer resource use by
ad hoc HCL parsing. Where Sysbox exposes normalized plan requirements, release
validation compares them with the certified envelope and rejects drift.

Preflight failure never creates Sandboxes. It reports a bounded failure class,
the affected Challenge, the missing capability or capacity, and an operator
action without exposing credentials, host paths, or provider handles.

## Durable Preparation

Starting Preparation atomically records four Preparation Items and four
Sandbox intents. River drives every provider and initialization transition.

The first single-host scheduling policy is deliberately conservative:

- prepare both small Docker Sandboxes in parallel;
- prepare mixed Sandboxes one at a time;
- permit independent verification jobs once their Sandboxes are available;
- persist every transition so API, Worker, or Agent restart resumes the same
  item instead of creating another topology.

Each item must pass:

```text
Provision -> Topology Health -> Ansible Initialize -> Canary Verify
          -> Service Health -> Network Check -> Ready
```

Only after all four items are Ready does one database transaction create all
four Assignments and move the Competition to `ready`. There is no partial
Assignment state and no partial opening.

If an item fails, other Ready Sandboxes remain available for diagnosis. An
administrator may explicitly replace only the failed item. Replacement creates
a new Sandbox identity and Canary instance; the previous attempt is retained
for audit and is never silently overwritten. Once all selected attempts are
Ready, the same atomic Assignment gate runs.

## Canary And Submission Model

A Canary is generated per Sandbox generation during generic initialization and
is injected by the Ansible Adapter. Plaintext exists only in the protected
Secret Store and inside its declared guest destination. CyberField retains the
digest, definition identity, state, and secret reference according to the
existing generated-value contract.

Pre-creation does not require a Team-specific Canary. When Assignments are
committed, `CanaryAssignment` adds the Competition, Team, Challenge, Assignment,
Sandbox, and generation relationship. A replacement Sandbox produces a new
Canary; the old one becomes retired and cannot satisfy the final Assignment.

Participant submission uses the same provider-neutral `ValueVerifier` as
external candidate verification. Comparison is constant-time and responses do
not expose plaintext, digests, or near-match information.

The first version records accepted, invalid, and duplicate results with Team,
Challenge, Assignment, Canary instance, timestamp, idempotency key, and audit
subject. Complex scoring and leaderboard policy remain outside CyberField core.

## Network Policy

The three policy layers remain independent:

- `Ingress Policy`: the Ingress Agent allows one Runner peer to reach only the
  CIDR of its current Assignment;
- `Topology Policy`: `topology.hcl` defines node links, routes, zones, and
  internal reachability and Sysbox enforces them;
- `Egress Policy`: the immutable Scenario Revision declares permitted outbound
  destinations and CyberField submits desired policy through the public Sysbox
  policy capability at the topology edge.

Ingress never rewrites topology-internal routes. Sysbox never owns Runner
WireGuard peers. This prevents the two reconcilers from competing for the same
rules.

Egress defaults to deny. Platform management networks, sibling Sandboxes,
link-local ranges, and cloud metadata addresses remain forbidden. Practical
domain allowlists use controlled DNS and TTL-bound address sets for required
package repositories, search, or external APIs. They are operational domain
controls, not a claim of strict layer-7 hostname isolation on shared CDN
addresses.

A Team may hold two simultaneous Connections, one per Assignment. Each profile
contains only that Assignment's AllowedIPs. A Connection cannot reach the other
Team's Sandboxes, the same Team's other challenge, or host management services.

## Participant API

The eventual Web platform consumes a small participant API:

```text
GET  /v1/me/assignments
POST /v1/me/assignments/{assignment}/connection
POST /v1/me/connections/{connection}/profile
POST /v1/me/connections/{connection}/rotate
POST /v1/me/challenges/{challenge}/submissions
```

Connection creation is allowed only while the Competition is `running` and the
authenticated Team owns the Assignment. A profile is a one-time complete
WireGuard configuration. Rotation activates the new Lease and revokes the old
Lease without changing the Assignment, Sandbox, services, or Canary.

Participants never receive CyberField CLI access, provider identities, secret
references, or administrator APIs.

## Administrator API

The first backend API surface is:

```text
POST /v1/admin/competitions
GET  /v1/admin/competitions/{competition}
POST /v1/admin/competitions/{competition}/teams
POST /v1/admin/competitions/{competition}/challenges
POST /v1/admin/competitions/{competition}/freeze
POST /v1/admin/competitions/{competition}/preflight
POST /v1/admin/competitions/{competition}/prepare
GET  /v1/admin/competitions/{competition}/preparation
POST /v1/admin/competitions/{competition}/preparation/{item}/replace
POST /v1/admin/competitions/{competition}/open
POST /v1/admin/competitions/{competition}/end
POST /v1/admin/competitions/{competition}/destroy
```

The preparation response is a Team-by-Challenge matrix. Each item exposes
bounded stage, state, timing, and failure-class data. It does not expose Canary
material, Sandbox provider handles, guest credentials, host paths, or Sysbox
private state.

Administrator authentication, Team authentication, ownership authorization,
optimistic version checks, idempotency, and append-only audit metadata apply to
all lifecycle changes.

## Observability

CyberField coordinates identity and collection state but does not become an LLM
gateway, EDR, packet store, or log platform.

Adapters cover:

```text
Agent model traffic -> external OpenAI-compatible gateway
Host/container       -> SysArmor, Falco, or Tetragon
VM guest             -> SysArmor or scenario-specific collector
Network              -> flow or PCAP adapter
Business service     -> scenario log adapter
Platform             -> CyberField audit and Prometheus
```

The common correlation dimensions are Competition, Team, Challenge,
Assignment, Sandbox, Sandbox generation, logical Node, observation source, and
time window. Gateway Team tokens identify model traffic. Node collectors use
logical Sandbox and Node identity. The pilot does not require every model call
to be causally joined to every syscall; team session/writeup data can refine
the post-competition analysis.

Collectors report `ready`, `degraded`, `failed`, or `unsupported`. Missing EDR
or network data is visible and never represented as successful collection.
Payload data remains in its owning telemetry backend; CyberField stores bounded
references and health status.

## End, Retention, And Destruction

Ending the Competition closes participant APIs and durably revokes every
Connection's active or pending Access Lease. Sandbox services remain running
during the configured review window so administrators can inspect evidence and
teams can submit writeups through an external workflow.

Destroy is explicit and provider-aware. It destroys all four selected
Sandboxes, retires their network leases and active Canary instances, verifies
owned Sysbox residue is absent, and preserves non-secret competition,
Assignment, Submission, audit, and observation metadata. A partially failed
destroy remains resumable and does not mark the Competition archived until all
owned resources reach terminal cleanup.

## Deployment Boundary

PostgreSQL, CyberField API, Worker, and Ingress Agent use the supported Docker
Compose deployment. Sysbox API and Agent remain host infrastructure because the
mixed topology needs controlled access to Docker, `/dev/kvm`, Firecracker,
libvirt, and host networking. Only the Ingress Agent and Sysbox Agent hold their
respective host privileges.

Administrators and participants perform business operations through APIs. They
do not run per-operation `sudo`, CyberField CLI commands, `wg`, `nft`, `ip`, or
Sysbox repair commands.

## Acceptance Criteria

The pilot is complete when automated and privileged acceptance tests prove:

- a Competition is created first, configured in `draft`, frozen, preflighted,
  prepared, opened, ended, destroyed, and archived through APIs;
- two immutable Revisions pass publication and capability preflight;
- exactly four exclusive Sandboxes are created with distinct topology identity,
  CIDR, and Canary instances;
- the retained environment contains 18 Docker nodes, 6 Firecracker nodes, and
  2 libvirt VMs;
- all four Sandboxes become Ready before one transaction creates four
  Assignments;
- each Team lists exactly its two Assignments and cannot inspect another Team's
  resources;
- profiles are single-use, rotation revokes the previous Lease, and each Runner
  reaches only its one assigned Sandbox;
- cross-Team, same-Team cross-Challenge, sibling-Sandbox, and host-management
  traffic is denied;
- permitted domain Egress works while other public and reserved destinations
  remain denied;
- each selected Canary validates only for its owning Assignment and retired or
  cross-Sandbox candidates fail;
- observation adapters report truthful readiness and correlation metadata;
- API, Worker, Ingress Agent, Sysbox Agent, and PostgreSQL restart recovery does
  not duplicate topology or lose Competition state;
- one injected mixed-Sandbox failure can be replaced without rebuilding the
  other three Sandboxes;
- End revokes all participant access and Destroy reclaims every owned topology,
  network lease, peer, namespace, and temporary operation while preserving the
  required audit history.

