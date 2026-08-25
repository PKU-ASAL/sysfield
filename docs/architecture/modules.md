# Module Boundaries

CyberField is a domain-oriented modular monolith with three process entrypoints.
Directory placement follows responsibility, not deployment topology.

| Area | Responsibility | May depend on |
| --- | --- | --- |
| `internal/domain` | Bounded contexts: state, transitions, ports, and use cases | Other `domain` packages (see order below) |
| `internal/transport/httpapi` | HTTP transport, authentication, serialization | `domain` projections |
| `internal/infra` | Anti-corruption adapters: Sysbox, PostgreSQL, River, Ansible, ingress, secrets, artifacts, Tetragon | `domain` ports and external clients |
| `internal/platform` | Process configuration | Standard library |
| `internal/testkit` | Test-only helpers (PostgreSQL schema) | PostgreSQL |
| `cmd` | Composition roots | Every module required to assemble one process |

## Domains

`internal/domain` holds one package per bounded context:

| Package | Responsibility |
| --- | --- |
| `scenario` | Immutable scenario bundles, topology, publishing |
| `sandbox` | Sandbox lifecycle, network leases, provider operations |
| `initialization` | Ansible initialization, generated values, digest verification |
| `access` | WireGuard access leases, connections, profiles |
| `competition` | Competition lifecycle, preparation, scoring, submissions |
| `competitionrunner` | Maps the frozen team/challenge matrix to sandboxes |
| `observation` | Observation sources, Tetragon rollout bundles |
| `scenarioverify` | Scenario service/network verification |

## Domain dependency order

Domain dependencies point toward consumer-owned ports:

```text
sandbox           -> scenario
initialization    -> scenario, sandbox
access            -> sandbox
competition       -> sandbox
scenarioverify    -> initialization
competitionrunner -> scenario, sandbox, initialization, competition, scenarioverify
scenario          -> (leaf)
observation       -> (leaf)
```

The API and Worker never execute host network commands. The Ingress Agent does
not understand Team, Challenge, Assignment, or scoring semantics. Sysbox IDs,
WireGuard peers, nftables names, and PostgreSQL rows remain adapter details.

New capabilities should first define domain state and a narrow port, then add a
use case and finally an adapter. Shared behavior belongs in a named domain
package; do not introduce generic `common` or `utils` packages.
