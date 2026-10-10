# Firecracker VM overlay (opt-in)

This directory is the only supported way to enable Firecracker for the first L0
milestone. The base `deploy/compose.yaml` remains Docker-only unless this
overlay is explicitly selected.

The optional L1 guest artifact builder and its manifest live in
[`images/l1-firecracker-web`](images/l1-firecracker-web/README.md). The runtime
still reads the built ext4 image from `SYSBOX_VM_ARTIFACT_DIR`; moving the builder
does not move deployed VM artifacts.

## Prerequisites

- Linux host with `sudo test -r -w /dev/kvm`.
- A Firecracker binary whose version and SHA-256 were recorded by the operator.
- `ubuntu-24.04.ext4` in `SYSBOX_VM_ARTIFACT_DIR`, verified against a recorded
  SHA-256 before use.
- Sufficient disk space for one independent writable rootfs per assignment.
- A Sysbox image built from the single audited source version. Explicitly set
  `SYSBOX_IMAGE` shared by API and agent; do not silently use an
  unrelated `latest` image. Record its immutable image ID and executable hashes.
- The Docker CLI inside both API and agent must be compatible with the host
  daemon. Verify `docker version` using the mounted socket. An old runtime CLI
  can fail Docker preflight even when Firecracker works under `preflight: warn`;
  do not disable the Docker checks to work around this.

## Start

Copy `env.vm.example` to `deploy/vm/.env.vm`, verify all paths, then run:

```sh
docker compose \
  --env-file deploy/vm/.env.vm \
  -f deploy/compose.yaml -f deploy/vm/compose.vm.yml config
docker compose \
  --env-file deploy/vm/.env.vm \
  -f deploy/compose.yaml -f deploy/vm/compose.vm.yml up -d
```

The first command is a non-mutating configuration review. The overlay grants
`sysbox-api` the privileges required by Firecracker; do not apply it to the
normal Docker-only deployment.

The execution agent also mounts KVM, the binary, artifacts and the opt-in
configuration. Its existing host network/PID settings are required for TAP
creation and cleanup. The API uses the host PID namespace for inventory checks.
Use a fresh agent identity directory when enabling this overlay: an existing
Docker-only identity is not automatically re-registered with new capabilities.
Relative paths are resolved from `deploy/sysbox/`, the first Compose file;
do not override the project directory to the repository root.

The current provider has an observed live-revision update issue: a network can
be recreated without reattaching an existing VM. Do not apply a different
revision to a live VM topology. CyberField reset creates a new generation with
a new writable rootfs; its existing forensics contract retains old generations
until campaign archive. Archive must release every generation. Always test the HTTP endpoint from the host or WireGuard as well
as checking Sysbox readiness; the guest vsock probe alone cannot prove routing.

## CyberField administrator resource view

Add `-f deploy/vm/compose.cyberfield.vm.yml` after the CyberField base Compose
file when starting `cyberfieldd`, or explicitly set `CYBERFIELD_VM_ENABLED=true`
for a native process. The default is disabled. This enables the administrator
endpoint `GET /v1/assignments/{assignment_id}/resources` and its node resource
table in the environment detail page. Disabling it does not affect the normal
Docker lifecycle or the existing assignment detail response.

The endpoint returns `assignment_id`, `topology_name`, and a `nodes` array with
`resource`, `name`, `provider`, `external_id`, `status`, `health`, and `addresses`.
It derives the topology from the stored assignment and generation, never from
a client-provided topology name. It requires an administrator session; it does
not expose raw runtime observations, PID, kernel/rootfs paths or provider errors.
An unavailable inventory returns 502 rather than pretending cleanup succeeded.
A deleted topology returns an empty node array. With the feature off the route
is absent (404 for an authenticated administrator).

This view does not gate scenario publication itself. Execution remains governed
by the Sysbox provider configuration; keeping Firecracker disabled in default
Sysbox deployments remains mandatory.

## Rollback and cleanup

Stop using the overlay, destroy every VM topology through Sysbox, then verify
that Firecracker processes, TAP interfaces, loop devices, VM work directories,
and Sysbox resource inventory are empty. Removing the overlay leaves the normal
Docker-only compose path unchanged.
