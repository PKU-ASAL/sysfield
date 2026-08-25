# Ingress Operations

CyberField separates the unprivileged control plane from host networking:

```text
Web / Runner -> cyberfieldd api -> PostgreSQL/River -> cyberfieldd worker
                                                        |
                                                        v
                                              Unix socket ingress agent
                                                        |
                                                        v
                                      WireGuard, routing, iptables-nft
```

`cyberfieldd api` and `cyberfieldd worker` never execute `ip`, `wg`, `nft`, or
`iptables`. The host-local `cyberfield-ingress` process is the only component
with `CAP_NET_ADMIN`.

## Host prerequisites

- WireGuard kernel support and `wireguard-tools`;
- iproute2, nftables, and iptables using the nftables backend;
- Docker's `DOCKER-USER` chain when Sandbox nodes use Docker networks;
- a UDP endpoint reachable by Runners;
- a 32-byte WireGuard private key file with mode `0600`.

Generate the gateway key once as the deploying administrator. Keep the source
file private; the systemd and Docker sections install it with their respective
service identities:

```sh
umask 077
wg genkey >ingress.key
wg pubkey <ingress.key >ingress.pub
```

This is deployment-time privilege. Lease creation, rotation, expiry, and revoke
are API operations and require no sudo.

## systemd deployment

Install `deployments/systemd/cyberfield-ingress.service`, create the dedicated
Agent user and shared socket group, and add the Worker service user to that
group. The private key remains readable only by the Agent:

```sh
sudo groupadd --system cyberfield
sudo useradd --system --no-create-home --gid cyberfield \
  --shell /usr/sbin/nologin cyberfield-ingress
sudo usermod -a -G cyberfield cyberfield-worker
sudo install -d -o root -g cyberfield -m 0750 /etc/cyberfield
sudo install -o cyberfield-ingress -g cyberfield -m 0600 \
  ./ingress.key /etc/cyberfield/ingress.key
sudo install -o root -g cyberfield -m 0640 \
  ./ingress.pub /etc/cyberfield/ingress.pub
```

Then install and start the unit:

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now cyberfield-ingress
```

The agent creates `wg-cyberfield`, assigns `10.250.0.1/24`, loads the private
key, listens on UDP 51820, enables forwarding, initializes the firewall, and
creates `/run/cyberfield/ingress.sock` with mode `0660`.
The unit places the global xtables lock in that same writable runtime directory;
the rest of `/run` remains protected by the systemd filesystem sandbox.

The privileged Agent also enforces the final network trust boundary. Its
`-runner-client-pool` defaults to the network prefix of `-gateway-address`;
`-sandbox-address-space` defaults to `10.0.0.0/8` and must match
`CYBERFIELD_NETWORK_ADDRESS_SPACE`; `-sandbox-prefix-bits` defaults to `24`
and must match `CYBERFIELD_NETWORK_SUBNET_BITS`. Apply requests are rejected
before any host command unless the Runner address is a usable `/32` in the
client pool and the Sandbox CIDR is exactly one platform allocation unit in
the managed address space. A Sandbox CIDR cannot overlap the Runner pool or
gateway prefix. The gateway, network, broadcast, default-route, broader,
and out-of-range addresses are never accepted.
Runner pools are restricted to masked IPv4 prefixes from `/16` through `/30`.

The Unix socket is granted only to the trusted CyberField Worker. It is an
administrative control channel, not a tenant security boundary. Agent-side
validation limits each operation to one platform-sized Sandbox subnet even if
the Worker is faulty or sends stale data. The control plane automatically adds
the Runner pool to `CYBERFIELD_NETWORK_RESERVED_CIDRS`; the PostgreSQL network
allocator skips every `/24` that overlaps this carve-out, and Scenario publish
preflight uses the same reserved list.
The Agent accepts only socket mode `0600` or `0660`; world-readable or
world-writable socket modes are rejected at startup.

Every active peer receives an explicit `/32` route through the WireGuard
interface. This also supports a Runner pool outside the gateway's connected
prefix. Revoke removes that exact route idempotently. Every 30 seconds the
Agent reruns interface and firewall reconciliation; a removed rule or downed
link is repaired, and transient repair failures are logged and retried.

Control-plane configuration:

```sh
export CYBERFIELD_INGRESS_ENDPOINT='vpn.example.org:51820'
export CYBERFIELD_INGRESS_GATEWAY_PUBLIC_KEY="$(cat /etc/cyberfield/ingress.pub)"
export CYBERFIELD_INGRESS_HELPER_SOCKET='/run/cyberfield/ingress.sock'
```

Derive `CYBERFIELD_INGRESS_GATEWAY_PUBLIC_KEY` from the same private key mounted
by the Agent. Do not generate or maintain an independent public-key setting.
The Agent health protocol reports the public key actually configured on the
live interface, so deployment automation can compare it before admitting the
Worker:

```sh
/usr/local/bin/cyberfield-ingress \
  -health-check \
  -socket /run/cyberfield/ingress.sock
```

The command exits nonzero unless the interface is administratively up, its
operational state is not down, and the configured address, derived
public key, listen port, IPv4 forwarding, forwarding chain, Sandbox CIDR set,
and default-deny rule are all present. Its JSON output includes the live public
key. A socket file by itself is not considered healthy.

## Docker deployment

The Agent container is the only container granted `NET_ADMIN` and uses host
networking. The API and worker run unprivileged:

The images use distinct users and one shared socket group. The Worker runs as
UID `10001`, the Ingress Agent runs as UID `10002`, and both use GID `10001`.
Docker keeps `/proc/sys` read-only even when a container has `NET_ADMIN`, so
enable forwarding persistently on the host. Compose performs a read-only
preflight and refuses to start the Agent if this value is not `1`:

```sh
printf '%s\n' 'net.ipv4.ip_forward = 1' | \
  sudo tee /etc/sysctl.d/90-cyberfield-ingress.conf >/dev/null
sudo sysctl --system
test "$(sysctl -n net.ipv4.ip_forward)" = 1
```

Then prepare the bind mounts once before starting Compose:

```sh
sudo install -d -o 10002 -g 10001 -m 0750 /run/cyberfield
sudo install -o 10002 -g 10001 -m 0600 \
  ./ingress.key /etc/cyberfield/ingress.key
```

The `0600` key is readable only by the Agent UID. The Agent owns the `0750`
runtime directory and creates a `0660` socket for GID `10001`; the Worker sees
that directory through a read-only bind mount and can connect to the socket but
cannot replace it. The Agent also places `xtables.lock` in this directory. Do
not make either the key or socket world-readable.

```sh
export CYBERFIELD_INGRESS_PRIVATE_KEY_FILE=/etc/cyberfield/ingress.key
export CYBERFIELD_INGRESS_RUNTIME_DIR=/run/cyberfield
export CYBERFIELD_INGRESS_GATEWAY_ADDRESS='10.250.0.1/24'
export CYBERFIELD_INGRESS_RUNNER_CLIENT_POOL='10.250.0.0/24'
export CYBERFIELD_INGRESS_RECONCILE_INTERVAL='30s'
export CYBERFIELD_NETWORK_ADDRESS_SPACE='10.0.0.0/8'
export CYBERFIELD_NETWORK_SUBNET_BITS='24'
export CYBERFIELD_POSTGRES_PASSWORD='<URL-safe-random-password>'
export CYBERFIELD_INGRESS_ENDPOINT='vpn.example.org:51820'
export CYBERFIELD_INGRESS_GATEWAY_PUBLIC_KEY='<public-key>'
export CYBERFIELD_ADMIN_TOKEN='<random-admin-token>'
export CYBERFIELD_SECRET_MASTER_KEY='<padded-base64-32-byte-key>'
export CYBERFIELD_SYSBOX_TOKEN='<sysbox-token>'

docker compose -f deployments/compose/compose.yaml --profile control-plane up -d --build
```

`deployments/compose/.env.example` lists every required value. Compose binds
PostgreSQL and the CyberField API to `127.0.0.1` by default, starts the Agent with the control plane,
and waits for its live gateway health check before starting the Worker. The API
has no Agent dependency, socket mount, helper environment, or network
capability. Compose also separates credentials by process role: only the API
receives `CYBERFIELD_ADMIN_TOKEN`; only the Worker receives the Sysbox URL,
Sysbox token, Agent identity, and Ingress Agent socket path. Database, encrypted
profile storage, gateway identity, and managed address-space settings remain
shared because both processes operate on the same durable desired state. The
Worker cannot impersonate an API administrator, and the API cannot issue
Sysbox or privileged Agent operations directly.

The Agent drops every container capability before adding only
`NET_ADMIN` and never runs as root. Its only executable has the matching
`cap_net_admin=ep` file capability; this is required because Docker does not
place `cap_add` capabilities in the effective set of a non-root process by
itself. The Agent passes that same sole capability through the ambient set when
it starts `ip`, `wg`, `nft`, `iptables`, and `sysctl`; no other capability is
effective in the Agent or those children. The Agent and Worker images share
fixed group ID `10001`, so the `0660` socket is available without making it
world writable. Startup rejects
missing or placeholder administrator credentials and rejects unencrypted
profile storage.

The API carries administrator and Team bearer tokens and serves one-time
WireGuard profiles, so its HTTP listener is not a public security boundary.
For external access, place a TLS-terminating reverse proxy on the host or an
upstream load balancer and proxy it to `127.0.0.1:9880`. Validate certificate
management, request-size limits, timeouts, and sensitive-header log redaction
at that boundary. Explicitly setting `CYBERFIELD_API_HOST_ADDR` can change the
host binding for a controlled private network, but never expose port 9880 directly to the public Internet over HTTP.

## Database upgrade preflight

Migration 016 adds a uniqueness constraint for live Runner addresses. Before
upgrading an existing database, check for duplicate addresses among leases that
still own a live address:

```sql
SELECT client_address, count(*) AS live_lease_count,
       array_agg(id ORDER BY created_at) AS lease_ids
FROM access_leases
WHERE state IN ('requested', 'configuring', 'active', 'revoking', 'failed')
GROUP BY client_address
HAVING count(*) > 1;
```

The query must return no rows. If it returns duplicates, stop the upgrade and
revoke the stale leases through CyberField. If normal revoke cannot complete,
quarantine the affected Connections and reconcile their Agent peers and rules
before changing lease state. Do not choose an arbitrary row to delete: first
confirm which lease is current for each Connection and preserve its Sandbox.
Run the query again, then apply migration 016 only after it is empty.

## Competition connection API

An administrator creates a Team, Challenge, and Assignment. Team creation
returns its bearer token once; PostgreSQL stores only the SHA-256 hash. A Team
then creates one stable Connection for its Assignment:

```text
POST /v1/assignments/{assignment}/connection
GET  /v1/connections/{connection}
POST /v1/connections/{connection}/profile
POST /v1/connections/{connection}/rotate
POST /v1/connections/{connection}/revoke
```

Administrator operations use `Authorization: Bearer <admin-token>`. Team
operations use the Team token returned by `POST /v1/admin/teams`. Low-level
Scenario, Sandbox, and Access Lease APIs are administrator-only whenever an
administrator token is configured. The complete contract is in
`schemas/openapi.yaml`.

Profile download sends the one-time token in the
`X-CyberField-Profile-Token` request header. The deprecated token-in-path GET
form remains only for compatibility and should not be exposed by the
competition UI or logged by new clients.

The complete profile token expires after five minutes and can be consumed once.
When rotating, CyberField activates the replacement Lease, atomically promotes
it to current, and durably revokes the old Lease. Sandbox topology, services,
data, and Canary values are unchanged.

## Verification

> The privileged single-host ingress gate was retired with the
> `scripts/single-host/` runtime; this section is retained as a historical
> description of the isolation guarantees it exercised.

The retired single-host gate created an isolated Runner network namespace and veth
underlay, imports the one-time profile with `wg-quick`, reaches the assigned
Sandbox service, deliberately routes a second Sandbox through WireGuard, proves
the gateway denies it, and removes temporary resources. It does not trust a
caller-supplied peer CIDR: it creates a temporary Lease for the peer Sandbox,
downloads that one-time profile, derives the peer CIDR from its `AllowedIPs`,
and revokes the temporary Lease before testing isolation. Both profile tokens
are checked for immediate second-download rejection, before revocation can
mask a one-time-storage defect.

The gate also starts a temporary HTTP listener bound to the WireGuard gateway
address. It verifies the listener locally, deliberately routes that address
through the Runner tunnel, and requires the Runner request to fail. This proves
the Agent's WireGuard input policy denies host-local services independently of
cross-Sandbox forwarding policy. The listener, namespace, profiles, and any
outstanding test Leases are removed by the exit trap.

```sh
sudo -E env \
  CYBERFIELD_API_URL=http://127.0.0.1:9880 \
  CYBERFIELD_ADMIN_TOKEN=<admin-token> \
  CYBERFIELD_INGRESS_SANDBOX=<target-ready-sandbox> \
  CYBERFIELD_INGRESS_PEER_SANDBOX=<other-ready-sandbox> \
  # (retired) scripts/single-host/ingress-gate.sh
```

The host probe defaults to `10.250.0.1:19980`. Set
`CYBERFIELD_INGRESS_GATEWAY_HOST` when the deployed gateway uses another
address, or `CYBERFIELD_INGRESS_HOST_PROBE_PORT` when that port is already in
use. The gate requires `python3` only to provide this disposable listener.

The external-runner gate was also verified from a separate Docker bridge
namespace: the client completed a WireGuard handshake with the host bridge
endpoint, exchanged traffic with its assigned Sandbox, and remained unable to
reach a second Sandbox after deliberately adding that CIDR to its WireGuard
route. A second physical host should use the same exported profile and the
deployment's public `CYBERFIELD_INGRESS_ENDPOINT` for final site acceptance.

Prometheus metrics are exposed at `/metrics`, including Sandbox, Connection,
Access Lease, initialization, job intent, River state, failure classification,
initialization duration, and oldest scheduled-job age.
