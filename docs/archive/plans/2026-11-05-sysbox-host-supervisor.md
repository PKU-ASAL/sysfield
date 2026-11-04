# Sysbox 4650962 deployment adaptation

Scope: use the selected image for API, unprivileged agent and independent host supervisor. Keep one API/controller, durable journal and existing observation boundaries.

- Add capability regressions for sysbox-runtime-v1 and reject each missing required capability. Retain legacy protocol compatibility and unknown-state handling.
- Replace privileged agent with UID/GID 32000, read-only root, dropped capabilities and no-new-privileges; remove provider sockets, canonical state and administrator credentials from it.
- Introduce access-profile host supervisor with private root-owned configuration, signing key, canonical database/state, host network and provider mounts. API and supervisor share immutable workspace/cache and canonical PostgreSQL; agent only mounts its identity/session, public config and host socket.
- Add explicit new-instance setup/enrollment CLI. Generate authority with the selected Sysbox binary, separate private keys, install public worker config, never overwrite existing keys/identity. Existing installations require explicit migration, not automatic identity replacement.
- Validate Compose boundaries, focused Go tests, Python tests, consumer contracts and startup against the selected local image. Only validate the identified local instance; no scenario or destructive infrastructure E2E on this shared host.
