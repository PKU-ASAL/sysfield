from __future__ import annotations

import json
from pathlib import Path

import pytest

from tests.e2e.harness.api import APIClient, Response
from tests.e2e.harness.live import live_client


class RecordingTransport:
    def __init__(self) -> None:
        self.requests: list[tuple[str, str, dict, bytes | None]] = []

    def request(self, method: str, url: str, headers, body: bytes | None) -> Response:
        self.requests.append((method, url, dict(headers), body))
        return Response(200, {"Content-Type": "application/json"}, json.dumps({}).encode())


def test_bearer_client_sends_token_without_browser_headers() -> None:
    transport = RecordingTransport()
    client = APIClient("https://example.test", transport, bearer_token="cf_" + "A" * 43)

    client.post("/v1/campaigns", {"campaign_id": "e2e-run"})

    headers = transport.requests[0][2]
    assert headers["Authorization"] == "Bearer cf_" + "A" * 43
    assert "Origin" not in headers
    assert "X-CSRF-Token" not in headers


def test_live_client_reads_token_file(tmp_path: Path) -> None:
    token = "cf_" + "B" * 43
    token_file = tmp_path / "token"
    token_file.write_text(token + "\n", encoding="utf-8")

    client = live_client("https://example.test", str(token_file))
    assert isinstance(client, APIClient)
    assert client.bearer_token == token


@pytest.mark.parametrize(
    "base_url, token_text, message",
    [
        ("", "cf_" + "A" * 43, "E2E_BASE_URL"),
        ("ftp://example.test", "cf_" + "A" * 43, "HTTP"),
        ("https://example.test", "", "token"),
    ],
)
def test_live_client_rejects_invalid_configuration(
    tmp_path: Path, base_url: str, token_text: str, message: str
) -> None:
    token_file = tmp_path / "token"
    token_file.write_text(token_text, encoding="utf-8")
    with pytest.raises(ValueError, match=message):
        live_client(base_url, str(token_file))
