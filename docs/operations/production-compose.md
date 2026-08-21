# Production Docker Compose

Docker Compose is the supported single-host deployment for PostgreSQL,
CyberField API, Worker, Web Console, and Ingress Agent. Sysbox remains a host prerequisite.

## Host Prerequisites

- Docker Engine with Compose v2;
- a healthy Sysbox API and online Sysbox Agent;
- WireGuard kernel support and `/dev/net/tun`;
- permission for the Ingress Agent's `CAP_NET_ADMIN` process to enable host IPv4 forwarding;
- one WireGuard gateway private key with mode `0600`, `0640`, or `0400`.

The Ingress Agent is the only CyberField container with `CAP_NET_ADMIN`. API and
Worker containers run as unprivileged users and never execute host network
commands.

## Configure

Create the private environment file from the supplied template and restrict it:

```bash
cp deployments/compose/.env.example deployments/compose/.env
chmod 600 deployments/compose/.env
```

Set all placeholder secrets and addresses. `CYBERFIELD_SYSBOX_URL` is resolved
inside the Worker container. `CYBERFIELD_SYSBOX_HEALTH_URL` is resolved on the
host by the deployment preflight; keeping these separate avoids Docker DNS and
host-listener ambiguity.

When adopting the managed lifecycle for an already-running `cyberfield-prod`
project, migrate its effective container configuration without printing secrets:

```bash
make compose-env-from-running
```

The migration reads only a whitelist of CyberField settings, resolves the
actual Docker host-gateway address from the Worker container, and atomically
writes the git-ignored `deployments/compose/.env` with mode `0600`. It refuses
to overwrite an existing file unless the operator explicitly uses the tool's
`-force` option.

## Lifecycle

```bash
make compose-up
make compose-status
make compose-down
```

The Web Console listens on `CYBERFIELD_WEB_HOST_ADDR` and
`CYBERFIELD_WEB_PORT` (defaults to `127.0.0.1:8080`). It proxies public API and
SSE requests to the API container over the private Compose network. Teams and
administrators therefore use one browser origin, while PostgreSQL, Worker, and
Ingress Agent remain unreachable from the browser.

`compose-up` performs the following bounded sequence:

1. validates Docker, Compose, the private environment, and gateway key modes;
2. verifies the host-visible Sysbox health endpoint;
3. validates the fully expanded Compose configuration;
4. builds and starts the project;
5. waits up to 120 seconds for PostgreSQL, Ingress Agent, API, and Worker health.

On failure it prints the last service logs without printing environment secrets.
`compose-up` and `compose-down` serialize managed lifecycle changes with a
project-scoped lock and reject containers whose deployment identity does not
match the private environment. `compose-down` stops and removes only the exact
container IDs validated under that lock; named volumes and the project network
are retained for recovery. It does not delete unrelated Sysbox topologies or
Docker resources.

## Readiness

- PostgreSQL uses `pg_isready`;
- Ingress Agent inspects the live WireGuard interface, key, address, forwarding,
  host-input guard, and nftables state;
- API checks its PostgreSQL connection before returning HTTP 200;
- Worker checks its process identity, Ingress socket, Sysbox API, online Agent,
  and fresh inventory.

`restart: unless-stopped` handles process restarts. River jobs, Sandbox provider
operations, Access Leases, profile records, and network allocations remain in
PostgreSQL. Worker startup immediately reconciles active and expired Access
Leases before entering the periodic loop. The Agent socket and ownership fencing
state use Compose-managed volumes, so a host reboot does not depend on recreating
or repairing `/run/cyberfield` with sudo.

## Multi-Host Evolution

In a multi-host deployment the central Compose project runs PostgreSQL, API, and
Worker. Each gateway host runs one Ingress Agent deployment alongside its host
Sysbox runtime. The Unix socket transport is replaced by authenticated mTLS RPC;
the Access service continues using the same Ingress port, so the domain and API
contracts do not change.
