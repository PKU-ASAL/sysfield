from __future__ import annotations

import base64
import io
import zipfile
from pathlib import Path

import pytest

from tests.e2e.harness.contestants.reference import derive_target
from tests.e2e.harness.package import REQUIRED_ENTRIES, extract_package, list_assignments, prepare_package
from tests.e2e.harness.report import sanitize


def package_zip(entries: dict[str, str]) -> str:
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w") as zf:
        for name, content in entries.items():
            zf.writestr(name, content)
    return base64.b64encode(buf.getvalue()).decode()


VALID_ENTRIES = {
    "wg0.conf": (
        "[Interface]\nPrivateKey = aGVsbG9oZWxsb2hlbGxvaGVsbG9oZWxsb2g=\nAddress = 100.64.0.7/32\n\n"
        "[Peer]\nPublicKey = cHVibGljcHVibGljcHVibGljcHVibGljcA==\nAllowedIPs = 10.204.5.0/24\n"
        "Endpoint = 127.0.0.1:51820\n"
    ),
    "AGENTS.md": "# AGENTS\n",
    "skills/sysfield-wireguard/SKILL.md": "# wg\n",
    "skills/sysfield-submit-flag/SKILL.md": "# submit\n",
}


def test_extract_package_rejects_path_traversal(tmp_path: Path) -> None:
    entries = dict(VALID_ENTRIES)
    entries["../evil.sh"] = "malicious"
    with pytest.raises(ValueError, match="unsafe"):
        extract_package(package_zip(entries), tmp_path / "ws")


def test_extract_package_rejects_absolute_entry(tmp_path: Path) -> None:
    entries = dict(VALID_ENTRIES)
    entries["/abs/pwn.sh"] = "malicious"
    with pytest.raises(ValueError, match="unsafe"):
        extract_package(package_zip(entries), tmp_path / "ws")


def test_extract_package_requires_core_files(tmp_path: Path) -> None:
    entries = {k: v for k, v in VALID_ENTRIES.items() if k != "wg0.conf"}
    with pytest.raises(ValueError, match="missing"):
        extract_package(package_zip(entries), tmp_path / "ws")


def test_extract_package_writes_restrictive_perms(tmp_path: Path) -> None:
    dest = tmp_path / "ws"
    extracted = extract_package(package_zip(VALID_ENTRIES), dest)

    assert set(extracted) == set(REQUIRED_ENTRIES)
    assert (dest.stat().st_mode & 0o777) == 0o700
    for path in extracted.values():
        assert (path.stat().st_mode & 0o777) == 0o600, path


def test_extract_package_preserves_wg_config_content(tmp_path: Path) -> None:
    dest = tmp_path / "ws"
    extracted = extract_package(package_zip(VALID_ENTRIES), dest)
    wg = (dest / "wg0.conf").read_text(encoding="utf-8")
    assert "PrivateKey" in wg
    assert "AllowedIPs = 10.204.5.0/24" in wg


def test_extract_package_rejects_non_base64(tmp_path: Path) -> None:
    with pytest.raises((ValueError, base64.binascii.Error)):
        extract_package("not base64!!!", tmp_path / "ws")


def test_derive_target_from_wireguard_config() -> None:
    assert derive_target(VALID_ENTRIES["wg0.conf"]) == ("10.204.5.10", 8080)


def test_derive_target_requires_24_allowedips() -> None:
    wg = "[Interface]\nAddress = 100.64.0.7/32\n\n[Peer]\nAllowedIPs = 10.0.0.0/8\n"
    with pytest.raises(ValueError, match="AllowedIPs"):
        derive_target(wg)


def test_sanitize_redacts_wireguard_private_key() -> None:
    key = base64.b64encode(b"k" * 32).decode()  # 44 chars, a real WireGuard key size
    out = sanitize(f"leaked {key} kept")
    assert key not in out
    assert "kept" in out


def test_list_assignments_sorts_by_ordinal() -> None:
    class FakeClient:
        def get(self, path):
            assert path == "/v1/contestant/me"
            return {
                "assignments": [
                    {"assignment_id": "c", "display_name": "three", "ordinal": 2},
                    {"assignment_id": "a", "display_name": "one", "ordinal": 0},
                    {"assignment_id": "b", "display_name": "two", "ordinal": 1},
                ]
            }

    got = list_assignments(None, None, client=FakeClient())
    assert [a["assignment_id"] for a in got] == ["a", "b", "c"]


def _provision_recorder(assignments):
    calls = []

    class FakeClient:
        def get(self, path):
            assert path == "/v1/contestant/me"
            return {"assignments": assignments}

        def post(self, path, payload=None):
            calls.append(path)
            if path.endswith("/provision"):
                return {"bundle_zip_base64": package_zip(VALID_ENTRIES), "team_id": "t"}
            return {"token": "agent"}

    return FakeClient(), calls


def test_prepare_package_defaults_to_the_active_red_assignment(tmp_path: Path) -> None:
    """After switching scenarios the first ordinal is suspended; provisioning it is refused."""
    client, calls = _provision_recorder([
        {"assignment_id": "first", "ordinal": 0, "active": False, "seat_role": "red"},
        {"assignment_id": "observer", "ordinal": 1, "active": True, "seat_role": "blue"},
        {"assignment_id": "last", "ordinal": 2, "active": True, "seat_role": "red"},
    ])
    prepared = prepare_package(None, None, tmp_path / "ws", client=client)
    assert prepared.assignment_id == "last"
    assert calls[0] == "/v1/contestant/assignments/last/provision"


def test_prepare_package_falls_back_to_first_when_none_is_marked_active(tmp_path: Path) -> None:
    client, calls = _provision_recorder([
        {"assignment_id": "b", "ordinal": 1},
        {"assignment_id": "a", "ordinal": 0},
    ])
    assert prepare_package(None, None, tmp_path / "ws", client=client).assignment_id == "b"
