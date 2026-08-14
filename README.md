# CyberField

CyberField is a lightweight sandbox control plane. This first milestone publishes an immutable Sysbox scenario and durably provisions independent sandbox instances through PostgreSQL and River.

The Sysbox guest-operation boundary is also proven: a standalone diagnostic
client can execute commands and install files by topology and logical node over
the public Sysbox API. This is infrastructure for the upcoming initializer; it
does not yet make dynamic Flag injection a CyberField product feature. See
`docs/investigations/sysbox-guest-execution.md`.

## Local startup

```bash
make up

export CYBERFIELD_DATABASE_URL='postgres://cyberfield:cyberfield@localhost:5432/cyberfield?sslmode=disable'
export CYBERFIELD_SYSBOX_URL='http://127.0.0.1:8080'
export CYBERFIELD_SYSBOX_AGENT_ID='host-a'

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

## First scenario

```bash
REVISION_ID=$(go run ./cmd/cyberfield scenario publish ./scenarios/campus-easy)
go run ./cmd/cyberfield scenario prepare "$REVISION_ID" --instances 2
go run ./cmd/cyberfield sandbox list
go run ./cmd/cyberfield sandbox inspect "$REVISION_ID-001"
```

Use `--api http://host:9880` when the API is not local. Each prepared instance renders `${CYBERFIELD_INSTANCE_CIDR}` to `10.200.n.0/24` before Sysbox sees the HCL.

## Scope

Completed milestones cover scenario publication, durable provisioning, health
gating, API queries, an API-only CLI, and the standalone Sysbox guest-execution
probe. Initialization/Ansible, dynamic Flags, leases, ingress/egress policy,
reset, observations, competitions, agent runners, Kubernetes, and a web UI are
not yet implemented.
