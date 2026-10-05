#!/bin/sh
# Build an immutable L1 guest artifact from the pinned Ubuntu template.
# Usage: build-rootfs.sh BASE_EXT4 OUTPUT_DIR
set -eu
umask 077

base=${1:?pass the pinned Ubuntu ext4 template}
outdir=${2:?pass the isolated VM artifact directory}
expected=7d0454d95257010a3dab0fbfe49a63ab2278997295269c60e375bf5572912dde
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

# The template enables SSH socket activation. Disable it before first boot;
# stopping sshd during provisioning alone is racy and failed live E2E.
debugfs -w -R 'rm /etc/systemd/system/sockets.target.wants/ssh.socket' "$temporary" >/dev/null 2>&1
debugfs -w -R 'rm /etc/systemd/system/ssh.service.requires/ssh.socket' "$temporary" >/dev/null 2>&1
debugfs -w -R 'symlink /etc/systemd/system/ssh.socket /dev/null' "$temporary" >/dev/null 2>&1
debugfs -w -R 'symlink /etc/systemd/system/ssh.service /dev/null' "$temporary" >/dev/null 2>&1

for unit in ssh.socket ssh.service; do
  debugfs -R "stat /etc/systemd/system/$unit" "$temporary" 2>/dev/null |
    grep -F 'Fast link dest: "/dev/null"' >/dev/null || {
      echo "failed to mask $unit in derived rootfs" >&2
      exit 1
    }
done
for wants in sockets.target.wants ssh.service.requires; do
  if debugfs -R "ls -l /etc/systemd/system/$wants" "$temporary" 2>/dev/null |
     grep -q 'ssh.socket'; then
    echo "SSH socket remains enabled in $wants" >&2
    exit 1
  fi
done

e2fsck -fy "$temporary" >/dev/null
ln -- "$temporary" "$output"
rm -- "$temporary"
temporary=
sha256sum "$output"
