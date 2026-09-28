import hashlib
import io
import tarfile
from pathlib import Path

import pytest

from scripts.offline_bundle import (
    _redact_compose_config,
    compose_up_command,
    copy_runtime_tree,
    copy_bundle_tree,
    image_groups,
    resolve_bundle_file,
    read_image_list,
    render_offline_compose,
    safe_extract,
    validate_host_platform,
    validate_scenario_manifest,
    verify_checksums,
    write_checksums,
)


def test_wireguard_control_secret_is_redacted_when_only_in_process_environment():
    token = "test-only-build-control-token-0123456789"
    config = {"services": {"cyberfield-wg": {"environment": {"CYBERFIELD_WG_CONTROL_TOKEN": token}}}}
    sanitized = _redact_compose_config(config, {})
    assert sanitized["services"]["cyberfield-wg"]["environment"]["CYBERFIELD_WG_CONTROL_TOKEN"] != token
    assert config["services"]["cyberfield-wg"]["environment"]["CYBERFIELD_WG_CONTROL_TOKEN"] == token


def test_official_scenario_manifest_covers_every_oci_source():
    images = read_image_list(Path("deploy/offline/scenario-images.txt"))
    assert images == sorted(set(images))
    validate_scenario_manifest(Path("campaigns/scenarios"), images)


def test_image_list_rejects_duplicates_and_unpinned_names(tmp_path):
    manifest = tmp_path / "images.txt"
    manifest.write_text("postgres:16\npostgres:16\n")
    with pytest.raises(ValueError, match="duplicate"):
        read_image_list(manifest)
    manifest.write_text("postgres\n")
    with pytest.raises(ValueError, match="tag or digest"):
        read_image_list(manifest)


def test_safe_extract_rejects_parent_traversal(tmp_path):
    archive = tmp_path / "bad.tar.gz"
    with tarfile.open(archive, "w:gz") as tf:
        info = tarfile.TarInfo("../escape")
        payload = b"bad"
        info.size = len(payload)
        tf.addfile(info, io.BytesIO(payload))
    with pytest.raises(ValueError, match="unsafe archive member"):
        safe_extract(archive, tmp_path / "out")


def test_safe_extract_rejects_links(tmp_path):
    archive = tmp_path / "link.tar.gz"
    with tarfile.open(archive, "w:gz") as tf:
        info = tarfile.TarInfo("bundle/link")
        info.type = tarfile.SYMTYPE
        info.linkname = "manifest.json"
        tf.addfile(info)
    with pytest.raises(ValueError, match="unsafe archive member"):
        safe_extract(archive, tmp_path / "out")


def test_bundle_file_resolution_rejects_manifest_traversal(tmp_path):
    with pytest.raises(ValueError, match="unsafe archive member"):
        resolve_bundle_file(tmp_path, "../platform.tar")


def test_verify_checksums_detects_tampering(tmp_path):
    payload = tmp_path / "platform.tar"
    payload.write_bytes(b"original")
    digest = hashlib.sha256(payload.read_bytes()).hexdigest()
    (tmp_path / "checksums.sha256").write_text(f"{digest}  platform.tar\n")
    verify_checksums(tmp_path)
    payload.write_bytes(b"tampered")
    with pytest.raises(ValueError, match="checksum mismatch"):
        verify_checksums(tmp_path)


def test_checksums_cover_every_bundle_file(tmp_path):
    (tmp_path / "manifest.json").write_text("{}", encoding="utf-8")
    images = tmp_path / "images"
    images.mkdir()
    (images / "platform.tar").write_bytes(b"platform")
    write_checksums(tmp_path)
    verify_checksums(tmp_path)

    (tmp_path / "unlisted.txt").write_text("not verified", encoding="utf-8")
    with pytest.raises(ValueError, match="unlisted"):
        verify_checksums(tmp_path)


@pytest.mark.parametrize("machine", ["x86_64", "AMD64", "amd64"])
def test_host_platform_accepts_linux_amd64(machine):
    validate_host_platform("Linux", machine)


@pytest.mark.parametrize(
    ("system", "machine"),
    [("Darwin", "x86_64"), ("Linux", "aarch64")],
)
def test_host_platform_rejects_unsupported_targets(system, machine):
    with pytest.raises(RuntimeError, match="Linux amd64"):
        validate_host_platform(system, machine)


@pytest.mark.parametrize(
    ("selection", "expected"),
    [
        ("platform", ("platform",)),
        ("scenarios", ("scenarios",)),
        ("all", ("platform", "scenarios")),
    ],
)
def test_image_groups_are_independently_selectable(selection, expected):
    assert image_groups(selection) == expected
    with pytest.raises(ValueError, match="IMAGES"):
        image_groups("unknown")


def test_compose_up_is_strictly_offline(tmp_path):
    runtime = tmp_path / "runtime"
    env_file = tmp_path / "target.env"
    command = compose_up_command(runtime, env_file, "offline-test")
    assert command == [
        "docker",
        "compose",
        "--project-name",
        "offline-test",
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


def test_runtime_copy_uses_allowlist_and_excludes_secrets(tmp_path):
    source = tmp_path / "source"
    destination = tmp_path / "runtime"
    for relative in (
        "deploy/offline/Makefile",
        "deploy/offline/README.md",
        "deploy/offline/.env.example",
        "campaigns/scenarios/test-one/sysbox/field.sysbox.hcl",
    ):
        path = source / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(relative, encoding="utf-8")
    for name in ("verify.sh", "load.sh", "up.sh", "down.sh", "status.sh", "health.sh", "logs.sh", "publish.sh", "publish_scenarios.py"):
        path = source / "deploy/offline/tools" / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(name, encoding="utf-8")
    for relative in (
        "deploy/cyberfield/prometheus.yml",
        "deploy/sysbox/sysbox.yaml",
        "deploy/tetragon/tracingpolicy.yaml",
        "deploy/grafana/provisioning/datasources/loki.yaml",
    ):
        path = source / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(relative, encoding="utf-8")
    for relative in (".env", ".env.dsh", ".cyberfield/data", ".sysbox/key"):
        path = source / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("secret", encoding="utf-8")

    copied = copy_bundle_tree(source, destination)

    assert (destination / "Makefile").is_file()
    assert (destination / "platform.env.example").is_file()
    assert (destination / "scenarios/test-one/sysbox/field.sysbox.hcl").is_file()
    assert not (destination / ".env").exists()
    assert not (destination / ".env.dsh").exists()
    assert not (destination / ".cyberfield").exists()
    assert not (destination / ".sysbox").exists()
    assert copied == sorted(copied)


def test_render_offline_compose_removes_build_and_rewrites_runtime_paths(tmp_path):
    config = {
        "services": {
            "cyberfieldd": {
                "build": {"context": str(tmp_path), "dockerfile": "deploy/cyberfield/Dockerfile"},
                "volumes": [
                    {"type": "bind", "source": str(tmp_path / "deploy/cyberfield/prometheus.yml"), "target": "/etc/prometheus/prometheus.yml"},
                    {"type": "volume", "source": "cyberfield-pg", "target": "/var/lib/postgresql/data"},
                ],
            },
        },
        "volumes": {"cyberfield-pg": {"name": "cyberfield_cyberfield-pg"}},
        "networks": {"default": {"name": "cyberfield_default"}},
    }
    rendered = render_offline_compose(config, tmp_path, "cyberfield")
    service = rendered["services"]["cyberfieldd"]
    assert service["image"] == "cyberfield-cyberfieldd"
    assert "build" not in service
    assert service["volumes"][0]["source"] == "./config/prometheus.yml"
    assert service["volumes"][1]["type"] == "volume"


def test_render_offline_compose_pins_sysbox_api_image(tmp_path):
    config = {"services": {"sysbox-api": {}}}
    rendered = render_offline_compose(config, tmp_path, "cyberfield", sysbox_image="sysbox:test")
    assert rendered["services"]["sysbox-api"]["image"] == "sysbox:test"


def test_bundle_copy_is_artifact_oriented(tmp_path):
    source = tmp_path / "source"
    destination = tmp_path / "bundle"
    for relative in (
        "deploy/offline/.env.example",
        "deploy/offline/Makefile",
        "deploy/offline/README.md",
        "deploy/offline/compose.yaml",
        "deploy/cyberfield/prometheus.yml",
        "deploy/sysbox/sysbox.yaml",
        "deploy/tetragon/tracingpolicy.yaml",
        "deploy/grafana/provisioning/datasources/loki.yaml",
        "campaigns/scenarios/test-one/sysbox/field.sysbox.hcl",
    ):
        path = source / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(relative, encoding="utf-8")
    for name in ("verify.sh", "load.sh", "up.sh", "down.sh", "status.sh", "health.sh", "logs.sh", "publish.sh", "publish_scenarios.py"):
        path = source / "deploy/offline/tools" / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(name, encoding="utf-8")
    copied = copy_bundle_tree(source, destination)
    assert (destination / "config/prometheus.yml").is_file()
    assert (destination / "config/sysbox.yaml").is_file()
    assert (destination / "scenarios/test-one/sysbox/field.sysbox.hcl").is_file()
    assert (destination / "Makefile").is_file()
    assert not (destination / "deploy").exists()
    assert not (destination / "scripts/offline_bundle.py").exists()
    assert copied == sorted(copied)
