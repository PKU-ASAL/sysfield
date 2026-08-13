# Sysbox Guest Execution Capability

Date: 2026-08-13

## Result

The public boundary is now sufficient for the next CyberField initialization
milestone:

```text
Initializer -> Ansible Adapter -> Connection Plugin -> Sysbox HTTP API
```

CyberField can address a topology and logical node, execute argv without an
implicit shell, upload binary files with an exact mode, cancel work, and poll a
durable result. It does not import Sysbox packages or observe provider handles.

## Capability Matrix

| Provider | Exec | File install | Status |
| --- | --- | --- | --- |
| Docker | Native container exec | Atomic temporary file, mode, rename | Implemented and unit tested |
| Firecracker | vsock preferred, SSH fallback | Temporary file, mode, rename | Implemented and unit tested |
| libvirt | Capability gated | Capability gated | Not supported by this milestone |

Sysbox owns dispatch, Agent policy, provider handle reconstruction, transient
payloads and structured results. CyberField owns only the standalone probe and
wire-contract test. No Flag, team, Lease, judge or Ansible meaning was added to
Sysbox.

## Evidence

- CyberField contract tests cover queued/running/terminal schemas, base64
  result shape, raw binary file upload, digest and public-field redaction.
- Sysbox tests cover durable lifecycle, cancellation races, Agent execution,
  file validation and staging, provider dispatch, policy, retention and store
  round trips.
- The Docker E2E is explicitly gated by `SYSBOX_GUEST_E2E_API`,
  `SYSBOX_GUEST_E2E_TOKEN`, `SYSBOX_GUEST_E2E_TOPOLOGY`, and
  `SYSBOX_GUEST_E2E_NODE`.

Docker is available on the development host, but no live Sysbox API with an
owning Agent was available during this verification (`:9876/v1/agents` was
empty). The privileged E2E therefore skipped rather than modifying an unrelated
running topology.

## Next Milestone

Implement the provider-neutral CyberField `Initializer`, its Ansible Adapter,
and a minimal Sysbox Ansible Connection Plugin. Static per-generation Flag
creation, secret storage, injection, verification and assignment remain
CyberField responsibilities and are not implemented by this probe milestone.
