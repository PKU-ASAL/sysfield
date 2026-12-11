# L1 Firecracker web challenge

This directory contains the derived guest-rootfs builder, web challenge fixtures, and an isolated live acceptance harness.

## Build and verify the derived rootfs

The build requires Docker and the builder image left by Sysbox `scripts/prepare-fc-rootfs.sh`, which also produces `BASE_ROOTFS`, the immutable Ubuntu 24.04 template described by `manifest.yaml`. The output is byte-identical on every host; `OUTPUT_DIR` should be the configured `SYSBOX_VM_ARTIFACT_DIR`.

```sh
./build-rootfs.sh "$BASE_ROOTFS" "$OUTPUT_DIR"
sha256sum -c checksums.txt
PYTHONDONTWRITEBYTECODE=1 python3 -m unittest -v verify_webapp.py
```

The builder verifies the base checksum, refuses to overwrite an existing output, masks guest SSH socket activation before boot, and verifies the resulting filesystem. Sysbox creates a writable per-assignment copy from the derived artifact.

## Live acceptance

Run `make test SUITE=e2e-vm` only in an authorized isolated Linux test environment with the VM-only sysfield-match, Sysbox, and WireGuard stack. The suite requires root for disposable contestant network namespaces and archives its test campaigns. It drives the admin lifecycle, reaches the Firecracker guest through the real WireGuard tunnel, asserts guest SSH closure and cross-team denial, and checks that a reset creates a fresh VM generation with a new generation-bound flag; old values are rejected and previously awarded objectives are not awarded twice.

## Security boundary

The challenge is confined to the guest application under `/opt/sysfield`; flags are injected per assignment and generation and are not stored in this repository. The derived rootfs disables guest SSH access. The Firecracker provider's direct mode is suitable only for trusted isolated validation and is not a multi-tenant security boundary. Enable VM deployment only through the explicit overlays in `deploy/optional/vm`; the default Docker deployment remains unchanged.
