from __future__ import annotations

from pathlib import Path
from urllib.parse import urlparse

from .api import APIClient, HTTPTransport, cookie_opener


def live_client(base_url: str, token_file: str) -> APIClient:
    """Build a bearer client for one explicitly configured live endpoint."""
    parsed = urlparse(base_url)
    if parsed.scheme not in {"http", "https"} or not parsed.netloc:
        raise ValueError("E2E_BASE_URL must be an HTTP(S) URL")
    if not token_file:
        raise ValueError("E2E_TOKEN_FILE is required")
    try:
        token = Path(token_file).read_text(encoding="utf-8").strip()
    except OSError as exc:
        raise ValueError(f"E2E_TOKEN_FILE cannot be read: {exc}") from exc
    if not token:
        raise ValueError("E2E_TOKEN_FILE contains an empty token")
    return APIClient(base_url, HTTPTransport(cookie_opener()), bearer_token=token)
