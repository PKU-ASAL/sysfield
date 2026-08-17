# Internal Dependency Boundaries

CyberField is a domain-oriented modular monolith. Dependencies point toward
consumer-owned domain interfaces:

```text
catalog -> sandbox -> initialization
                  \-> access
catalog + sandbox + initialization + access -> competition

domains <- transport
domains <- adapters
domains + transport + adapters <- cmd
```

An arrow from A to B means B may consume bounded types or ports from A.
`observation` may correlate bounded Catalog, Sandbox, and Competition
identities, but no domain depends on Observation for correctness.

Rules enforced by `tests/architecture`:

- domains do not import transports, adapters, platform composition, commands,
  pgx, River, or host command execution;
- interfaces are declared by the consumer;
- HTTP transport does not import concrete PostgreSQL, River, Sysbox, Ansible,
  or privileged Ingress Agent implementations;
- pgx is restricted to the PostgreSQL adapter and PostgreSQL test kit;
- River is restricted to the River adapter and process composition;
- `os/exec` is restricted to Ansible and the privileged Ingress Agent;
- Ingress Agent does not import Competition concepts;
- legacy generic directories cannot reappear;
- non-generated production Go files cannot exceed 700 lines.

The `cmd` packages are composition roots and may import the components needed
for their process. Internal packages never import `cmd`.
