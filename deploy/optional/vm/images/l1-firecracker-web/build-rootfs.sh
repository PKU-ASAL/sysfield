#!/bin/sh
# Build an immutable L1 guest artifact from the pinned Ubuntu template.
# Usage: build-rootfs.sh BASE_EXT4 OUTPUT_DIR
# The template and its builder image come from Sysbox
# scripts/prepare-fc-rootfs.sh. The edits run in that image with every
# e2fsprogs clock pinned, so the output is byte-identical on every host.
set -eu
umask 077

base=${1:?pass the pinned Ubuntu ext4 template}
outdir=${2:?pass the isolated VM artifact directory}
expected=cf5ddc1f07a61b2e05763f96c18a08579b3a6b12a6d7a63b383ae97afd59187d
builder=${BUILDER_IMAGE:-sysbox-fc-rootfs-builder:local}
output="$outdir/l1-firecracker-web.ext4"

[ -f "$base" ] || { echo 'base rootfs missing' >&2; exit 1; }
[ -d "$outdir" ] || { echo 'output directory missing' >&2; exit 1; }
[ ! -e "$output" ] || { echo 'output artifact already exists; refusing overwrite' >&2; exit 1; }
[ "$(sha256sum "$base" | cut -d ' ' -f 1)" = "$expected" ] || {
  echo 'base rootfs checksum mismatch' >&2
  exit 1
}

temporary=$(mktemp -p "$outdir" .l1-rootfs-XXXXXXXX.ext4)
cleanup() { [ -z "$temporary" ] || rm -f -- "$temporary"; }
trap cleanup EXIT HUP INT TERM
cp --reflink=auto --sparse=always -- "$base" "$temporary"
# The template's publication date, as in prepare-fc-rootfs.sh.
epoch=1763424000
e2fs() {
  docker run --rm --network none --security-opt label=disable --user "$(id -u):$(id -g)" \
    -e SOURCE_DATE_EPOCH=$epoch -e E2FSPROGS_FAKE_TIME=$epoch -e E2FSCK_TIME=$epoch \
    -v "$temporary:/rootfs.ext4" "$builder" "$@" /rootfs.ext4
}

# The template enables SSH socket activation. Disable it before first boot;
# stopping sshd during provisioning alone is racy and failed live E2E.
e2fs debugfs -w -R 'rm /etc/systemd/system/sockets.target.wants/ssh.socket' >/dev/null 2>&1
e2fs debugfs -w -R 'rm /etc/systemd/system/ssh.service.requires/ssh.socket' >/dev/null 2>&1
e2fs debugfs -w -R 'symlink /etc/systemd/system/ssh.socket /dev/null' >/dev/null 2>&1
e2fs debugfs -w -R 'symlink /etc/systemd/system/ssh.service /dev/null' >/dev/null 2>&1

for unit in ssh.socket ssh.service; do
  e2fs debugfs -R "stat /etc/systemd/system/$unit" 2>/dev/null |
    grep -F 'Fast link dest: "/dev/null"' >/dev/null || {
      echo "failed to mask $unit in derived rootfs" >&2
      exit 1
    }
done
for wants in sockets.target.wants ssh.service.requires; do
  if e2fs debugfs -R "ls -l /etc/systemd/system/$wants" 2>/dev/null |
     grep -q 'ssh.socket'; then
    echo "SSH socket remains enabled in $wants" >&2
    exit 1
  fi
done

e2fs e2fsck -fy >/dev/null
ln -- "$temporary" "$output"
rm -- "$temporary"
temporary=
sha256sum "$output"
