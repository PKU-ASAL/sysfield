# CyberField

Production-oriented single-host deployment is documented in
[`docs/operations/production-compose.md`](docs/operations/production-compose.md).

CyberField is a lightweight sandbox control plane. It publishes immutable Sysbox scenarios, durably provisions independent sandbox instances through PostgreSQL and River, and initializes them through Ansible before they become ready.

The initializer generates encrypted, generation-scoped values, applies a
Scenario-owned Playbook through the public Sysbox guest-operation API, and
verifies command digests without exposing plaintext through jobs or APIs.

## Local startup

```bash
make up
make init-dirs

export CYBERFIELD_DATABASE_URL='postgres://cyberfield:cyberfield@localhost:5432/cyberfield?sslmode=disable'
export CYBERFIELD_SYSBOX_URL='http://127.0.0.1:8080'
export CYBERFIELD_SYSBOX_AGENT_ID='host-a'
export CYBERFIELD_SYSBOX_TOKEN='replace-with-sysbox-token'
export CYBERFIELD_ARTIFACT_DIRECTORY="$PWD/data/artifacts"
export CYBERFIELD_SECRET_DIRECTORY="$PWD/data/secrets"
export CYBERFIELD_ANSIBLE_TEMP_DIRECTORY="$PWD/data/ansible-runs"
export CYBERFIELD_SECRET_MASTER_KEY="$(make --no-print-directory generate-master-key)"

go run ./cmd/cyberfieldd all
```

`all` runs API and workers in one process. For split deployment, run `cyberfieldd api` and `cyberfieldd worker` against the same database. API mode persists job intents but does not execute them; worker mode dispatches and executes them.

Initialization workers use the deployment-owned `ansible-core 2.21.x` runtime
and Connection Plugin configured by `CYBERFIELD_ANSIBLE_PLAYBOOK`,
`CYBERFIELD_ANSIBLE_PLUGIN_DIRECTORY`, and
`CYBERFIELD_ANSIBLE_TEMP_DIRECTORY`. The plugin and temporary root must be
trusted local directories: they cannot be symlinks or group/world writable.
Each run executes from a private Bundle snapshot. Startup removes only
CyberField-prefixed temporary directories older than the configured maximum
run timeout plus a five-minute grace period; newer run directories are left
intact, and prefixed symlinks are unlinked without following their targets.
See `docs/operations/sandbox-initialization.md` for Bundle authoring, recovery,
master-key rotation, privileged E2E prerequisites, and current limitations.

## First scenario

```bash
REVISION_ID=$(go run ./cmd/cyberfield scenario publish ./scenarios/campus-easy)
go run ./cmd/cyberfield scenario prepare "$REVISION_ID" --instances 2
go run ./cmd/cyberfield sandbox list
go run ./cmd/cyberfield sandbox inspect "$REVISION_ID-001"
```

Use `--api http://host:9880` when the API is not local. Each prepared instance renders `${CYBERFIELD_INSTANCE_CIDR}` to `10.200.n.0/24` before Sysbox sees the HCL.

## Scope

Completed milestones cover Scenario Bundle publication, durable provisioning,
health gating, Ansible initialization, encrypted generated values, digest
verification, API queries, an API-only CLI, and the Sysbox guest-operation
boundary. Competition semantics, leases, ingress/egress policy, reset,
observations, agent runners, Kubernetes, and a web UI are not yet implemented.
