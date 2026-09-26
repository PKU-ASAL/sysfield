from __future__ import annotations

from pathlib import Path

import pytest

from tests.e2e.harness.wgconf import rewrite_endpoint

WG_CONF = (
    "[Interface]\nPrivateKey = aGVsbG9oZWxsb2hlbGxvaGVsbG9oZWxsb2g=\nAddress = 100.64.0.7/32\n\n"
    "[Peer]\nPublicKey = cHVibGljcHVibGljcHVibGljcHVibGljcA==\nAllowedIPs = 10.204.5.0/24\n"
    "Endpoint = 127.0.0.1:51820\n"
)


def test_rewrite_endpoint_changes_only_host(tmp_path: Path) -> None:
    wg = tmp_path / "wg0.conf"
    wg.write_text(WG_CONF, encoding="utf-8")
    rewrite_endpoint(wg, "host.docker.internal")
    text = wg.read_text(encoding="utf-8")
    assert "Endpoint = host.docker.internal:51820" in text
    assert "AllowedIPs = 10.204.5.0/24" in text
    assert "Address = 100.64.0.7/32" in text
    assert "127.0.0.1" not in text


def test_rewrite_endpoint_requires_port(tmp_path: Path) -> None:
    wg = tmp_path / "wg0.conf"
    wg.write_text("[Interface]\n\n[Peer]\nEndpoint = 10.0.0.1\n", encoding="utf-8")
    with pytest.raises(ValueError, match="no port"):
        rewrite_endpoint(wg, "host.docker.internal")
