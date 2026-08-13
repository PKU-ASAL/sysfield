# Sandbox Initialization Design

Date: 2026-08-14

## 1. Purpose

CyberField must turn a provisioned topology into a usable, reproducible sandbox without making Sysbox, CyberField core, or Scenario definitions understand competition-specific Flag semantics.

This milestone adds a provider-neutral initialization stage. CyberField generates and protects dynamic values, invokes Ansible, and verifies declared outcomes. Ansible owns all mutation inside guest nodes. Sysbox remains a generic topology and guest-operation backend.

The governing rule is:

```text
CyberField owns value lifecycle and orchestration.
Ansible owns all guest mutation.
Sysbox owns generic guest transport.
```

## 2. Scope

This milestone delivers:

- immutable Scenario Bundles containing topology and initialization artifacts;
- a local content-addressed Artifact Store;
- a generic `GeneratedValue` model with `canary`, `credential`, and `opaque` purposes;
- an encrypted local Secret Store;
- a provider-neutral initialization workflow;
- a host-process Ansible Executor behind a replaceable interface;
- a CyberField-owned Ansible Connection Plugin backed by the public Sysbox API;
- command-digest verification;
- durable recovery from initialization failures and Worker restarts;
- one Docker-based initialization E2E where the environment permits it.

This milestone does not deliver:

- Flag-, Team-, Challenge-, Score-, or Leaderboard-specific core objects;
- Competition or Judge APIs;
- Lease or Allocation bindings;
- WireGuard ingress or egress policy;
- containerized Ansible execution;
- Vault, KMS, S3, or shared multi-host storage;
- periodically rotating values;
- file-, database-, or environment-specific injection logic in CyberField;
- Windows initialization;
- a general security sandbox for untrusted Playbooks.

## 3. Repository Organization

CyberField uses an application-plus-packages monorepo without splitting the existing Go control plane into multiple modules.

```text
cmd/                              # existing Go process entry points
internal/
|-- core/                         # domain objects and ports
|-- workflow/                     # durable orchestration
|-- api/                          # CyberField HTTP API
|-- adapter/
|   |-- sysbox/                   # lifecycle and guest-operation adapters
|   `-- ansible/                  # Ansible process execution boundary
`-- infra/
    |-- artifact/                 # local immutable bundle store
    `-- secret/                   # local encrypted secret store

packages/
|-- ansible-connection/           # Python plugin loaded by Ansible
`-- scenario-schema/              # manifest schema and validation assets

extensions/
`-- competition/                  # future competition-specific integration

scenarios/                        # authored Scenario examples
```

Code used only by `cyberfieldd` stays under `internal`. Code installed or consumed independently belongs under `packages`. Scenario-specific products belong under `extensions`. The repository keeps one root `go.mod`; the Python plugin may have its own `pyproject.toml` for testing and packaging.

Existing `cmd/` paths do not move during this milestone.

## 4. Separation Of Concerns

```text
Scenario Bundle
        |
        v
Initialization Workflow
  |       |         |
  |       |         +--> GeneratedValue Service --> Secret Store
  |       +------------> Artifact Store
  `--------------------> Initializer
                              |
                              v
                       Ansible Executor
                              |
                              v
                       Connection Plugin
                              |
                              v
                    Sysbox Guest Operation API
                              |
                              v
                         Sandbox nodes
```

The boundaries are:

- `SandboxProvider` owns topology provision, observation, health, reset, and destroy operations. Initialization is not added to this interface.
- `ArtifactStore` stores and opens immutable Scenario Bundles by digest.
- `SecretStore` stores encrypted values by opaque reference.
- `GeneratedValueService` creates or reuses values and stores their digest and secret reference.
- `Initializer` initializes one Sandbox Generation from one Scenario Revision.
- `AnsibleExecutor` runs Ansible and returns a sanitized result. The first implementation invokes the system `ansible-playbook` binary.
- `GuestExecutor` provides generic command and file operations through Sysbox. It is independent of `SandboxProvider`.
- `ValueVerifier` compares declared evidence with a stored value digest.
- the Ansible Connection Plugin translates Ansible command and file operations to the public Sysbox API. It never reads Sysbox state or provider-private handles.

Sysbox does not receive GeneratedValue, Canary, competition, team, or judging concepts. CyberField does not import Sysbox Go packages.

## 5. Scenario Bundle

### 5.1 Layout

A complete Scenario is authored as:

```text
scenario/
|-- scenario.yaml
|-- topology.hcl
`-- initialize/
    |-- manifest.yaml
    |-- playbook.yaml
    |-- roles/
    `-- templates/
```

`topology.hcl` declares resources. `manifest.yaml` declares initialization inputs and verification. `playbook.yaml`, roles, and templates own guest configuration.

Example manifest:

```yaml
version: 1
adapter: ansible
playbook: initialize/playbook.yaml
timeout: 15m

generated_values:
  - key: web_proof
    purpose: canary
    expose_as: web_proof
    generator:
      type: random_token
      bytes: 24
      format: "flag{%s}"
    verification:
      type: command_digest
      node: web
      argv:
        - /bin/sh
        - -c
        - sha256sum /opt/challenge/flag.txt | cut -d ' ' -f 1
```

The corresponding Playbook owns injection:

```yaml
- hosts: web
  tasks:
    - name: Install proof value
      ansible.builtin.copy:
        content: "{{ cyberfield_values.web_proof }}"
        dest: /opt/challenge/flag.txt
        mode: "0400"
      no_log: true
```

CyberField has no built-in file, database, or environment injection types.

### 5.2 Publication

Publishing a Scenario creates a deterministic archive of the entire directory. The publisher:

- sorts paths lexicographically;
- fixes archive ownership and timestamps;
- normalizes regular file modes to an allowed executable or non-executable mode;
- rejects absolute paths, `..`, symlinks, hard links, sockets, devices, FIFOs, and unsupported file types;
- limits file count, individual file size, and total uncompressed size;
- computes the SHA-256 of the canonical archive;
- stores the archive under its digest through `ArtifactStore`;
- records bundle digest, reference, size, and manifest version in the immutable Scenario Revision.

Identical content produces the same digest. Any topology, Playbook, role, template, or manifest change produces a new Revision.

### 5.3 Consumption

A Worker opens the bundle by reference, verifies its digest, and extracts it into a new `0700` working directory with the same path and size checks used at publication. Scenario files are exposed read-only to the Ansible process. Generated vars and runtime configuration live in a separate `0700` directory.

The first `ArtifactStore` implementation is a local content-addressed directory. Its interface permits a later object-store implementation without changing the Revision or workflow model.

## 6. Generated Values

### 6.1 Generic model

The core uses no Flag-specific model.

```text
GeneratedValueDefinition
- key
- purpose: canary | credential | opaque
- generator
- expose_as
- optional verification

GeneratedValueInstance
- sandbox_id
- generation
- definition_key
- purpose
- secret_ref
- digest_sha256
- state
- created_at
- retired_at
```

The tuple `(sandbox_id, generation, definition_key)` is unique.

- `canary` represents a high-entropy proof value and requires verification.
- `credential` represents a secret used by services and cannot use public candidate verification by default.
- `opaque` is reserved for an initialization value whose higher-level purpose is not interpreted by core.

Competition may display a canary as a Flag. Rollout evaluation may search for it as a proof or contamination marker. Neither interpretation changes the core model.

### 6.2 Generation and retry

On the first initialization attempt for a Sandbox Generation:

1. generate the value with a cryptographically secure random source;
2. compute its SHA-256 digest;
3. encrypt and store the plaintext through `SecretStore`;
4. transactionally persist `GeneratedValueInstance` with the returned secret reference;
5. delete the newly stored secret if persistence fails.

Later attempts for the same generation reuse the existing instance and secret. They never generate a replacement silently. A new Sandbox Generation creates new values. Retiring a generation deletes its encrypted secrets while retaining non-secret digest and audit metadata.

### 6.3 Verification

The first version uses one SHA-256 verification primitive for high-entropy canaries.

Environment verification:

```text
Sysbox executes the declared command in the target logical node
→ command returns only a SHA-256 value
→ CyberField parses exactly one lowercase or uppercase 64-hex digest
→ constant-time comparison with GeneratedValueInstance.digest_sha256
```

Future candidate verification uses the same `ValueVerifier`: an authorized extension computes SHA-256 over the submitted candidate and compares it in constant time. That extension is not implemented in this milestone.

Verification commands must not print plaintext. A malformed response, additional non-whitespace output, non-zero exit, timeout, or mismatch fails verification.

SHA-256 is appropriate here because `canary` values have at least 24 random bytes before formatting. Low-entropy credentials are not exposed to candidate verification. A keyed verifier may be added behind the same interface if the threat model changes.

## 7. Secret Store

### 7.1 Interface and storage

The first implementation is a local encrypted Secret Store:

```text
CYBERFIELD_SECRET_MASTER_KEY
        |
        v
AES-256-GCM
        |
        v
/var/lib/cyberfield/secrets/<secret-id>
```

The master key is supplied as standard padded base64 in `CYBERFIELD_SECRET_MASTER_KEY` and must decode to exactly 32 bytes. It is never written to the database, an application config file, events, or logs. Missing or malformed key material prevents a Worker configured for initialization from starting.

Each secret uses a fresh random nonce. AEAD additional authenticated data binds:

```text
secret_id + sandbox_id + generation + definition_key
```

Moving a ciphertext to another value identity therefore fails authentication. Secret directories use `0700`; files use `0600`; writes use temporary-file, fsync, and atomic rename semantics.

The database stores only `secret_ref`, SHA-256 digest, lifecycle state, and metadata.

### 7.2 Plaintext lifetime

Plaintext exists only:

- in Worker memory during generation, Ansible variable preparation, retry, or explicit recovery;
- in an execution-specific `0600` Ansible vars file while the child process is running.

The vars file and work directory are removed on success, failure, timeout, or cancellation. Worker startup performs stale temporary-directory cleanup. River job payloads carry only Sandbox and Generation identities.

## 8. Ansible Integration

### 8.1 Executor

Core depends on:

```go
type AnsibleExecutor interface {
    Run(context.Context, AnsibleRunRequest) (AnsibleRunResult, error)
}
```

The first adapter runs the system `ansible-playbook` binary. It verifies the executable and supported version at Worker startup. A future container executor can implement the same interface.

Each run receives:

- a safely extracted read-only Scenario Bundle;
- a generated inventory;
- a generated `ansible.cfg` that does not load the user's global configuration;
- a `0600` vars file containing `cyberfield_values`;
- the platform-owned Connection Plugin path;
- a bounded timeout and output budget.

The adapter retains exit status, duration, and sanitized diagnostic text. It never retains the vars file, environment secrets, or unredacted task output.

### 8.2 Connection Plugin

The plugin lives in `packages/ansible-connection` and is maintained by CyberField. A Scenario cannot replace it.

Inventory identifies nodes by public coordinates only:

```yaml
all:
  hosts:
    web:
      ansible_connection: cyberfield_sysbox
      cyberfield_sysbox_url: http://sysbox:9876
      cyberfield_topology: campus-001
      cyberfield_node: web
```

The Sysbox token is supplied through the Ansible process environment or a restricted runtime reference, never the Bundle. The plugin supports the Ansible operations needed by the first Playbook:

- execute a non-interactive command and poll its durable result;
- cancel an execution when Ansible cancels or times out;
- upload a binary file with exact mode;
- map stdout, stderr, exit code, transport failures, and timeouts to Ansible connection results.

The plugin does not support interactive consoles, fetch, arbitrary provider handles, or direct network SSH.

### 8.3 Authoring safeguards

Publishing validates the manifest schema, referenced paths, logical value keys, generator constraints, and verification declarations. A `canary` without verification is rejected.

The publisher also performs a conservative static scan: tasks that reference `cyberfield_values` must declare `no_log: true`. This is a misuse guard, not a proof that arbitrary Playbooks cannot leak secrets. Scenario authors remain trusted platform content authors in the first version.

## 9. Lifecycle And Workflow

The target Sandbox lifecycle becomes:

```text
Pending -> Provisioning -> Initializing -> Verifying -> Ready
      |          |              |             |
      +----------+--------------+-------------+-> Quarantined
```

Reset later enters a new generation and resumes at initialization:

```text
Resetting -> Initializing -> Verifying -> Ready
```

Provisioning behavior:

1. create and observe the Sysbox topology;
2. require healthy provider resources;
3. persist `Initializing` and enqueue initialization intent;
4. open and verify the immutable Bundle;
5. create or load all GeneratedValue instances for this generation;
6. run Ansible with the same values on every retry;
7. persist `Verifying` and enqueue verification intent;
8. run all required verification commands;
9. mark values verified and Sandbox `Ready` in one durable transition.

An `Initialization` record stores Sandbox ID, Generation, Revision ID, Bundle digest, attempt, state, timestamps, and sanitized last-error classification. It does not store secret values or Ansible variables.

## 10. Failure And Recovery Semantics

- Missing, corrupt, unsafe, or digest-mismatched Bundle is permanent for that Revision and quarantines the Sandbox.
- Secret Store unavailability is retryable. CyberField does not generate a replacement value.
- A generated secret whose database record fails is deleted before retry.
- Worker failure after persistence reuses the existing `GeneratedValueInstance`.
- Ansible non-zero exit, timeout, or transport unavailability is retryable within a bounded attempt budget.
- Verification failure retries initialization with the same values because the Playbook may have partially applied or later overwritten content.
- Exhausted initialization attempts quarantine the Sandbox with a sanitized reason.
- Worker restart resumes `Initializing` or `Verifying`; it never advances directly to `Ready`.
- A Sandbox is allocatable only in `Ready`.
- Initialization and verification jobs are idempotent by Sandbox Generation and use optimistic concurrency to reject stale work.
- Temporary directories are deleted during deferred cleanup and by startup reconciliation.

Playbooks must be idempotent. CyberField does not attempt to infer or roll back arbitrary guest mutations.

## 11. API Changes

Scenario publication changes from uploading only topology content to uploading an immutable Bundle. Public revision responses expose digest, size, manifest version, and validation status, but never extracted secret material.

Sandbox inspection adds Initialization projection fields:

```text
initialization_state
initialization_attempt
generation
bundle_digest
last_error_class
```

No API exposes GeneratedValue plaintext. Administrative inspection may expose keys, purpose, digest, state, and secret-reference health. Candidate verification and competition APIs remain outside this milestone.

Existing API-only CLI behavior remains administrative. Scenario publish accepts a directory and sends or stores the canonical Bundle rather than topology content alone.

## 12. Testing And Acceptance

### 12.1 Unit and contract tests

- canonical Bundle creation gives identical digest for identical content;
- unsafe paths, links, special files, file-count, size, and decompression limits are enforced;
- manifest schema and `no_log` guards reject unsafe definitions;
- GeneratedValue creation, uniqueness, retry reuse, digest, retirement, and compensation are correct;
- Secret Store encryption, nonce uniqueness, AAD identity binding, atomic persistence, wrong-key behavior, and deletion are correct;
- Ansible inventory, config, vars permissions, process timeout, cancellation, output bounds, redaction, and cleanup are correct;
- Connection Plugin command, upload, cancel, binary content, non-zero exit, and timeout mappings match the Sysbox contract;
- ValueVerifier accepts one matching digest and rejects malformed, extra, mismatched, timed-out, and non-zero responses;
- workflow tests cover every state transition, stale job, retry, Worker restart, and exhausted-attempt quarantine.

### 12.2 Integration and E2E

The integration test uses PostgreSQL and River to prove:

```text
publish Bundle
-> provision Sandbox
-> generate one canary
-> fail one initialization attempt
-> retry with the same secret reference and digest
-> verify
-> Ready
```

The privileged E2E uses a Docker Sandbox and a live Sysbox Agent:

```text
Ansible copy task
-> CyberField Connection Plugin
-> Sysbox file and execution APIs
-> canary installed in logical node
-> node returns SHA-256 only
-> Sandbox Ready
```

The test also scans database rows, events, job payloads, retained logs, and API responses for the known canary plaintext. Any occurrence fails the test.

If the host lacks `ansible-playbook`, Docker, or an online owning Sysbox Agent, the privileged E2E skips with the exact unmet prerequisite. Unit, contract, and integration tests remain mandatory.

## 13. Operational Constraints

The first deployment is one host. It requires:

- an explicitly supported `ansible-core` version;
- Python required by the Connection Plugin;
- a configured local Artifact Store directory;
- a configured local Secret Store directory;
- `CYBERFIELD_SECRET_MASTER_KEY`;
- reachable CyberField PostgreSQL and Sysbox API;
- an online Sysbox Agent with guest execution and file capabilities.

Local Artifact and Secret stores deliberately make the first implementation single-host. Their interfaces are the migration boundary for shared object storage and external secret management in a later multi-host deployment.

## 14. Follow-On Work

After this milestone:

1. Lease and Ingress allocate only initialized `Ready` Sandbox Generations.
2. Allocation binding associates GeneratedValues with a Lease or future Match without adding competition semantics to core.
3. A Competition extension may label `purpose: canary` values as Flags and call generic candidate verification.
4. Rollout evaluation may use the same values as task proofs, contamination markers, or observation correlation tokens.
5. Reset creates a new Generation, retires old secrets, reruns initialization, and verifies before returning the Sandbox to the warm pool.
