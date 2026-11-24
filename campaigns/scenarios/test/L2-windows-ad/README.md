# Windows AD: Audit-Readers

This scenario runs one Windows Server 2025 domain controller (`DC01`) in libvirt/KVM. It also hosts the `Audit` SMB share, so no second VM or container is needed. Each assignment gets a writable qcow2 overlay and an isolated `/24` network.

The low-privilege account is `analyst@arena.test` with password `Winter2026!Lab`. The intentional vulnerability is a narrow AD ACL entry: this account can write the `member` property of the `Audit-Readers` group. The share and `flag.txt` grant read access to that group. Players inspect the group's ACL, add themselves, reconnect to SMB, and read their assignment's flag.

The baseline image contains the account, group, delegation, and share. It does **not** contain a flag. Sysbox passes `secret://input/flag` to `C:/sysbox/set-flag.ps1` through QEMU Guest Agent at apply and reset time. The HCL check confirms AD, SMB, and the flag file are present before the assignment is ready. The libvirt provider no longer installs a collector; see the migration note below if this scenario still needs one.

## Build prerequisites

- KVM, libvirt, `virsh`, `qemu-img`, `genisoimage`, `qemu-nbd`, `ntfs-3g`, and `setfacl` on the build host.
- Windows Server 2025 evaluation ISO from [Microsoft Evaluation Center](https://www.microsoft.com/en-us/evalcenter/download-windows-server-2025). The unattended installation selects image index 2, Standard Evaluation with Desktop Experience.
- `virtio-win-0.1.285.iso` from the Fedora virtio-win release, SHA-256 `e14cf2b94492c3e925f0070ba7fdfedeb2048c91eea9c5a5afb30232a3976331`.
- Enough disk space for the 8.2 GB Windows ISO, installer disk, compressed baseline, and one staged baseline per concurrent assignment. The first proof run uses one assignment.

Build with `sudo scripts/windows/ad/build-ad-server.sh` in the Sysbox worktree. Set `WINDOWS_SERVER_ISO`, `VIRTIO_ISO`, and `WINDOWS_AD_QCOW2` to local absolute paths as needed. The script saves a private `.operator-credentials` file beside the qcow2 and shuts down the guest only after the AD setup task writes `C:\sysbox-image-build.complete`.

Use licensed Windows Server media and confirm licensing terms before publishing a public competition. Microsoft's evaluation image expires after 180 days and requires internet activation within the first 10 days.

## Runtime

The sysfield VM compose overlay enables libvirt and mounts `/var/run/libvirt`, the baseline artifact directory, and a host-visible libvirt workdir into the Sysbox agent. `SYSBOX_LIBVIRT_HOST_DIR` must be a persistent host directory. Put the verified baseline at the HCL `source` path and pin its SHA-256 in the image resource.

At boot, Sysbox waits for QEMU Guest Agent, sets the Windows NIC's assignment IP by matching its MAC, and adds the default route to the team's bridge gateway. QGA executes the flag provisioner and the readiness check. Reset recreates the qcow2 overlay and runs the provisioner again with the new assignment flag.

For a one-team smoke test, `campaigns/windows-ad-smoke.yaml` maps `L2-windows-ad` to this scenario. Keep the test campaign separate from live competition data.

## Acceptance checks

1. Build the qcow2 and verify the completion marker, QGA service, AD domain, user, group, and SMB share.
2. Apply one assignment and confirm the guest reaches its assigned IP and the HCL check passes.
3. Confirm `analyst` cannot read `flag.txt` before joining `Audit-Readers`.
4. Using `analyst`, modify only the group's `member` attribute; reconnect to SMB and read the flag.
5. Reset the assignment; confirm membership reverts and a newly injected flag replaces the old one.

## Guest collector installation (migration note)

Sysbox removed the `windows_etw` provider option and no longer reports an
`observation_source` field; this scenario no longer opts in. If the scenario
needs the standalone Windows ETW collector, ship its artifacts inside the
bundle (for example `files/collector/`) and install them with node
`provisioner "file"` / `provisioner "exec"` blocks. File sources resolve
relative to the bundle root, and the steps run on create and after every reset.

The exact blocks, and how to test the result (apply, verify the collector
service or ETW session with a root check, reset and verify again, confirm
`/v1/topologies/{name}/nodes` has no `observation_source`), are in
[`docs/guides/scenarios.md`](../../../../docs/guides/scenarios.md) under "Guest 采集器安装".
