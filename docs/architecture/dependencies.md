# Internal Dependency Boundaries

CyberField is a domain-oriented modular monolith. Dependencies point toward
consumer-owned domain interfaces:

```text
domain (bounded contexts) <- transport
domain <- infra (adapters)
domain + transport + infra <- cmd
```

An arrow from A to B means B may consume bounded types or ports from A.

Rules enforced by `tests/architecture`:

- domain packages do not import transport, infra, platform, cmd, pgx, River,
  or host command execution;
- interfaces are declared by the consumer;
- HTTP transport does not import concrete PostgreSQL, River, Sysbox, Ansible,
  or privileged Ingress Agent implementations;
- pgx is restricted to the PostgreSQL adapter and PostgreSQL test kit;
- River is restricted to the River adapter and process composition;
- `os/exec` is restricted to Ansible and the privileged Ingress Agent;
- Ingress Agent does not import Competition concepts;
- legacy generic directories cannot reappear;
- non-generated production Go files cannot exceed 700 lines; test files cannot
  exceed 1000 lines.

The `cmd` packages are composition roots and may import the components needed
for their process. Internal packages never import `cmd`.
