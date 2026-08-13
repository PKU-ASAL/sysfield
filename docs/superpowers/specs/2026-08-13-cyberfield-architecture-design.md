# CyberField Architecture Design

Date: 2026-08-13

## 1. Purpose

CyberField is a sandbox control plane built above Sysbox. It provisions and leases reproducible network environments to external users and agent runners, associates observations with those environments, and safely resets environments for reuse.

CyberField is not an agent runner, LLM gateway, EDR, network sensor, or replacement for Sysbox. These systems remain independently deployable and are integrated through narrow adapters.

The first delivery targets one competition scenario used by two teams. CyberField creates two isolated instances of the same immutable scenario revision, grants one long-lived lease to each team, records external observation references, and returns both instances to a verified baseline after release.

## 2. Goals And Non-Goals

### 2.1 First-delivery goals

- Publish one immutable scenario revision backed by a Sysbox topology.
- Provision two isolated sandbox instances through the Sysbox API.
- Assign one long-lived lease to each of two teams.
- Provide lease-scoped network access through an ingress adapter.
- Deny public egress by default and allow explicitly configured destinations.
- Associate LLM gateway sessions, endpoint sensor queries, judge results, and team writeups with a run without copying their source data into CyberField.
- Revoke access, finalize an evidence manifest, reset the environment, run health and residue checks, and return a clean instance to `Ready`.
- Recover safely from API, worker, CyberField, and Sysbox restarts.
- Expose an HTTP API and an API-backed CLI.

### 2.2 Long-term goals preserved by the design

- Warm sandbox pools and large numbers of parallel agent rollouts.
- Multiple Sysbox Agent hosts within one cluster.
- External runners acquiring short-lived leases programmatically.
- Host-local network gateways instead of a central data-plane bottleneck.
- A Kubernetes sandbox provider with explicitly different capabilities.
- Strong run-to-observation correlation for automated rollouts.

### 2.3 Non-goals for the first delivery

- Hosting or scheduling agent processes.
- Implementing an OpenAI-compatible model gateway.
- Defining one universal schema for SysArmor, Falco, Tetragon, or network telemetry.
- Copying raw model requests, endpoint events, PCAP, or service logs into the CyberField database.
- Kafka, NATS, microservices, multi-cluster scheduling, or a web UI.
- A Kubernetes sandbox provider.
- Overlapping sandbox address spaces, VRF/VNI routing domains, or general layer-7 egress control.

## 3. System Boundary

```text
External CLI / Competition Controller / Runner
                    |
                    v
            CyberField HTTP API
                    |
       PostgreSQL + durable job queue
                    |
        Workflow workers and adapters
          /        |        |       \
       Sysbox   Ingress   Sensors   Judge
          |      Gateway     |        |
          v                  v        v
   Sysbox API/Agents   External observation systems
```

Sysbox is the topology execution backend and remains the source of truth for topology resources, provider state, checkpoints, observation, recovery, and safe deletion. CyberField stores business-level state and opaque external references. It never interprets container IDs, VM UUIDs, network device names, or Sysbox-private state.

The LLM gateway is external. A team token identifies the caller, while the gateway owns proxying, model routing, limits, usage accounting, and request/response persistence. CyberField stores gateway session references and optional annotations only.

SysArmor, Falco with Sidekick, Tetragon, and future sensors retain their native schemas and storage. CyberField stores observation bindings, health status, time bounds, query references, and completeness metadata.

## 4. Architecture Style

CyberField starts as a lightweight event-driven control plane:

- one Go module and one repository;
- one `cyberfieldd` binary with `api`, `worker`, and `all` modes;
- one PostgreSQL database for domain state, jobs, and outbox records;
- a PostgreSQL-backed mature Go job queue, with River as the initial candidate;
- durable commands and workflows for slow external operations;
- append-only audit/domain events, without full event sourcing;
- no internal message broker or service-to-service RPC.

API and worker roles may run in one process on the first server. Their logical boundary is retained so workers can later scale or move independently.

## 5. Core Model

```text
Scenario
  `-- ScenarioRevision
        `-- SandboxInstance
              `-- Lease
                    `-- RunLeaseLink -- Run
```

### 5.1 Scenario and revision

`Scenario` is a human-facing sandbox definition. `ScenarioRevision` is immutable and binds:

- provider and source artifact, initially Sysbox HCL/revision;
- artifact and configuration digests;
- required provider capabilities;
- ingress, topology, and egress policy intent;
- observation profile;
- health checks and reset acceptance criteria.

Changes create a new revision. A running instance never silently changes revisions.

### 5.2 Sandbox instance

`SandboxInstance` is one provisioned environment. It stores a provider name, opaque provider handle, revision, placement projection, generation, state, and optimistic concurrency version.

The core model must not contain Sysbox workspace IDs, Kubernetes namespaces, WireGuard peers, or nftables table names as semantic fields. Provider-specific coordinates remain in opaque adapter state.

### 5.3 Lease

`Lease` grants one owner exclusive use of a sandbox for a bounded interval. It owns renewal, expiry, release, revocation, and access grants. An instance may serve many historical leases, but only one active exclusive lease at a time.

### 5.4 Run

`Run` records an external agent or competition attempt. It does not execute the agent. `RunLeaseLink` is an explicit association: a lease may contain multiple runs, and a run may use more than one lease if an instance fails and is replaced. Link timestamps and ordinal preserve which sandbox served each phase of a run.

Association is deliberately flexible:

- competition use supports after-the-fact association from team writeups;
- automated rollout use creates a run before acquiring a lease and has strong correlation;
- gateway sessions and sensor queries are attached through immutable annotations/references; source records are not rewritten.

Run association status is `Unlinked`, `PartiallyLinked`, or `Linked`, independent of execution status.

### 5.5 Competition application

Competition objects compose teams, challenges, scenario revisions, and long-lived leases. Competition code invokes generic sandbox and lease application services and never calls Sysbox directly. Future rollout users do not inherit competition concepts.

## 6. State Machines

Sandbox instance (target lifecycle after the initialization milestone):

```text
Provisioning -> Initializing -> Verifying -> Ready -> Leased -> Resetting
      |              |             |          |        |          |
      +--------------+-------------+----------+--------+----------+-> Quarantined
                                                                     |
                                                                     `-> Destroying -> Destroyed
Resetting -> Initializing starts a new sandbox generation. Only successful
initialization and verification return it to Ready.
```

Lease:

```text
Pending -> Active -> Releasing -> Released
              |
              +-> Expired
              `-> Revoked
```

`Expired` and `Revoked` still trigger the same access revocation and sandbox recovery workflow as an explicit release.

Run execution:

```text
Created -> Running -> Completed | Failed | Cancelled
```

## 7. Network Policy Model

CyberField uses three symmetric policy terms:

- **Ingress Policy**: who may enter a sandbox, by which access method, and for how long.
- **Topology Policy**: subnets, routes, node connectivity, and isolation inside a sandbox.
- **Egress Policy**: destinations and external services a sandbox may reach.

Effective policy is the intersection of platform, immutable scenario revision, and lease policy. A scenario or lease may tighten platform policy but cannot relax it.

```text
Effective Policy = Platform Policy
                 INTERSECT Revision Policy
                 INTERSECT Lease Policy
```

### 7.1 First-delivery execution domains

The three logical policies use two physical execution domains initially:

```text
External user/runner
        |
        | lease-scoped ingress
        v
Host Gateway namespace
  - ingress authentication and routing
  - platform egress ceiling
  - management, sibling sandbox, metadata, and default-public deny
        |
        v
Sysbox topology
  - topology networks and routers
  - topology firewall, NAT, and simulated edge devices
```

The Host Gateway and Sysbox topology must use separate network namespaces and policy ownership domains. CyberField must not execute `iptables`, `nft`, or `nsenter` inside Sysbox-managed nodes, routers, or namespaces. Separate nftables table names alone are not sufficient isolation because base-chain hooks and priorities can interact.

The first delivery uses non-overlapping instance CIDRs. Interfaces must not assume global CIDR uniqueness forever; large-scale rollout may use per-instance namespace, VRF, or VNI routing domains and repeated template CIDRs.

Public egress defaults to deny and is configurable through revision policy. Initial allow rules use fixed services or CIDR, protocol, and port. The first practical domain allowlist uses controlled DNS and TTL-bound dynamic address sets; direct external DNS remains blocked. This supports package repositories and external services but is not presented as strict layer-7 hostname enforcement because shared CDN addresses remain possible. A proxy-based adapter is reserved for scenarios that require stronger hostname controls and HTTP-level audit.

### 7.2 Fidelity and protection

Routers, DNS, NAT, and firewalls that are part of the simulated campus or enterprise remain inside the Sysbox topology. They contribute to scenario realism and may be observed or intentionally misconfigured. The Host Gateway is a non-bypassable platform protection boundary and is not part of the challenge.

### 7.3 Kubernetes extension

Future providers implement capabilities rather than pretending to be equivalent. A plain Kubernetes namespace may satisfy service-oriented sandboxes but not a routed multi-NIC VM topology. KubeVirt, Multus, Cilium, Kata, or gVisor may be required depending on declared isolation and fidelity requirements.

Core events and objects use sandbox terminology, not Sysbox or Kubernetes implementation terms. A Kubernetes provider may map ingress to a tunnel/gateway, topology policy to CNI policy and workload resources, and egress to cluster/host guardrails. High-risk sandboxes must not share production nodes merely because a namespace exists.

### 7.4 Initialization boundary

Sandbox topology lifecycle and guest content initialization are separate capabilities:

```text
SandboxProvider    -> topology lifecycle through Sysbox
GuestExecutor      -> generic node exec and file transfer
Initializer        -> scenario initialization lifecycle
Ansible Adapter    -> playbook execution
Connection Plugin  -> Ansible operations over the public Sysbox API
```

Sysbox remains unaware of flags, teams, leases, matches, judging, and Ansible. CyberField does not import Sysbox Go internals or interpret provider-private node handles. Initialization addresses nodes by public topology name and logical node name.

Dynamic values bind to a sandbox generation when installed. A separate assignment binds that generation's flag instance to an allocation and subject for judging. The first allocation type is a Lease; a future Match may own multiple participants without weakening the sandbox's single top-level allocation invariant.

## 8. Observability

CyberField coordinates observation; it does not become the telemetry data plane.

Initial observation sources are:

- an external OpenAI-compatible gateway for team and agent model sessions;
- SysArmor for endpoint/system-call telemetry;
- Falco with Sidekick or Tetragon for runtime security events;
- a judge for task outcomes;
- team-submitted writeups and session annotations.

Each `ObservationBinding` records:

- provider type and external object/query reference;
- sandbox, lease, run, team, and scenario revision identities when known;
- start and end time;
- source health and finalization state;
- completeness and known gaps;
- schema/version metadata supplied by the source.

Gateway team tokens identify teams, not necessarily challenges or runs. The gateway generates session IDs. Competition users may associate sessions with runs after the event. Future automated runners receive run-scoped credentials or metadata for strong correlation without requiring an Agent SDK.

A run manifest is an index of evidence, not a copy of evidence. It references gateway sessions, sensor queries, judge results, writeups, provider operations, and completeness status.

## 9. Workflows And Events

Primary domain events are intentionally small:

```text
SandboxProvisionRequested  SandboxReady
SandboxQuarantined         SandboxResetRequested
SandboxResetCompleted

LeaseRequested             LeaseActivated
LeaseRenewed               LeaseReleased
LeaseExpired               LeaseRevoked

RunCreated                 RunStarted
RunFinished                RunLinkUpdated

ObservationAttached        ObservationFinalized
```

Sysbox plan, apply, checkpoint, and agent events remain provider-operation progress unless a business-level state transition occurs.

### 9.1 Competition preparation

```text
Publish revision
  -> create two teams
  -> PrepareCompetition command
  -> two ProvisionSandbox jobs
  -> Sysbox creates two independent topologies
  -> health checks pass
  -> sandboxes Ready
  -> long-lived leases requested
  -> ingress grants issued
  -> leases Active
```

### 9.2 Lease release and reuse

```text
Release/expire/revoke lease
  -> revoke ingress
  -> finalize observation references and manifest
  -> reset sandbox through Sysbox
  -> restore service data baseline
  -> run health and residue checks
  -> sandbox Ready
```

If reset, health, or residue verification fails, the sandbox becomes `Quarantined` and cannot be allocated.

### 9.3 External runner contract

CyberField never calls a runner. A runner uses the API to create a run, request a lease, wait for readiness, obtain an access grant, renew the lease, attach outcome/observation references, and release it. Lease expiry recovers resources when a runner disappears.

Competition is the same contract with a competition controller as caller and long-lived leases for teams.

## 10. Reliability Model

Slow external work runs as durable jobs, never inside a long HTTP request. Domain changes, job insertion, and outbox events are committed in the same PostgreSQL transaction when causally related.

Stable idempotency keys include:

```text
provision:<sandbox-id>:<generation>
reset:<sandbox-id>:<generation>
access-grant:<lease-id>:<generation>
access-revoke:<lease-id>:<generation>
```

Failure handling:

- transient Sysbox or sensor failure uses bounded exponential retry;
- permanent validation/capability failure stops retry and quarantines the instance where applicable;
- after timeout or ambiguous response, workers observe the external operation before retrying mutation;
- ingress failure prevents lease activation;
- observation finalization failure does not hold an unsafe sandbox indefinitely, but marks the manifest incomplete;
- reset or residue-check failure prevents reuse;
- expired leases use the same durable release workflow as explicit release;
- worker restart resumes PostgreSQL-backed jobs and persisted workflow steps;
- reconciliation detects stale intermediate states and repairs or quarantines them.

## 11. Module Boundaries And Directory Structure

```text
cyberfield/
|-- cmd/
|   |-- cyberfield/             # API-backed CLI
|   `-- cyberfieldd/            # api / worker / all
|-- internal/
|   |-- core/                   # models, rules, ports, events
|   |-- workflow/               # long workflows and job handlers
|   |-- adapter/                # external system implementations
|   |   |-- sysbox/
|   |   |-- gateway/
|   |   |-- sensor/
|   |   `-- judge/
|   |-- api/                    # HTTP handlers and DTO mapping
|   `-- infra/                  # PostgreSQL, jobs, config, secrets, telemetry
|-- api/
|   `-- openapi.yaml
|-- migrations/
|-- scenarios/
|-- deployments/
|-- docs/
|-- tests/
|   |-- contract/
|   |-- integration/
|   |-- e2e/
|   `-- testdata/
|-- go.mod
|-- Makefile
`-- README.md
```

The initial `core` package uses focused files such as `scenario.go`, `sandbox.go`, `lease.go`, `run.go`, `policy.go`, `observation.go`, `competition.go`, `ports.go`, and `events.go`. A domain becomes a subpackage only after its size or ownership justifies the extra boundary.

Dependency rules:

- `core` imports no other internal architectural area and no HTTP, PostgreSQL, River, Sysbox, or sensor implementation.
- `workflow` depends on `core` ports and models.
- `adapter` implements `core` ports and may use external clients.
- `api` calls application/workflow services and query ports.
- `infra` supplies database, queue, configuration, logging, and composition support.
- `cmd` performs process composition only.
- CLI uses the public HTTP API and never accesses PostgreSQL, Sysbox, or sensors directly.
- competition workflows use generic sandbox/lease services and never call the Sysbox adapter directly.

Scenario files are versioned inputs, not runtime state:

```text
scenarios/campus-easy/
|-- scenario.yaml
|-- topology.hcl
`-- assets/
```

`scenario.yaml` references the Sysbox topology and declares capabilities, policy intent, observations, and health checks. It must not duplicate topology firewall desired state already owned by HCL.

## 12. Public API Surface

Initial administrator operations:

```text
POST /v1/scenarios
POST /v1/scenarios/{id}/revisions
POST /v1/competitions
POST /v1/competitions/{id}/teams
POST /v1/competitions/{id}/prepare
GET  /v1/competitions/{id}/status
```

Sandbox and lease operations:

```text
GET  /v1/sandboxes
GET  /v1/sandboxes/{id}
POST /v1/leases
POST /v1/leases/{id}/renew
POST /v1/leases/{id}/release
```

Run and observation association:

```text
POST /v1/runs
POST /v1/runs/{id}/links
POST /v1/runs/{id}/finish
GET  /v1/runs/{id}/manifest
```

Mutating asynchronous endpoints return operation/job identity and current state rather than blocking for Sysbox completion. The OpenAPI contract is the source of truth for the CLI client.

## 13. First-Delivery CLI

```text
cyberfield scenario publish ./scenarios/campus-easy
cyberfield competition create competition.yaml
cyberfield competition prepare <competition-id>
cyberfield competition status <competition-id>

cyberfield sandbox list
cyberfield sandbox inspect <sandbox-id>
cyberfield sandbox retry <sandbox-id>

cyberfield lease release <lease-id>
cyberfield run link <run-id> --gateway-session <session-id>
cyberfield run manifest <run-id>
```

## 14. Testing Strategy

Unit tests cover state transitions, policy intersection, lease exclusivity and expiry, idempotency-key construction, run association, and manifest completeness.

Contract tests run every adapter against a fake or test server and verify capability reporting, idempotent mutation, ambiguous-result observation, error classification, and external-reference mapping.

Integration tests use PostgreSQL and the selected job queue to verify atomic state/job/outbox writes, retry, worker restart, concurrent lease requests, optimistic concurrency, expiry, and reconciliation.

End-to-end tests use a controlled Linux host with Sysbox and the ingress gateway to prove the acceptance criteria below.

## 15. Acceptance Criteria

- One scenario revision provisions two independent sandbox instances.
- Team A cannot reach Team B's sandbox.
- Neither sandbox can reach the host management network, sibling sandboxes, cloud metadata, or arbitrary public internet.
- Explicitly allowed fixed destinations are reachable.
- Sysbox and CyberField restarts do not create duplicate topologies.
- Only healthy instances receive active leases.
- Lease expiry or release revokes access.
- Reset restores services and initial data.
- Files and mutations from the previous lease are absent after reset.
- Gateway sessions, SysArmor and Falco/Tetragon queries, judge results, and writeups can be referenced from a run manifest.
- Missing observation data produces an explicit incomplete manifest rather than false completeness.
- Reset or residue failure quarantines the sandbox and prevents reallocation.
- The full workflow is operable through API and CLI without direct database edits.

## 16. Evolution Path

The first milestone changes policies and capacity, not the core model:

```text
two statically prepared competition instances
  -> thirty competition instances
  -> warm pools and short rollout leases
  -> capacity-aware placement across Sysbox Agent hosts
  -> host-local ingress/egress data planes
  -> repeated CIDRs in isolated routing domains
  -> optional Kubernetes provider for compatible scenarios
```

The core invariants remain: one active exclusive lease owns one sandbox instance; an instance serves leases sequentially; and an explicit run-lease link records every sandbox used by a run. External observation systems remain independent throughout this evolution.

## 17. Implementation Status

### Completed: Scenario Provisioning Milestone

The first runnable vertical slice is implemented and verified:

- publish an immutable Sysbox scenario revision through the CyberField API or CLI;
- prepare two independently rendered sandbox instances with deterministic, non-overlapping CIDRs;
- persist sandbox state, domain events, and durable provision intents in PostgreSQL;
- execute provisioning asynchronously with River;
- recover after a Worker stops after Sysbox accepts apply by observing the same persisted run without repeating topology, plan, or apply mutations;
- mark a sandbox `Ready` only after the provider operation succeeds and topology health is healthy;
- quarantine permanent failures and exhausted jobs through the authoritative provision-worker finalizer; and
- inspect sandbox identity and state through the API-backed CLI, with additional revision, generation, version, and operation status/error diagnostics available through the public API.

This milestone intentionally does not alter the approved domain or network-policy contracts in this document.

### Subsequent Plans

The next implementation plans remain separate milestones:

1. **Lease and Ingress:** exclusive sandbox allocation, expiry/renewal, access grants, and revocation.
2. **Observation and Manifest:** external Gateway/EDR references, weak and strong Run association, completeness, and immutable manifests.
3. **Reset and Reconciliation:** release workflow, reset and residue checks, pool return, manual retry/quarantine controls, and periodic convergence.
