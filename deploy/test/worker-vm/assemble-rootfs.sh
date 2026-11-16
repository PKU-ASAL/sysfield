#!/bin/sh
# Export a built worker image into a standalone ext4 template.
# Runs as an ordinary user: no host mount, loop device or privileged container.
# Usage: assemble-rootfs.sh IMAGE OUTPUT_DIR [SIZE]   (OUTPUT_DIR must not exist)
set -eu

image=${1:?usage: assemble-rootfs.sh IMAGE OUTPUT_DIR [SIZE]}
out=${2:?usage: assemble-rootfs.sh IMAGE OUTPUT_DIR [SIZE]}
size=${3:-4G}
PATH=$PATH:/usr/sbin:/sbin

if [ -e "$out" ]; then
  echo "refusing to reuse existing output directory: $out" >&2
  exit 1
fi
image_id=$(docker image inspect --format '{{.Id}}' "$image")
mkdir -m 700 "$out"

# The container is created only to export its filesystem; it is never started.
container=$(docker create "$image")
trap 'docker rm "$container" >/dev/null' EXIT
docker export "$container" -o "$out/userspace.tar"

# fakeroot keeps the archive's numeric owners and device nodes for mkfs.ext4 -d
# without real root; both steps must share one fakeroot session.
fakeroot sh -eu -c '
  mkdir "$1/tree"
  # docker create adds /.dockerenv. With it systemd believes the guest is a
  # container and leaves / as a private mount, which breaks rshared bind mounts.
  tar -xf "$1/userspace.tar" -C "$1/tree" --numeric-owner --anchored --exclude=.dockerenv
  mkfs.ext4 -q -F -d "$1/tree" "$1/worker.ext4" "$2"
' sh "$out" "$size"
chmod -R u+rwX "$out/tree"
rm -rf "$out/tree" "$out/userspace.tar"

e2fsck -fn "$out/worker.ext4" >/dev/null
if ! debugfs -R 'cat /etc/passwd' "$out/worker.ext4" 2>/dev/null | grep -q '^worker:'; then
  echo "assembled template has no worker account" >&2
  exit 1
fi
if debugfs -R 'stat /.dockerenv' "$out/worker.ext4" 2>/dev/null | grep -q '^Inode:'; then
  echo "assembled template still carries /.dockerenv" >&2
  exit 1
fi
if [ -n "$(debugfs -R 'cat /etc/machine-id' "$out/worker.ext4" 2>/dev/null)" ]; then
  echo "assembled template carries a machine-id; identities must be per guest" >&2
  exit 1
fi
digest=$(sha256sum "$out/worker.ext4" | cut -d' ' -f1)
bytes=$(stat -c %s "$out/worker.ext4")
chmod 600 "$out/worker.ext4"
printf '{\n  "image_id": "%s",\n  "path": "%s",\n  "sha256": "%s",\n  "size_bytes": %s,\n  "runtime_verified": false\n}\n' \
  "$image_id" "$out/worker.ext4" "$digest" "$bytes" > "$out/manifest.json"
cat "$out/manifest.json"
