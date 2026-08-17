# Domain-Oriented Repository Restructure Design

## Goal

Restructure CyberField once into a clear, domain-oriented modular monolith before
implementing the two-Team, two-Challenge competition pilot. The migration must
remove the current generic `core`, `workflow`, `api`, and `infra` buckets,
strengthen enforceable dependency boundaries, split oversized files, and retain
all existing runtime behavior and deployment contracts.

This design is a prerequisite for
[`2026-08-17-two-team-two-challenge-pilot-design.md`](./2026-08-17-two-team-two-challenge-pilot-design.md).
Competition Pilot implementation begins only after the restructured version
passes automated and live production-equivalence gates.

## Decision

CyberField remains one Go module and one repository containing three process
entrypoints. Internal Go code uses Go's `internal` visibility boundary and is
organized first by business domain, then by transport and adapter role.

Top-level `packages` is reserved for components that have an independent
distribution or external consumer. It does not contain CyberField's internal Go
domains.

The restructure is performed as one migration stage. There is no long-lived
dual layout, forwarding package, type alias compatibility layer, or period in
which new Competition features are added to both structures. Internal commits
remain small enough to review, but only the completed and verified result is
deployed.

## Top-Level Layout

The repository root remains shallow:

```text
api/           OpenAPI contract
cmd/           process composition roots
deployments/   Compose, Dockerfiles, and systemd units
docs/          architecture, operations, specs, and plans
internal/      private Go domains, transports, and adapters
packages/      independently distributed components
scenarios/     immutable Scenario Bundle sources
scripts/       deployment and privileged acceptance workflows
tests/         cross-package architecture, contract, integration, and E2E tests
tools/         development, migration, release, and diagnostic tools
```

The existing externally meaningful packages remain:

```text
packages/
  ansible-connection/
  scenario-schema/
```

Future SDKs may enter `packages` only when they have an explicit external API,
versioning, ownership, and release contract. Internal code is not moved there
for visual symmetry.

## Internal Layout

The target structure is:

```text
internal/
  catalog/
  sandbox/
  initialization/
  access/
  competition/
  observation/

  transport/
    httpapi/

  adapters/
    postgres/
    river/
    sysbox/
    ansible/
    artifact/
    secret/
    ingress/
      client/
      agent/

  platform/
    config/

  testkit/
    postgres/
```

Directories represent ownership boundaries rather than deployment topology.
API and Worker composition share the same domains while receiving different
adapters and credentials. The Ingress Agent imports only its protocol and host
network implementation; it does not import competition semantics.

## Domain Responsibilities

### Catalog

`internal/catalog` owns Scenario identity, immutable Revisions, Bundle metadata,
publication, resolve behavior, certified release metadata, and publication
ports. It does not provision a Sandbox or execute Ansible.

Representative files:

```text
model.go
revision.go
bundle.go
ports.go
service.go
publish.go
resolve.go
```

### Sandbox

`internal/sandbox` owns the Sandbox aggregate, generation, provider operation,
global network lease, state transitions, provisioning, observation,
quarantine, destruction, and reclaim behavior. It consumes an immutable Catalog
Revision through a narrow contract.

Representative files:

```text
model.go
state.go
network.go
ports.go
service.go
provision.go
destroy.go
reconcile.go
```

### Initialization

`internal/initialization` owns initialization manifests, generated values,
Canary definitions and instances, initialization attempts, rendering,
verification, and value-verification ports. It coordinates a selected Sandbox
generation but does not understand Sysbox provider handles or Ansible process
details.

Representative files:

```text
model.go
manifest.go
generated_value.go
canary.go
ports.go
service.go
render.go
initialize.go
verify.go
```

### Access

`internal/access` owns Access Lease, Connection, one-time Profile, rotation,
revocation, profile cleanup, reconciliation, Runner client allocation, and the
port used to request Ingress desired state. It may refer to a Sandbox identity
and managed CIDR but never executes `wg`, `ip`, `iptables`, or `nft` directly.

Representative files:

```text
lease.go
connection.go
profile.go
ports.go
service.go
create.go
rotate.go
revoke.go
reconcile.go
cleanup.go
```

### Competition

`internal/competition` owns the event extension: Competition, Team membership,
Challenge, Preparation, Preparation Item, Assignment, Submission,
CanaryAssignment, lifecycle commands, and participant authorization. It
coordinates Catalog, Sandbox, Initialization, and Access through consumer-owned
interfaces.

Representative files:

```text
competition.go
team.go
challenge.go
preparation.go
assignment.go
submission.go
ports.go
service.go
freeze.go
prepare.go
lifecycle.go
```

Competition is not imported by Catalog, Sandbox, Initialization, Access,
Sysbox, Ansible, or the Ingress Agent.

### Observation

`internal/observation` owns observation source registration, collection state,
bounded correlation identity, time windows, and external data references. It
does not store LLM payloads, EDR events, PCAP, or business logs and does not
import vendor SDKs into the domain.

## Transport

`internal/transport/httpapi` owns HTTP routing, authentication, RBAC, request
validation, serialization, status mapping, and transport DTOs. Handlers depend
on small interfaces defined next to the consuming handler or domain use case.
They never construct PostgreSQL stores, River clients, Sysbox clients, Ansible
executors, or Linux network commands.

Feature files remain shallow:

```text
server.go
auth.go
errors.go
catalog.go
sandbox.go
access.go
competition.go
observation.go
metrics.go
```

The public OpenAPI source remains at `api/openapi.yaml` and is checked against
the registered routes and DTO expectations.

## Adapters

### PostgreSQL

`internal/adapters/postgres` implements domain repository and transaction ports
over one shared pool. It remains one package so multi-domain atomic operations,
including Competition Assignment commit and Access rotation, can use one
transaction without leaking pgx into a domain.

Files and tests are split by domain:

```text
store.go
transactions.go
catalog.go
catalog_test.go
sandbox.go
sandbox_test.go
initialization.go
initialization_test.go
access.go
access_test.go
competition.go
competition_test.go
migrations/
```

The current aggregate `store_test.go` is deleted after its tests move to the
owning feature files. Migration SQL and its embed package move beside the
PostgreSQL adapter without changing migration names, order, checksums, or
runtime behavior.

### River

`internal/adapters/river` owns River argument types, workers, retry policy,
queue registration, and calls into domain application interfaces. Files are
grouped by domain, but River types never enter domain packages.

### Sysbox And Ansible

`internal/adapters/sysbox` remains the anti-corruption layer for the public
Sysbox API. It translates Catalog and Sandbox ports to public provider
operations and provider-neutral guest operations. It never imports Competition
or Access.

`internal/adapters/ansible` implements Initialization execution. The existing
large executor is split into executor, inventory, workspace, process, and
result responsibilities. Sysbox tokens and generated values retain their
current protected transport and logging behavior.

### Ingress

Ingress is divided into two packages because the Worker client and privileged
Agent have different trust boundaries:

```text
internal/adapters/ingress/client/
  client.go
  protocol.go

internal/adapters/ingress/agent/
  service.go
  server.go
  protocol.go
  interface.go
  firewall.go
  lease_rules.go
  ownership.go
  readiness.go
  command.go
```

The client implements the Access domain's desired-state port. The Agent owns
WireGuard, host routes, host input/forward policy, nftables state, operation
fencing, persisted ownership, and readiness. Agent code must not import Team,
Challenge, Competition, Assignment, Submission, or scoring types.

### Artifact And Secret

`internal/adapters/artifact` and `internal/adapters/secret` implement storage
ports owned by Catalog or Initialization. Filesystem and cryptographic details
remain outside domain packages. Existing path, permission, encryption, and
atomic-write protections are preserved.

## Platform And Composition

`internal/platform/config` parses and validates process configuration. It owns
no business state and is imported only by composition roots or adapters.

The three `cmd` trees remain standard Go composition roots:

```text
cmd/cyberfield/
cmd/cyberfieldd/
cmd/cyberfield-ingress/
```

Large wiring functions are split by process or role inside their command
package. `cmd` may import every component needed to assemble a process; no
internal package may import `cmd`.

## Dependency Direction

The allowed domain direction is acyclic:

```text
catalog
   |
   v
sandbox -------> access
   |
   v
initialization

catalog + sandbox + initialization + access
                    |
                    v
               competition
```

Observation consumes bounded identity values and ports without becoming a
dependency required by domain correctness.

The technical dependency direction is:

```text
domains <- transport
domains <- adapters
domains + transport + adapters <- cmd
```

Interfaces are declared by their consumer. For example, Sandbox declares the
provider port implemented by the Sysbox Adapter; Access declares the gateway
port implemented by the Ingress Client. No domain imports an adapter to obtain
an interface.

Domain packages may import lower-level domain value types only along the
approved graph. They may not import transport, adapters, platform, cmd, pgx,
River, Sysbox clients, Ansible, or host command execution.

## Existing-To-Target Mapping

| Existing ownership | Target ownership |
| --- | --- |
| `internal/core/scenario.go` | `internal/catalog` |
| `internal/core/sandbox.go`, `network.go`, Sandbox events | `internal/sandbox` |
| initialization parts of `internal/core` and `internal/workflow` | `internal/initialization` |
| provisioning, topology network, and destroy workflows | `internal/sandbox` |
| `internal/core/access.go`, `internal/connection`, `internal/profile` | `internal/access` |
| `internal/core/competition.go` | `internal/competition` |
| `internal/api` | `internal/transport/httpapi` |
| `internal/adapter/sysbox` | `internal/adapters/sysbox` |
| `internal/adapter/ansible` | `internal/adapters/ansible` |
| `internal/infra/jobs` | `internal/adapters/river` |
| `internal/infra/postgres` | `internal/adapters/postgres` |
| `internal/infra/artifact`, `secret` | `internal/adapters/artifact`, `secret` |
| `internal/ingress` application behavior | `internal/access` |
| `internal/ingress` Unix client | `internal/adapters/ingress/client` |
| `internal/ingress` privileged behavior | `internal/adapters/ingress/agent` |
| `internal/infra/config` | `internal/platform/config` |
| `internal/testdb` | `internal/testkit/postgres` |
| top-level `migrations` | `internal/adapters/postgres/migrations` |

After migration, the following generic or mixed-ownership directories must not
exist:

```text
internal/core
internal/workflow
internal/api
internal/infra
internal/adapter
internal/connection
internal/profile
internal/ingress
```

## File And Package Rules

- One production file owns one aggregate, use case, adapter responsibility, or
  protocol concern.
- Domain models, state transitions, errors, and consumer-owned ports remain in
  their domain.
- HTTP DTOs remain in HTTP transport.
- PostgreSQL rows, SQL, and transaction helpers remain in PostgreSQL.
- River args and workers remain in River.
- Sysbox JSON and provider coordinates remain in the Sysbox Adapter.
- WireGuard and Unix protocol DTOs remain inside Ingress adapters.
- No new `common`, `utils`, `helpers`, or generic `manager` package is allowed.
- Production files should remain below 500 lines. A non-generated production
  file above 700 lines fails the architecture gate.
- Tests live next to the package for unit behavior. Cross-package behavior
  belongs in `tests/architecture`, `tests/contract`, `tests/integration`, or
  `tests/e2e`.
- Aggregate test files are split when unrelated feature fixtures or behaviors
  begin sharing one file.

## Architecture Enforcement

`tests/architecture` is expanded to reject regressions automatically:

- domain imports of `adapters`, `transport`, `platform`, or `cmd`;
- HTTP transport imports of PostgreSQL, River, Sysbox, Ansible, or the Ingress
  Agent;
- pgx imports outside the PostgreSQL Adapter and test kit;
- River imports outside the River Adapter and composition roots;
- `os/exec` outside Ansible, the Ingress Agent, and explicitly approved tooling;
- Competition imports from Catalog, Sandbox, Initialization, Access, Sysbox,
  Ansible, or the Ingress Agent in the wrong direction;
- Ingress Agent imports of competition concepts;
- reappearance of deleted generic directories;
- non-generated production Go files above the agreed hard limit;
- OpenAPI operations without registered handlers or contract coverage.

Go already rejects import cycles. Architecture tests additionally encode the
approved cross-domain graph so a logically reversed but acyclic dependency also
fails.

## Behavior-Preservation Contract

The restructure stage changes internal import paths and file ownership only. It
does not intentionally change:

- OpenAPI paths, request bodies, response bodies, or status behavior;
- `cyberfieldd api`, `worker`, and `all` process modes;
- CyberField CLI commands;
- Ingress Agent flags or Unix socket protocol;
- Compose service names, environment variables, health checks, volumes, or
  published ports;
- PostgreSQL tables, migration identity, or stored data semantics;
- River job kinds, argument encoding, uniqueness, retry, or idempotency;
- Scenario Bundle schema or Ansible Connection Plugin behavior;
- Sysbox public API use or provider operation identity;
- Sandbox, initialization, Canary, Access Lease, Connection, profile, rotate,
  revoke, or destroy state transitions;
- secret handling, logging redaction, and filesystem permissions.

No database migration is introduced solely for directory movement. Existing
Ready Sandboxes and durable jobs must remain readable and operable after the
new binaries start against the current database and volumes.

## Migration Strategy

The current production hardening work is first committed as a clean, reviewed
baseline and tagged with an explicit pre-restructure tag. The restructuring
stage then proceeds through reviewable commits:

1. add the target architecture tests and documented dependency graph;
2. move domain models, state transitions, errors, and consumer ports;
3. move application services into their owning domains;
4. move transport and adapters and update process composition;
5. move PostgreSQL migrations without changing their embedded identity;
6. split oversized production and test files by responsibility;
7. delete every old generic directory and all temporary aliases;
8. run automated, Compose, and live equivalence gates;
9. deploy only the completed restructured version.

Intermediate commits may not be deployed and may not receive Competition Pilot
features. Mechanical moves and behavioral edits are not mixed in one commit
when they can be separated. Git rename history is preserved where practical.

## Verification Gates

### Static And Unit Gate

```text
go test ./...
go test -race ./...
go vet ./...
Python Ansible plugin tests
architecture dependency tests
OpenAPI validation
git diff --check
```

### Persistence And Contract Gate

- run every existing migration against an empty database;
- start new binaries against a copy of the current production database;
- verify existing Sandbox, initialization, Canary, Access, Connection, and
  River records decode without rewriting them;
- run PostgreSQL integration, River retry/restart, HTTP contract, scenario, and
  Sysbox anti-corruption tests;
- verify migration names, ordering, and effective schema remain unchanged.

### Deployment Gate

- rebuild API, Worker, and Ingress Agent images;
- validate Compose with the current private environment;
- start against the current PostgreSQL, artifact, secret, runtime, and ownership
  volumes;
- require PostgreSQL, API, Worker, and Ingress Agent health checks to pass;
- verify existing Compose lifecycle ownership fencing and rollback commands.

### Live Equivalence Gate

- read and observe the existing Ready Sandboxes;
- create, apply, download, rotate, and revoke real Access resources;
- prove a profile remains one-time;
- run two concurrent Runner namespaces against distinct Sandboxes;
- prove target access succeeds and cross-Sandbox and host access fail;
- restart API, Worker, Ingress Agent, and PostgreSQL and verify recovery;
- confirm River has no nonterminal residue and Ingress has no peer, namespace,
  route, or veth residue after revocation.

## Rollback

Because the restructure adds no business migration, rollback uses the
pre-restructure image and tag with the same private environment, PostgreSQL
volume, artifact and secret volumes, and Ingress state volumes. A failed live
gate stops the new deployment and restores the baseline binaries; it does not
rewrite database state or manually clean similarly named Sysbox resources.

Competition Pilot migrations and behavior begin only after the equivalent
restructured version is accepted, so rollback of the restructure is not mixed
with rollback of new competition data.

## Completion Criteria

The restructure is complete when:

- every target package exists and owns the responsibilities in this design;
- every listed legacy directory is absent;
- no forwarding package or compatibility type alias remains;
- architecture tests enforce the documented dependency graph;
- oversized production files are split below the hard gate;
- existing unit, race, Python, contract, integration, and E2E tests pass;
- the current production Compose deployment is replaced by the restructured
  build and all services are healthy;
- current persisted Sandboxes and jobs remain operable;
- the full real Ingress and restart/fault-recovery gate passes;
- a final read-only review finds no Critical or Important boundary or behavior
  regression;
- the Competition Pilot implementation plan references only the new package
  paths.

