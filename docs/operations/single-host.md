# Single-Host Runtime

This runtime starts the current CyberField repository, its sibling Sysbox
repository, and PostgreSQL on one host. It is intended for development and the
retained two-Sandbox milestone, not as a production deployment mechanism.

## Prerequisites

- Go and Docker with Compose v2;
- `curl`, `openssl`, and `ss`;
- the Sysbox repository at `../sysbox`;
- a working Docker daemon;
- `ansible-playbook` 2.21.x before running initialization workloads.

Check without changing service state:

```bash
make single-host-check
```

## Start And Inspect

```bash
make single-host-up
make single-host-status
```

The launcher builds private runtime binaries when necessary, starts the owned
Compose PostgreSQL service, creates an isolated `sysbox` database, starts a
Sysbox API and Docker-capable Agent, then starts `cyberfieldd all`. Readiness is
verified through PostgreSQL, Sysbox HTTP plus online Agent inventory, and
CyberField `/v1/health`; an open TCP port alone is not considered ready.

Runtime state is private and lives under:

```text
data/artifacts
data/secrets
data/ansible-runs
data/runtime/cyberfield.env
data/runtime/cyberfieldd.pid
data/runtime/sysbox-api.pid
data/runtime/sysbox-agent.pid
data/runtime/logs
```

`cyberfield.env` is mode `0600` and contains generated local credentials. Do
not publish it or paste it into diagnostics. Source it only in a trusted shell
when an API URL or test variable is needed:

```bash
. data/runtime/cyberfield.env
```

If `5432`, `9876`, or `9880` is occupied, the launcher selects the next free
port in its bounded range. It never kills the existing listener. The actual URLs are
printed at startup and recorded in `cyberfield.env`. Override initial ports
with `CYBERFIELD_SINGLE_HOST_POSTGRES_PORT`, `CYBERFIELD_SINGLE_HOST_SYSBOX_PORT`, and
`CYBERFIELD_SINGLE_HOST_CYBERFIELD_PORT`.

## Ownership And Stop Safety

```bash
make single-host-stop
```

Each PID record contains both the PID and an expected command-line marker.
Stopping a process requires its current `/proc/<pid>/cmdline` to match that
record. A reused PID or edited record is reported as an identity mismatch and
is not signalled. PostgreSQL is stopped only through the exact Compose project
`cyberfield-single-host` (or the explicitly configured project), after checking
its Compose project labels. The database volume, Sandboxes, artifacts, secrets,
and logs are retained.

The scripts reject a symbolic-link runtime root. Set an alternate absolute root
only when isolation is needed:

```bash
CYBERFIELD_SINGLE_HOST_RUNTIME=/absolute/private/path make single-host-up
```

The scripts do not delete, recreate, or stop containers and processes whose
ownership cannot be established. A port conflict, identity mismatch, or foreign
Compose label is a blocking error that requires operator inspection.

## Required Initialization Gates

After the runtime is ready, export the live test variables documented by the
PostgreSQL/River integration test and privileged Sysbox/Ansible E2E test, then
run:

```bash
make single-host-verify
```

This command runs only the two required initialization tests with `-count=1`.
It fails when either test is skipped, fails, exits without an exact test PASS
event, or cannot run. Machine-readable `go test -json` logs are retained at:

```text
data/runtime/logs/postgres-river.json
data/runtime/logs/sysbox-ansible.json
```

The verifier does not turn missing infrastructure into a passing result. Start
or repair the prerequisite service and rerun the same gate.
