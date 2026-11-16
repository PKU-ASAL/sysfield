#!/bin/sh
# Build the worker guest kernel in the builder image: no network, no root,
# no change to the host kernel or /boot. The result is refused unless it has
# every enforced option and every kprobe target of the pinned tracing policy.
#
# Usage: build-kernel.sh SOURCE.tar.xz SOURCE_SHA256 BASE_CONFIG OUTPUT_DIR
#   SOURCE_SHA256  from kernel.org's sha256sums.asc for that tarball
#   BASE_CONFIG    a bootable microVM config; the fragment is merged on top
#   OUTPUT_DIR     must not exist
# Environment: BUILDER_IMAGE, BUILD_CPUS (4), BUILD_MEMORY (6g),
#   BUILD_TMPDIR (/tmp; must allow exec, several GiB free).
set -eu

source_archive=${1:?usage: build-kernel.sh SOURCE.tar.xz SOURCE_SHA256 BASE_CONFIG OUTPUT_DIR}
source_sha256=${2:?missing SOURCE_SHA256}
base_config=${3:?missing BASE_CONFIG}
output=${4:?missing OUTPUT_DIR}
here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
repo=$(CDPATH= cd -- "$here/../../.." && pwd)
builder=${BUILDER_IMAGE:-sysfield-worker-kernel-builder:development}
cpus=${BUILD_CPUS:-4}
memory=${BUILD_MEMORY:-6g}

if [ -e "$output" ]; then
  echo "refusing to reuse existing output directory: $output" >&2
  exit 1
fi
echo "$source_sha256  $source_archive" | sha256sum -c - >/dev/null
builder_id=$(docker image inspect --format '{{.Id}}' "$builder")

work=$(mktemp -d "${BUILD_TMPDIR:-/tmp}/sysfield-worker-kernel.XXXXXX")
trap 'rm -rf "$work"' EXIT
mkdir "$work/src" "$work/build"
tar -xf "$source_archive" -C "$work/src" --strip-components=1
cp "$base_config" "$work/build/.config"

docker run --rm --network none --cpus "$cpus" --memory "$memory" \
  --user "$(id -u):$(id -g)" -e HOME=/tmp \
  -v "$work/src:/src:ro" -v "$work/build:/build" \
  -v "$here/kernel-worker.fragment:/fragment:ro" \
  "$builder" sh -eu -c '
    cd /build  # merge_config.sh writes its temporary file to the current directory
    make -s -C /src O=/build CC=gcc-11 olddefconfig
    /src/scripts/kconfig/merge_config.sh -m -O /build /build/.config /fragment >/dev/null
    make -s -C /src O=/build CC=gcc-11 olddefconfig
    make -s -C /src O=/build CC=gcc-11 -j"$1" vmlinux
    objcopy --dump-section .BTF=/build/vmlinux.btf /build/vmlinux
  ' sh "$cpus"

# Static acceptance: fail here rather than discovering it inside a guest.
PYTHONPATH="$repo" python3 - "$work/build" "$repo/deploy/config/tetragon/tracingpolicy.yaml" <<'PY'
import sys
from pathlib import Path
from tests.e2e.infrastructure.kernel import check_config, missing_policy_hooks

build, policy = Path(sys.argv[1]), Path(sys.argv[2])
config = check_config((build / ".config").read_text())
hooks = missing_policy_hooks((build / "System.map").read_text(), policy.read_text())
if config["missing_builtins"] or hooks:
    sys.exit(f"kernel rejected: missing options {config['missing_builtins']}, missing policy hooks {hooks}")
if (build / "vmlinux.btf").stat().st_size == 0:
    sys.exit("kernel rejected: empty BTF section")
PY

mkdir -m 700 "$output"
cp "$work/build/vmlinux" "$work/build/vmlinux.btf" "$work/build/System.map" "$output/"
cp "$work/build/.config" "$output/config"
release=$(cat "$work/build/include/config/kernel.release")
{
  printf '{\n  "release": "%s",\n  "source_sha256": "%s",\n  "builder_image": "%s",\n' \
    "$release" "$source_sha256" "$builder_id"
  printf '  "base_config_sha256": "%s",\n  "fragment_sha256": "%s",\n' \
    "$(sha256sum "$base_config" | cut -d" " -f1)" "$(sha256sum "$here/kernel-worker.fragment" | cut -d" " -f1)"
  printf '  "static_checks": "passed",\n  "runtime_verified": false,\n  "files": {\n'
  printf '    "vmlinux": "%s",\n    "vmlinux.btf": "%s",\n    "System.map": "%s",\n    "config": "%s"\n  }\n}\n' \
    "$(sha256sum "$output/vmlinux" | cut -d" " -f1)" "$(sha256sum "$output/vmlinux.btf" | cut -d" " -f1)" \
    "$(sha256sum "$output/System.map" | cut -d" " -f1)" "$(sha256sum "$output/config" | cut -d" " -f1)"
} > "$output/manifest.json"
chmod 600 "$output"/*
cat "$output/manifest.json"
