# Initialization Boundary And Guest Execution Design

Date: 2026-08-13

## 1. Purpose

CyberField needs a provider-neutral initialization stage after a sandbox topology exists and before the sandbox becomes ready for allocation. The first initializer will run Ansible through a custom connection plugin backed by the public Sysbox API.

This design covers two deliverables:

1. record the initialization, dynamic value, allocation, access, and egress boundaries in the CyberField architecture;
2. prove and, where necessary, complete the public Sysbox guest-execution contract required by an Ansible connection plugin.

It does not implement dynamic flags, Ansible playbook execution, leases, WireGuard, judging, or reset workflows.

## 2. Separation Of Concerns

The runtime path is:

```text
CyberField workflow
        |
        | initialization intent and secret references
        v
Initializer port
        |
        v
Ansible adapter
        |
        v
CyberField Sysbox connection plugin
        |
        | versioned public HTTP API
        v
Sysbox guest execution
        |
        +-- Docker exec/copy
        +-- Firecracker vsock or SSH
        `-- future provider transport
```

Responsibilities are strict:

- Sysbox provisions topology resources and performs generic guest command execution and file transfer. It does not know flags, teams, leases, matches, judging, or Ansible.
- CyberField coordinates initialization lifecycle, generates per-instance values, retains secret references, and associates allocations with initialized sandbox generations.
- The Ansible adapter translates an initialization request into an Ansible run.
- The connection plugin translates Ansible connection operations into the public Sysbox guest-execution API. It does not read Sysbox state files, import Sysbox Go packages, or use provider-private handles.
- Scenario content declares initialization intent separately from Sysbox topology content.

## 3. CyberField Architecture Amendments

### 3.1 Sandbox readiness

Provider health alone means that topology resources exist; it does not mean the challenge is usable. The target lifecycle is:

```text
Pending -> Provisioning -> Initializing -> Verifying -> Ready
                         \         |           |
                          +--------+-----------+-> Quarantined
```

These new states are architectural commitments for the later initialization milestone. They are not added to the running state machine during the guest-execution probe.

### 3.2 Initialization artifacts

A scenario revision may eventually include an initialization directory independent of `topology.hcl`:

```text
scenario/
|-- scenario.yaml
|-- topology.hcl
`-- initialize/
    |-- manifest.yaml
    |-- playbook.yaml
    `-- templates/
```

The initialization manifest declares generated values, target logical nodes, lifecycle, and verification intent. Ansible files declare how software and content are installed. Sysbox HCL contains neither flag plaintext nor competition assignment data.

### 3.3 Flag identity and assignment

Dynamic values are bound first to the sandbox generation into which they are installed, then to the allocation that receives that generation:

```text
FlagDefinition -> FlagInstance -> Sandbox Generation
                       ^                 |
                       |                 v
                 FlagAssignment <- Allocation -> Subject
```

- `FlagDefinition` belongs to an immutable scenario revision and describes a logical flag and its target.
- `FlagInstance` identifies one generated value installed into one sandbox generation. It stores a secret reference and digest, never plaintext.
- `Allocation` is the exclusive top-level owner of a sandbox. Its first implementation is `Lease`; a future implementation may be `Match`.
- `FlagAssignment` records which allocation and subject are judged against a flag instance.

Warm-pool sandboxes can therefore be initialized before a team is known. Assignment occurs atomically when an allocation acquires the sandbox; initialization does not rerun merely to attach a team.

### 3.4 User access

Competition users interact through a web platform. The user-visible path is:

```text
Web platform -> CyberField API -> one-time WireGuard profile download
```

CyberField may retain an administrator and automation CLI, but the CLI is not the primary participant interface. In the convenience profile flow CyberField generates the client key pair, returns the private key only in the short-lived one-time profile, and retains only the public key after delivery or expiry.

### 3.5 Egress

The first usable egress model is default deny with two explicit allow mechanisms:

- static CIDR, protocol, and port rules;
- practical domain allowlists implemented by controlled DNS and TTL-bound dynamic address sets.

Direct external DNS is blocked. Platform, sibling-sandbox, management, link-local, and cloud metadata ranges remain forbidden regardless of DNS answers. Domain allowlisting is an operational convenience for package repositories and external services, not a strict layer-7 hostname security guarantee. A proxy-based adapter remains a future option for stricter controls and HTTP-level audit.

## 4. Public Guest Execution Contract

### 4.1 Stable identity

Every operation addresses a guest only by:

```text
topology name + logical node name
```

CyberField obtains the topology name from the opaque provider operation it already owns. It never sends or persists container IDs, VM UUIDs, vsock CIDs, network namespace names, or provider state.

### 4.2 Required operations

The Ansible connection plugin needs two non-interactive operations initially:

1. execute an argv-based command;
2. write a bounded byte stream to an absolute guest path with an explicit file mode.

The public API must return structured results rather than requiring terminal-screen parsing.

Proposed endpoints:

```text
POST /v1/topologies/{topology}/nodes/{node}/executions
GET  /v1/executions/{execution_id}
POST /v1/executions/{execution_id}/cancel
PUT  /v1/topologies/{topology}/nodes/{node}/files
```

Execute request:

```json
{
  "argv": ["/bin/sh", "-c", "id"],
  "environment": {"LANG": "C"},
  "working_directory": "/tmp",
  "timeout_seconds": 30
}
```

Creation returns `202 Accepted` and an execution ID. The connection plugin polls
the execution resource and presents the final result synchronously to Ansible.
The durable resource distinguishes queued, running, succeeded, failed,
cancelled, timed-out, and ambiguous outcomes across API or Agent restarts.

Completed execution response:

```json
{
  "exit_code": 0,
  "stdout": "dWlkPTAocm9vdCkK",
  "stderr": "",
  "encoding": "base64"
}
```

File-write metadata is carried in query parameters or bounded request headers:

```text
PUT /v1/topologies/lab/nodes/web/files?path=/tmp/module.py&mode=0700
Content-Type: application/octet-stream
```

The request body is the file content. The maximum body size is configurable and defaults to 16 MiB. The server rejects relative paths, NUL bytes, invalid modes, and oversized bodies before dispatch.

The probe does not require `fetch_file`, directory synchronization, background execution, shell interpolation, privilege escalation, or interactive TTY support. Ansible can bootstrap its initial module by writing a file and executing it. Additional operations require a demonstrated playbook need.

### 4.3 Execution semantics

- `argv` is required and executed without implicit shell interpretation.
- Environment names are validated; secret values must not be logged or included in audit payloads.
- `timeout_seconds` is bounded by Sysbox configuration. After creation returns `202 Accepted`, client disconnect does not cancel the durable execution; cancellation requires the explicit cancel endpoint or the configured timeout.
- A non-zero guest exit code completes the execution resource with a structured non-zero `exit_code`; transport, lookup, authorization, timeout, cancellation, and provider failures have distinct terminal result classes.
- Stdout and stderr are separately bounded and base64 encoded so arbitrary bytes round-trip safely.
- File writes are atomic from the guest's perspective where supported: write a temporary file, apply mode, then rename to the destination.
- Requests are non-idempotent by default. CyberField and Ansible are responsible for idempotent commands and content. Retrying after an ambiguous transport failure is not silently claimed to be exactly once.

### 4.4 Dispatch and capability

The Sysbox control plane selects the agent that owns the topology rather than any agent that merely satisfies the node provider capability. The selected agent resolves the logical node from its local topology state and dispatches through the registered generic guest-execution and file-copy capabilities.

If the owning agent is offline, the node is unhealthy, or the provider lacks the required capability, Sysbox rejects the operation explicitly. It must not fall back to reading another agent's state or to network SSH from the API server.

### 4.5 Security and audit

- The endpoints use the existing Sysbox bearer authentication and an explicit guest-execution RBAC policy distinct from interactive console access.
- Request bodies, environment values, stdout, stderr, and transferred file content are never persisted in ordinary audit events or logs. Payloads and bounded results needed for durable Agent dispatch are stored only in access-restricted encrypted transient storage, have a configurable retention period that defaults to 15 minutes after terminal completion, and are then deleted. Database records retain status, sizes, digests, and result classification but not plaintext payloads.
- Audit records include requester, topology, logical node, operation kind, start/end time, result class, exit code, byte counts, and a request/content digest where useful.
- Returned provider errors are sanitized. They must not expose private handles, credentials, host paths, or secret content.
- File destinations are guest paths. Sysbox providers must prevent traversal into host paths or provider control sockets.

## 5. Phase 1 Probe

The first implementation is a contract probe, not the Ansible plugin itself. It has two parts.

### 5.1 Sysbox contract completion

Audit the current public API and add only the missing generic endpoints and agent command path. Reuse the existing substrate `GuestExec` and copy/write capabilities. Do not add CyberField-specific fields or dependencies to Sysbox.

The initial provider acceptance target is Docker. Firecracker receives contract tests against its existing vsock/SSH implementation where practical, but a privileged Firecracker end-to-end environment is not a gate for this phase. Libvirt remains capability-gated.

### 5.2 CyberField probe client

Add an isolated diagnostic under `tools/guestexec-probe` that can execute and put a file by topology and logical node. It calls only the public Sysbox HTTP API and is not imported by product code or exposed as a participant-facing CyberField API. This prevents an experimental contract from becoming a production port prematurely.

This preserves the boundary:

```text
SandboxProvider: existing topology lifecycle port
tools/guestexec-probe: phase 1 protocol verification only
GuestExecutor: future node-management port after contract acceptance
Initializer: future content-initialization workflow
```

These ports remain distinct because Kubernetes or another provider may implement lifecycle, management execution, and initialization with different capabilities.

## 6. Failure Handling

- Invalid topology or node identity: terminal client error.
- Missing provider capability: terminal capability error.
- Offline owner agent or temporarily unavailable guest: retryable availability error.
- Guest non-zero exit: structured command result, interpreted by Ansible rather than transport retry logic.
- Timeout or cancellation: explicit terminal operation result; callers decide whether the command is safe to retry.
- Ambiguous connection loss after dispatch: reported as ambiguous. Neither Sysbox nor CyberField automatically repeats a potentially mutating command.

The later initializer workflow will decide retries at the playbook/task level and quarantine a sandbox after its bounded initialization attempts are exhausted.

## 7. Verification

Phase 1 is complete when tests demonstrate:

- logical topology/node addressing does not expose provider-private identity;
- argv, environment, working directory, timeout, stdout, stderr, and exit code round-trip through the public API;
- a binary file is written with the requested content and mode;
- invalid paths, oversized bodies, missing capabilities, offline ownership, authorization failures, timeout, and cancellation are classified correctly;
- logs and API error responses do not contain command environment values or file content;
- the standalone CyberField probe interoperates with a Sysbox contract test server;
- a privileged Docker end-to-end test writes a small module, executes it, and reads its expected output through the API.

Normal unit and contract tests must run without root. Privileged provider tests are separately gated and documented.

## 8. Explicit Non-Goals

This phase does not:

- add flags or Ansible semantics to Sysbox;
- implement the Ansible connection plugin;
- store or generate flag plaintext;
- add CyberField initialization states to production workflows;
- implement judging or team assignment;
- implement SSH management networks;
- expose arbitrary node execution to competition participants;
- guarantee exactly-once guest command execution;
- implement WireGuard, controlled DNS, or egress enforcement.

## 9. Follow-On Milestones

After the probe validates the contract, implementation proceeds in this order:

1. Initialization and static per-generation dynamic flags, including `Initializer`, the Ansible adapter, connection plugin, secret store, verification, and flag assignment records.
2. Lease and Ingress, including authentication, allocation, WireGuard profiles, ingress policy, controlled-DNS egress, revocation, and `ResetRequired` handoff.
3. Observation and Manifest, including LLM gateway, endpoint sensor, network, judge, and writeup references.
4. Reset, Reconciliation, and Pool, including new-generation flag initialization before a reset sandbox returns to `Ready`.
