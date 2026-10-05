# L1 Firecracker web challenge

This directory contains the derived guest-rootfs builder, web challenge fixtures, and an isolated live acceptance harness.

## Build and verify the derived rootfs

The build requires `debugfs` and `e2fsck`. `BASE_ROOTFS` must be the immutable Ubuntu 24.04 template described by `manifest.yaml`; `OUTPUT_DIR` should be the configured `SYSBOX_VM_ARTIFACT_DIR`.

```sh
./build-rootfs.sh "$BASE_ROOTFS" "$OUTPUT_DIR"
sha256sum -c checksums.txt
PYTHONDONTWRITEBYTECODE=1 python3 -m unittest -v verify_webapp.py
```

The builder verifies the base checksum, refuses to overwrite an existing output, masks guest SSH socket activation before boot, and verifies the resulting filesystem. Sysbox creates a writable per-assignment copy from the derived artifact.

## Live acceptance

Run `live_e2e.py --attempt N` only in an authorized isolated Linux test environment with the VM-only CyberField, Sysbox, and WireGuard stack. The harness requires root for disposable contestant network namespaces and archives its test campaigns. `--teams 3` or `--teams 4` exercises concurrent assignments. `--disk-marker` requires a temporary isolated agent policy that permits guest execution; keep the normal default-deny policy for routine runs.

## Security boundary

The challenge is confined to the guest application under `/opt/cyberfield`; flags are injected per assignment and are not stored in this repository. The derived rootfs disables guest SSH access. The Firecracker provider's direct mode is suitable only for trusted isolated validation and is not a multi-tenant security boundary. Enable VM deployment only through the explicit overlays in `deploy/vm`; the default Docker deployment remains unchanged.
