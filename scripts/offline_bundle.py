#!/usr/bin/env python3
"""Build and install checksummed CyberField offline bundles."""

from __future__ import annotations

import argparse
import datetime as dt
import hashlib
import json
import os
import platform
import re
import shlex
import shutil
import subprocess
import sys
import tarfile
import tempfile
from pathlib import Path, PurePosixPath
from typing import Iterable, Sequence


OCI_SOURCE_RE = re.compile(r'^\s*source\s*=\s*"([^"\s]+)"\s*$', re.MULTILINE)

RUNTIME_FILES = (
    ".env.example",
    "Makefile",
    "README.md",
    "cyberfield",
    "deploy/compose.yaml",
    "deploy/cyberfield/docker-compose.yaml",
    "deploy/cyberfield/prometheus.yml",
    "deploy/grafana/docker-compose.yaml",
    "deploy/offline/scenario-images.txt",
    "deploy/sysbox/compose.agent.yml",
    "deploy/sysbox/compose.yml",
    "deploy/sysbox/sysbox.yaml",
    "deploy/tetragon/docker-compose.yaml",
    "deploy/tetragon/tracingpolicy.yaml",
    "docs/operations.md",
    "web/docker-compose.yaml",
)

RUNTIME_GLOBS = (
    "campaigns/*.yaml",
    "campaigns/scenarios/test-*/**/*",
    "deploy/grafana/provisioning/**/*",
    "scripts/*.py",
)

OFFLINE_ROOT_FILES = (
    "Makefile",
    "README.md",
    ".env.example",
)


def _has_tag_or_digest(image: str) -> bool:
    if "@" in image:
        name, digest = image.rsplit("@", 1)
        return bool(name and digest)
    last_component = image.rsplit("/", 1)[-1]
    return ":" in last_component and not last_component.endswith(":")


def read_image_list(path: Path) -> list[str]:
    """Read a sorted, duplicate-free list of explicitly tagged OCI images."""
    images = [
        line.strip()
        for line in path.read_text(encoding="utf-8").splitlines()
        if line.strip() and not line.lstrip().startswith("#")
    ]
    if len(images) != len(set(images)):
        raise ValueError(f"duplicate image in {path}")
    for image in images:
        if any(char.isspace() for char in image) or not _has_tag_or_digest(image):
            raise ValueError(f"image must include an explicit tag or digest: {image}")
    return images


def _official_scenario_images(scenarios_dir: Path) -> set[str]:
    images: set[str] = set()
    for scenario_dir in sorted(scenarios_dir.glob("test-*")):
        if not scenario_dir.is_dir():
            continue
        for hcl_path in scenario_dir.rglob("*.hcl"):
            for source in OCI_SOURCE_RE.findall(hcl_path.read_text(encoding="utf-8")):
                if _has_tag_or_digest(source):
                    images.add(source)
    return images


def validate_scenario_manifest(scenarios_dir: Path, images: Iterable[str]) -> None:
    """Ensure the manifest exactly matches images used by official scenarios."""
    manifest = set(images)
    referenced = _official_scenario_images(scenarios_dir)
    missing = sorted(referenced - manifest)
    extra = sorted(manifest - referenced)
    problems = []
    if missing:
        problems.append("missing: " + ", ".join(missing))
    if extra:
        problems.append("unused: " + ", ".join(extra))
    if problems:
        raise ValueError("scenario image manifest mismatch (" + "; ".join(problems) + ")")


def _safe_member_path(name: str) -> PurePosixPath:
    path = PurePosixPath(name)
    if path.is_absolute() or not name or any(part in ("", "..") for part in path.parts):
        raise ValueError(f"unsafe archive member: {name}")
    return path


def safe_extract(archive: Path, destination: Path) -> None:
    """Extract an archive after rejecting traversal and escaping links."""
    with tarfile.open(archive, "r:gz") as bundle:
        for member in bundle.getmembers():
            _safe_member_path(member.name)
            if not (member.isfile() or member.isdir()):
                raise ValueError(f"unsafe archive member: {member.name}")
        destination.mkdir(parents=True, exist_ok=True)
        bundle.extractall(destination)


def _sha256(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def verify_checksums(bundle_dir: Path) -> None:
    """Verify every entry in checksums.sha256 without leaving bundle_dir."""
    checksum_file = bundle_dir / "checksums.sha256"
    entries = checksum_file.read_text(encoding="utf-8").splitlines()
    if not entries:
        raise ValueError("checksums.sha256 is empty")
    listed: set[str] = set()
    for line in entries:
        try:
            expected, relative_name = line.split("  ", 1)
        except ValueError as error:
            raise ValueError(f"invalid checksum entry: {line}") from error
        if not re.fullmatch(r"[0-9a-f]{64}", expected):
            raise ValueError(f"invalid checksum digest: {expected}")
        relative_path = _safe_member_path(relative_name)
        if relative_name in listed:
            raise ValueError(f"duplicate checksum entry: {relative_name}")
        listed.add(relative_name)
        payload = bundle_dir.joinpath(*relative_path.parts)
        if not payload.is_file() or payload.is_symlink():
            raise ValueError(f"checksum target is not a regular file: {relative_name}")
        if _sha256(payload) != expected:
            raise ValueError(f"checksum mismatch: {relative_name}")
    actual = {
        path.relative_to(bundle_dir).as_posix()
        for path in bundle_dir.rglob("*")
        if path.is_file() and not path.is_symlink() and path != checksum_file
    }
    unlisted = sorted(actual - listed)
    if unlisted:
        raise ValueError("unlisted bundle files: " + ", ".join(unlisted))


def write_checksums(bundle_dir: Path) -> None:
    """Write SHA-256 entries for every regular bundle file."""
    checksum_file = bundle_dir / "checksums.sha256"
    paths = sorted(
        path
        for path in bundle_dir.rglob("*")
        if path.is_file() and not path.is_symlink() and path != checksum_file
    )
    lines = [f"{_sha256(path)}  {path.relative_to(bundle_dir).as_posix()}" for path in paths]
    checksum_file.write_text("\n".join(lines) + "\n", encoding="utf-8")


def validate_host_platform(system: str, machine: str) -> None:
    normalized_machine = machine.lower()
    if system.lower() != "linux" or normalized_machine not in {"x86_64", "amd64"}:
        raise RuntimeError(
            f"offline bundles currently require Linux amd64, got {system} {machine}"
        )


def image_groups(selection: str) -> tuple[str, ...]:
    """Return the image archives selected by IMAGES."""
    groups = {
        "platform": ("platform",),
        "scenarios": ("scenarios",),
        "all": ("platform", "scenarios"),
    }
    try:
        return groups[selection]
    except KeyError as error:
        raise ValueError("IMAGES must be platform, scenarios, or all") from error


def resolve_bundle_file(bundle_dir: Path, relative_name: str) -> Path:
    """Resolve a manifest file reference without allowing bundle escape."""
    relative_path = _safe_member_path(relative_name)
    path = bundle_dir.joinpath(*relative_path.parts)
    if not path.is_file() or path.is_symlink():
        raise ValueError(f"bundle file is not a regular file: {relative_name}")
    return path


def compose_up_command(runtime_dir: Path, env_file: Path, project: str) -> list[str]:
    """Build the Compose command used to start an imported platform."""
    del runtime_dir  # The caller supplies it as subprocess cwd.
    return [
        "docker",
        "compose",
        "--project-name",
        project,
        "--env-file",
        str(env_file.resolve()),
        "-f",
        "compose.yaml",
        "up",
        "-d",
        "--no-build",
        "--pull",
        "never",
        "--wait",
        "--wait-timeout",
        "180",
    ]


def copy_runtime_tree(source: Path, destination: Path) -> list[str]:
    """Copy only files needed for offline operation and scenario import."""
    candidates = {source / relative for relative in RUNTIME_FILES}
    for pattern in RUNTIME_GLOBS:
        candidates.update(path for path in source.glob(pattern) if path.is_file())

    copied: list[str] = []
    for path in sorted(candidates):
        if not path.is_file():
            continue
        relative = path.relative_to(source)
        target = destination / relative
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(path, target)
        copied.append(relative.as_posix())
    return copied


def render_offline_compose(
    config: dict, source_root: Path, project: str, *, sysbox_image: str | None = None
) -> dict:
    """Turn merged Compose config into a source-independent offline config."""
    rendered = json.loads(json.dumps(config))
    rendered["name"] = project
    for service_name, service in rendered.get("services", {}).items():
        if service_name == "sysbox-api" and sysbox_image:
            service["image"] = sysbox_image
        if "build" in service:
            service.pop("build", None)
            service["image"] = f"{project}-{service_name}"
        for volume in service.get("volumes", []):
            if not isinstance(volume, dict) or volume.get("type") != "bind":
                continue
            target = volume.get("target")
            source = volume.get("source", "")
            target_map = {
                "/etc/prometheus/prometheus.yml": "./config/prometheus.yml",
                "/etc/tetragon/tetragon.tp.d/cyberfield-provenance.yaml": "./config/tetragon/tracingpolicy.yaml",
                "/etc/sysbox/sysbox.yaml": "./config/sysbox.yaml",
                "/etc/grafana/provisioning": "./config/grafana/provisioning",
                "/data": "${CYBERFIELD_DATA_DIR:-./state/data}",
                "/var/lib/sysbox": "${SYSBOX_HOST_HOME_DIR:-./state/sysbox}",
                "/var/cache/sysbox": "${SYSBOX_HOST_CACHE_DIR:-./state/cache}",
            }
            if target in target_map:
                volume["source"] = target_map[target]
            elif isinstance(source, str) and source.startswith(str(source_root)):
                raise ValueError(f"offline compose contains unmapped source path: {source}")
    return rendered


def copy_bundle_tree(source: Path, destination: Path) -> list[str]:
    """Copy the artifact-oriented runtime tree without source-repository layout."""
    copied: list[str] = []

    def copy(relative: str, target_relative: str | None = None) -> None:
        source_path = source / relative
        if not source_path.is_file():
            raise ValueError(f"offline runtime file is missing: {relative}")
        target = destination / (target_relative or relative)
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(source_path, target)
        copied.append(target.relative_to(destination).as_posix())

    for relative, target in (
        ("deploy/offline/Makefile", "Makefile"),
        ("deploy/offline/README.md", "README.md"),
        ("deploy/offline/.env.example", ".env.example"),
        ("deploy/offline/.env.example", "platform.env.example"),
    ):
        copy(relative, target)
    for relative, target in (
        ("deploy/offline/tools/verify.sh", "tools/verify.sh"),
        ("deploy/offline/tools/load.sh", "tools/load.sh"),
        ("deploy/offline/tools/up.sh", "tools/up.sh"),
        ("deploy/offline/tools/down.sh", "tools/down.sh"),
        ("deploy/offline/tools/status.sh", "tools/status.sh"),
        ("deploy/offline/tools/health.sh", "tools/health.sh"),
        ("deploy/offline/tools/logs.sh", "tools/logs.sh"),
        ("deploy/offline/tools/publish.sh", "tools/publish.sh"),
        ("deploy/offline/tools/publish_scenarios.py", "tools/publish_scenarios.py"),
        ("deploy/cyberfield/prometheus.yml", "config/prometheus.yml"),
        ("deploy/sysbox/sysbox.yaml", "config/sysbox.yaml"),
        ("deploy/tetragon/tracingpolicy.yaml", "config/tetragon/tracingpolicy.yaml"),
    ):
        copy(relative, target)
    provisioning = source / "deploy/grafana/provisioning"
    for path in sorted(provisioning.rglob("*")):
        if path.is_file():
            copy(path.relative_to(source).as_posix(), "config/grafana/provisioning/" + path.relative_to(provisioning).as_posix())
    for path in destination.rglob("*.sh"):
        path.chmod(path.stat().st_mode | 0o111)
    for path in sorted(source.glob("campaigns/scenarios/test-*")):
        if path.is_dir():
            for child in sorted(path.rglob("*")):
                if child.is_file():
                    relative = child.relative_to(source).as_posix()
                    copy(relative, "scenarios/" + child.relative_to(path.parent).as_posix())
    return sorted(copied)


def _run(
    command: Sequence[str],
    *,
    cwd: Path | None = None,
    env: dict[str, str] | None = None,
    capture_output: bool = False,
) -> subprocess.CompletedProcess[str]:
    print("+ " + shlex.join(command), flush=True)
    return subprocess.run(
        command,
        cwd=cwd,
        env=env,
        check=True,
        text=True,
        capture_output=capture_output,
    )


def _compose_base(project: str, env_file: Path) -> list[str]:
    return [
        "docker",
        "compose",
        "--project-name",
        project,
        "--env-file",
        str(env_file.resolve()),
        "-f",
        "deploy/compose.yaml",
    ]


def _ensure_tools() -> None:
    if shutil.which("docker") is None:
        raise RuntimeError("docker is required")
    _run(["docker", "compose", "version"], capture_output=True)


def _image_platform(image: str) -> str | None:
    result = subprocess.run(
        ["docker", "image", "inspect", "--format", "{{.Os}}/{{.Architecture}}", image],
        check=False,
        text=True,
        capture_output=True,
    )
    if result.returncode != 0:
        return None
    return result.stdout.strip()


def _ensure_amd64_image(image: str) -> None:
    current = _image_platform(image)
    if current != "linux/amd64":
        _run(["docker", "pull", "--platform", "linux/amd64", image])
        current = _image_platform(image)
    if current != "linux/amd64":
        raise RuntimeError(f"image {image} is {current or 'missing'}, expected linux/amd64")


def _version(root: Path, requested: str | None) -> str:
    if requested:
        value = requested
    else:
        result = subprocess.run(
            ["git", "describe", "--tags", "--always", "--dirty"],
            cwd=root,
            check=False,
            text=True,
            capture_output=True,
        )
        value = result.stdout.strip() if result.returncode == 0 else "dev"
    sanitized = re.sub(r"[^A-Za-z0-9._-]+", "-", value).strip("-.")
    return sanitized or "dev"


def _save_images(images: Sequence[str], output: Path) -> None:
    output.parent.mkdir(parents=True, exist_ok=True)
    _run(["docker", "save", "--output", str(output), *images])


def _compose_config(root: Path, compose: Sequence[str]) -> dict:
    result = _run([*compose, "config", "--format", "json"], cwd=root, capture_output=True)
    try:
        return json.loads(result.stdout)
    except json.JSONDecodeError as error:
        raise RuntimeError("Compose did not return valid merged JSON") from error


def _read_env(path: Path) -> dict[str, str]:
    values = {}
    for line in path.read_text(encoding="utf-8").splitlines():
        line = line.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        key = line.split("=", 1)[0].strip()
        if re.fullmatch(r"[A-Za-z_][A-Za-z0-9_]*", key):
            values[key] = line.split("=", 1)[1].strip().strip('"').strip("'")
    return values


def _redact_compose_config(config: dict, env_values: dict[str, str]) -> dict:
    """Replace build-host environment values with runtime substitutions."""
    redacted = json.loads(json.dumps(config))
    for service in redacted.get("services", {}).values():
        environment = service.get("environment")
        if isinstance(environment, dict):
            for key in list(environment):
                # The control credential may come from the build shell rather
                # than ENV_FILE. It must never be embedded in the runtime bundle.
                if key in env_values or key == "CYBERFIELD_WG_CONTROL_TOKEN":
                    environment[key] = "${" + key + "}"
    def restore(value):
        if isinstance(value, dict):
            return {key: restore(item) for key, item in value.items()}
        if isinstance(value, list):
            return [restore(item) for item in value]
        if not isinstance(value, str):
            return value
        for key, original in sorted(env_values.items(), key=lambda item: len(item[1]), reverse=True):
            if not original:
                continue
            expression = "${" + key + "}"
            if value == original:
                return expression
            if any(marker in key for marker in ("PASSWORD", "SECRET", "TOKEN", "PRIVATE_KEY", "MASTER_KEY")):
                value = value.replace(original, expression)
        return value
    redacted = restore(redacted)
    return redacted


def _create_archive(source_dir: Path, output: Path) -> None:
    output.parent.mkdir(parents=True, exist_ok=True)
    temporary = output.with_suffix(output.suffix + ".tmp")
    try:
        with tarfile.open(temporary, "w:gz", compresslevel=6) as archive:
            archive.add(source_dir, arcname=source_dir.name, recursive=True)
        temporary.replace(output)
    finally:
        temporary.unlink(missing_ok=True)


def pack_bundle(
    root: Path,
    env_file: Path,
    output_dir: Path,
    project: str,
    requested_version: str | None,
) -> Path:
    validate_host_platform(platform.system(), platform.machine())
    _ensure_tools()
    if not env_file.is_file():
        raise RuntimeError(f"ENV_FILE does not exist: {env_file}")

    scenario_manifest = root / "deploy/offline/scenario-images.txt"
    scenario_images = read_image_list(scenario_manifest)
    validate_scenario_manifest(root / "campaigns/scenarios", scenario_images)

    compose = _compose_base(project, env_file)
    build_env = os.environ.copy()
    build_env["DOCKER_DEFAULT_PLATFORM"] = "linux/amd64"
    _run([*compose, "build"], cwd=root, env=build_env)
    env_values = _read_env(env_file)
    sysbox_image = env_values.get("SYSBOX_API_IMAGE") or env_values.get("SYSBOX_IMAGE")
    if not sysbox_image:
        raise RuntimeError("ENV_FILE must set SYSBOX_IMAGE (or SYSBOX_API_IMAGE) for offline Sysbox")
    merged_config = _redact_compose_config(_compose_config(root, compose), env_values)
    image_result = _run([*compose, "config", "--images"], cwd=root, capture_output=True)
    platform_images = sorted({line.strip() for line in image_result.stdout.splitlines() if line.strip()})
    if sysbox_image not in platform_images:
        platform_images.append(sysbox_image)
        platform_images.sort()
    if not platform_images:
        raise RuntimeError("Compose resolved no platform images")

    for image in platform_images:
        _ensure_amd64_image(image)
    for image in scenario_images:
        _ensure_amd64_image(image)

    version = _version(root, requested_version)
    bundle_name = f"cyberfield-offline-{version}-linux-amd64"
    output = output_dir.resolve() / f"{bundle_name}.tar.gz"
    output_dir.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="cyberfield-offline-") as temporary:
        bundle_dir = Path(temporary) / bundle_name
        images_dir = bundle_dir / "images"
        copied_files = copy_bundle_tree(root, bundle_dir)
        offline_config = render_offline_compose(merged_config, root, project, sysbox_image=sysbox_image)
        (bundle_dir / "compose.yaml").write_text(
            json.dumps(offline_config, indent=2, sort_keys=True) + "\n", encoding="utf-8"
        )
        copied_files.append("compose.yaml")
        _save_images(platform_images, images_dir / "platform.tar")
        _save_images(scenario_images, images_dir / "scenarios.tar")
        manifest = {
            "format_version": 2,
            "product": "CyberField",
            "version": version,
            "platform": "linux/amd64",
            "compose_project": project,
            "compose_file": "compose.yaml",
            "created_at": dt.datetime.now(dt.UTC).replace(microsecond=0).isoformat(),
            "image_archives": {
                "platform": "images/platform.tar",
                "scenarios": "images/scenarios.tar",
            },
            "images": {
                "platform": platform_images,
                "scenarios": scenario_images,
            },
            "runtime_files": sorted(copied_files),
        }
        (bundle_dir / "manifest.json").write_text(
            json.dumps(manifest, indent=2, sort_keys=True) + "\n", encoding="utf-8"
        )
        write_checksums(bundle_dir)
        verify_checksums(bundle_dir)
        _create_archive(bundle_dir, output)
    print(f"offline bundle: {output}")
    return output


def _archive_root_name(archive: Path) -> str:
    with tarfile.open(archive, "r:gz") as bundle:
        roots = {
            _safe_member_path(member.name).parts[0]
            for member in bundle.getmembers()
            if member.name
        }
    if len(roots) != 1:
        raise ValueError("offline bundle must contain exactly one top-level directory")
    return roots.pop()


def _preflight_startup() -> None:
    requirements = [Path("/dev/net/tun"), Path("/sys/kernel/btf/vmlinux")]
    missing = [str(path) for path in requirements if not path.exists()]
    if missing:
        raise RuntimeError("missing host prerequisites: " + ", ".join(missing))
    forwarding = Path("/proc/sys/net/ipv4/ip_forward")
    if not forwarding.is_file() or forwarding.read_text(encoding="utf-8").strip() != "1":
        raise RuntimeError("net.ipv4.ip_forward must be 1")


def install_bundle(
    archive: Path,
    destination: Path,
    selection: str,
    env_file: Path | None,
) -> Path:
    validate_host_platform(platform.system(), platform.machine())
    _ensure_tools()
    groups = image_groups(selection)
    archive = archive.resolve()
    if not archive.is_file():
        raise RuntimeError(f"BUNDLE does not exist: {archive}")
    root_name = _archive_root_name(archive)
    bundle_dir = destination.resolve() / root_name
    if bundle_dir.exists():
        raise RuntimeError(f"offline bundle destination already exists: {bundle_dir}")

    safe_extract(archive, destination.resolve())
    verify_checksums(bundle_dir)
    manifest = json.loads((bundle_dir / "manifest.json").read_text(encoding="utf-8"))
    if manifest.get("format_version") != 2 or manifest.get("platform") != "linux/amd64":
        raise RuntimeError("unsupported offline bundle manifest")

    if "platform" in groups:
        if env_file is None or not env_file.is_file():
            raise RuntimeError("ENV_FILE must name an existing platform environment file")
        _preflight_startup()

    for group in groups:
        relative_archive = manifest.get("image_archives", {}).get(group)
        if not isinstance(relative_archive, str) or not relative_archive:
            raise RuntimeError(f"bundle does not define image group: {group}")
        image_archive = resolve_bundle_file(bundle_dir, relative_archive)
        _run(["docker", "load", "--input", str(image_archive)])

    if "platform" in groups:
        assert env_file is not None
        project = manifest.get("compose_project")
        if not isinstance(project, str) or not project:
            raise RuntimeError("bundle manifest has no Compose project")
        _run(
            ["docker", "compose", "--project-name", project, "--env-file", str(env_file.resolve()), "-f", "compose.yaml", "config", "--quiet"],
            cwd=bundle_dir,
        )
        command = ["docker", "compose", "--project-name", project, "--env-file", str(env_file.resolve()), "-f", "compose.yaml", "up", "-d", "--no-build", "--pull", "never", "--wait", "--wait-timeout", "180"]
        _run(command, cwd=bundle_dir)
    print(f"offline runtime: {bundle_dir}")
    return bundle_dir


def _parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description=__doc__)
    subparsers = parser.add_subparsers(dest="command", required=True)

    pack = subparsers.add_parser("pack", help="build a Linux amd64 offline bundle")
    pack.add_argument("--root", type=Path, default=Path(__file__).resolve().parent.parent)
    pack.add_argument("--env-file", type=Path, default=Path(".env"))
    pack.add_argument("--output", type=Path, default=Path("dist"))
    pack.add_argument("--project", default="cyberfield")
    pack.add_argument("--version")

    up = subparsers.add_parser("up", help="load an offline bundle and optionally start it")
    up.add_argument("--bundle", type=Path, required=True)
    up.add_argument("--images", choices=("platform", "scenarios", "all"), default="all")
    up.add_argument("--env-file", type=Path)
    up.add_argument("--destination", type=Path, default=Path(".cyberfield/offline"))
    return parser


def main(argv: Sequence[str] | None = None) -> int:
    args = _parser().parse_args(argv)
    try:
        if args.command == "pack":
            root = args.root.resolve()
            env_file = args.env_file if args.env_file.is_absolute() else root / args.env_file
            output = args.output if args.output.is_absolute() else root / args.output
            pack_bundle(root, env_file, output, args.project, args.version)
        else:
            env_file = args.env_file.resolve() if args.env_file else None
            install_bundle(args.bundle, args.destination, args.images, env_file)
    except (OSError, ValueError, RuntimeError, subprocess.CalledProcessError) as error:
        print(f"offline bundle error: {error}", file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
