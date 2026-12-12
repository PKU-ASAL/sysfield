> 新版签名宿主部署：provider 挂载仅授予 `sysbox-host`。先完成基础部署的
> `./sysfield sysbox prepare/enroll`，再由运维审查私有 host 配置、VM provider 路径、
> jailer/guest 签名 helper 和注册能力。默认初始化仅启用 Docker，本文历史 VM
> 启动步骤不能直接证明 `sysbox:dev-4650962` 已具备真实 VM 验收。

# VM overlays (opt-in)

The base `deploy/compose.yaml` remains Docker-only unless a VM overlay is
explicitly selected. `compose.vm.yml` enables the Sysbox Firecracker and
libvirt/KVM providers while preserving the existing Firecracker path.
`compose.sysfield.vm.yml` enables sysfield-match VM inventory and scoped
WireGuard routes.

The optional L1 guest artifact builder and its manifest live in
[`images/l1-firecracker-web`](images/l1-firecracker-web/README.md). The runtime
still reads the built ext4 image from `SYSBOX_VM_ARTIFACT_DIR`; moving the builder
does not move deployed VM artifacts. Guests that wrap a container image are
listed with their pinned image digests in
[`images/oci-guests.txt`](images/oci-guests.txt), which also gives the build command.

## Firecracker prerequisites

- Linux host with `sudo test -r -w /dev/kvm`.
- Firecracker and jailer binaries of the version Sysbox pins, with SHA-256
  recorded by the operator, owned by root along with their parent directories.
- cgroup v2 with `cgroup.kill`. The `sysbox-host` entrypoint creates the
  delegated `sysbox/firecracker` cgroup parent before the host supervisor starts.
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

First complete the [base instance configuration](../../../docs/guides/deploy.md), including the
absolute data root, database credentials, master key, service identities and
observation storage. Copy `host.local.example.yaml` to
`deploy/config/sysbox/host.local.yaml` to enable the providers, then rerun the
Sysbox setup so the host supervisor receives the merged configuration. Copy
`env.vm.example` to a private `deploy/optional/vm/.env.vm` and
review its host paths. This overlay file does not replace the base `.env`.
Run from the repository root, using the same instance identity in both files:

```sh
docker compose \
  --env-file .env --env-file deploy/optional/vm/.env.vm \
  --profile access --profile observe \
  -f deploy/compose.yaml -f deploy/optional/vm/compose.vm.yml config
docker compose \
  --env-file .env --env-file deploy/optional/vm/.env.vm \
  --profile access --profile observe \
  -f deploy/compose.yaml -f deploy/optional/vm/compose.vm.yml up -d
```

The first command is a non-mutating configuration review. The explicit access
profile starts the execution agent; observe requires the prepared dedicated disk. The overlay grants
`sysbox-api` the privileges and host mounts required by Firecracker and
libvirt; do not apply it to the normal Docker-only deployment.

The execution agent also mounts KVM, the binary, artifacts, libvirt socket,
libvirt work directory, and the opt-in configuration. Its existing host
network/PID settings are required for TAP creation and cleanup. The API uses
the host PID namespace for inventory checks. Set `SYSBOX_LIBVIRT_HOST_DIR` to
a persistent host directory with enough free space for per-assignment qcow2
overlays.
Use a fresh agent identity directory when enabling this overlay: an existing
Docker-only identity is not automatically re-registered with new capabilities.
Relative Compose paths are resolved from `deploy/`, the directory of the first Compose file;
do not override the project directory to the repository root.

The current provider has an observed live-revision update issue: a network can
be recreated without reattaching an existing VM. Do not apply a different
revision to a live VM topology. sysfield-match reset creates a new generation with
a new writable rootfs; its existing forensics contract retains old generations
until campaign archive. Archive must release every generation. Always test the HTTP endpoint from the host or WireGuard as well
as checking Sysbox readiness; the guest vsock probe alone cannot prove routing.

## sysfield-match administrator resource view

Add `-f deploy/optional/vm/compose.sysfield.vm.yml` after the sysfield-match base Compose
file when starting the `api` service, or explicitly set `SYSFIELD_VM_ENABLED=true`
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

## Windows AD and offline ETW

Windows support requires the implementation from [Sysbox PR #48](https://git.pku.edu.cn/oslab/sysbox/pulls/48) and a verified matching API/agent image. The default image tag is not evidence of support. The historical integration review does not establish Windows runtime acceptance for a new deployment; record acceptance against its exact image and host.

Build the Windows Server baseline with Sysbox's `scripts/windows/ad/` tooling,
place the hash-verified image in `SYSBOX_VM_ARTIFACT_DIR`, and provide the
Windows ETW agent bundle and installer under
`SYSBOX_VM_ARTIFACT_DIR/windows-etw/`. The HCL `windows_etw = true` setting
installs the standalone collector into each guest. It stores ETW data in the
guest's raw collection directory; sysfield-match does not forward those files into
Tetragon's observation archive.

Combine these overlays when checking or running the Windows scenario. For
`L3-windows-ad-rbcd`, include the [artifact service](#serve-portable-vm-artifacts) as well.

```sh
docker compose \
  --env-file .env --env-file deploy/optional/vm/.env.vm \
  --profile access --profile observe \
  -f deploy/compose.yaml -f deploy/optional/vm/compose.vm.yml \
  -f deploy/optional/vm/compose.sysfield.vm.yml config
```

The default VM route pools include both `10.224.0.0/12` (Windows AD) and
`10.240.0.0/12` (Firecracker). Reserve both ranges on the host before enabling
scoped WireGuard; override `SYSFIELD_WG_VM_CIDRS` if either overlaps an
existing network.

## Serve portable VM artifacts

Test VM scenarios fetch worker-provided kernels, ext4 root filesystems, and
qcow2 images from `http://127.0.0.1:41987/`. For example, `L0-firecracker-smoke`
fetches `ubuntu-24.04.ext4` from that endpoint. Keep the digest-pinned files in
`SYSBOX_VM_ARTIFACT_DIR` on each worker that runs these scenarios. Add
`-f deploy/optional/vm/compose.vm-artifacts.yml` to that worker's Compose command
to serve the directory read-only on the loopback port.
