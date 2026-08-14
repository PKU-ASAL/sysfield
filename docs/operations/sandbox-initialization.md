# Sandbox Initialization Operations

CyberField does not expose a sandbox as `ready` when Sysbox merely reports a healthy topology. It first initializes the guests from the immutable Scenario Bundle, then verifies declared value digests. The lifecycle is:

```text
pending -> provisioning -> initializing -> verifying -> ready
                                      \-> quarantined
```

This phase is generic environment initialization. CyberField owns orchestration and generated-value lifecycle, Ansible owns guest mutation, and the deployment-owned Connection Plugin transports Ansible operations through the public Sysbox API.

## Prepare The Worker

Worker and `all` modes require private local directories for artifacts, encrypted secrets, and temporary Ansible runs. API-only mode does not open the secret store or execute Ansible.

```bash
make init-dirs
export CYBERFIELD_ARTIFACT_DIRECTORY="$PWD/data/artifacts"
export CYBERFIELD_SECRET_DIRECTORY="$PWD/data/secrets"
export CYBERFIELD_ANSIBLE_TEMP_DIRECTORY="$PWD/data/ansible-runs"
export CYBERFIELD_SECRET_MASTER_KEY="$(make --no-print-directory generate-master-key)"
```

Directories must be `0700`; stored Bundle archives, encrypted secret files, and generated runtime files are `0600`. Keep all three roots on trusted local storage. They must not be symlinks or group/world writable.

Install the deployment-owned `ansible-core 2.21.x` runtime and configure the executable and Connection Plugin directory:

```bash
export CYBERFIELD_ANSIBLE_PLAYBOOK=/opt/cyberfield/bin/ansible-playbook
export CYBERFIELD_ANSIBLE_PLUGIN_DIRECTORY=/opt/cyberfield/ansible/plugins/connection
export CYBERFIELD_SYSBOX_URL=http://127.0.0.1:8080
export CYBERFIELD_SYSBOX_TOKEN=replace-with-worker-token
```

The Sysbox token is supplied only by the Worker environment. A Scenario cannot provide a plugin path, token, provider handle, or arbitrary Ansible configuration.

## Author A Bundle

A Scenario Bundle is an immutable canonical `tar.gz` published by the CLI. Its digest identifies the complete input and is verified again whenever a Worker opens it. A minimal directory contains:

```text
scenario.yaml
topology.hcl
initialize/
  manifest.yaml
  playbook.yaml
```

`scenario.yaml` points to the topology source and initialization manifest. The manifest selects the Ansible adapter, Playbook, timeout, generated values, and command-digest verifications. Logical verification nodes must exist in the topology.

Playbooks receive generated plaintext only through the in-memory `cyberfield_values` mapping. Every task whose value tree references `cyberfield_values` must contain the literal YAML boolean:

```yaml
no_log: true
```

The publisher rejects missing, quoted, or false `no_log`. Playbooks must also be idempotent because retries and Worker restarts may execute them again. Do not print, register, cache, or copy generated values anywhere except their intended guest destination.

## Recovery Semantics

Provisioning persists a durable initialize intent after topology health succeeds. Initialization creates each `(sandbox_id, generation, definition_key)` value once, encrypts it in the local SecretStore, and reuses the same secret reference, plaintext, and digest across retries. River payloads and public APIs contain identifiers and metadata only.

Temporary Sysbox transport, database, SecretStore, or Ansible failures retry with backoff. Restarting `cyberfieldd worker` or `cyberfieldd all` resumes durable work. A digest mismatch is different: it means the observed guest value is wrong, so CyberField returns the sandbox to initialization and reapplies the same generation-scoped value within the bounded attempt budget. Bundle corruption, invalid provider coordinates, permanent Ansible failure, or exhausted attempts quarantine the sandbox.

Do not rerun `scenario prepare`, edit PostgreSQL, or replace secret files to recover one sandbox. There is no public reset, retry, manual quarantine, or unquarantine operation in this milestone.

## Key Rotation And Cleanup

`CYBERFIELD_SECRET_MASTER_KEY` is a padded base64 encoding of exactly 32 bytes. Back it up as deployment secret material. The current SecretStore does not support online re-encryption: replacing the key makes existing generated values unreadable. Rotate it only during a coordinated migration or after retiring every affected sandbox generation.

Ansible runs in a private per-execution directory and removes it on every normal or error exit. At startup, CyberField removes only its own stale run directories older than the maximum run timeout plus five minutes; it never follows stale symlinks. Monitor repeated `JobSnooze` or database errors during terminal job finalization because quarantine convergence waits for PostgreSQL to recover.

## Privileged E2E

The real path is opt-in:

```bash
export CYBERFIELD_INITIALIZATION_E2E=1
export CYBERFIELD_TEST_DATABASE_URL=postgres://...
export CYBERFIELD_INITIALIZATION_E2E_SYSBOX_URL=http://...
export CYBERFIELD_INITIALIZATION_E2E_SYSBOX_TOKEN=...
export CYBERFIELD_INITIALIZATION_E2E_AGENT_ID=...
export CYBERFIELD_INITIALIZATION_E2E_TOPOLOGY=...
export CYBERFIELD_INITIALIZATION_E2E_NODE=...
export CYBERFIELD_INITIALIZATION_E2E_TRUSTED_ROOT=/absolute/private/directory
make test-initialization-e2e
```

It also requires `ansible-playbook` 2.21.x, the Docker CLI and daemon, a live Sysbox API, a Docker-backed topology, and its online owning Agent. The test reports the exact missing prerequisite instead of simulating success. `CYBERFIELD_ANSIBLE_PLAYBOOK` may select a non-default executable. The trusted root must be absolute, private, and outside a group-writable source workspace.

## Current Product Boundary

Initialization is deliberately independent of competition semantics. CyberField currently has no Lease, Judge, Team, Match, scoring, dynamic-flag, competition, reset, or manual-unquarantine API. Those features can consume generated-value metadata later without entering the Bundle, Ansible adapter, Sysbox transport, or secret-storage boundaries.
