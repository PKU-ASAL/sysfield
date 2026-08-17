# Module Boundaries

CyberField is a modular monolith with three process entrypoints. Directory
placement follows responsibility, not deployment topology.

| Area | Responsibility | May depend on |
| --- | --- | --- |
| `internal/core` | Domain state, transitions, and ports | Go standard library |
| `internal/workflow`, `connection`, `profile`, `ingress.Service` | Application use cases | Core ports and domain support |
| `internal/api` | HTTP transport, authentication, serialization | Application interfaces and domain projections |
| `internal/adapter` | Sysbox and Ansible anti-corruption adapters | Core ports and external clients |
| `internal/infra` | PostgreSQL, River, secrets, artifacts, configuration | Core ports and external libraries |
| `internal/ingress.LinuxHelper` | Privileged host-network adapter | Linux commands behind `CommandRunner` |
| `cmd` | Composition roots | Every module required to assemble one process |

The API and Worker never execute host network commands. The Ingress Agent does
not understand Team, Challenge, Assignment, or scoring semantics. Sysbox IDs,
WireGuard peers, nftables names, and PostgreSQL rows remain adapter details.

New capabilities should first define domain state and a narrow port, then add an
application service and finally an adapter. Shared behavior belongs in a named
domain package; do not introduce generic `common` or `utils` packages.
