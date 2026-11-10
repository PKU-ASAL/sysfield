"""Drive the real ``./sysfield scenario import`` CLI against an isolated stack.

The import acceptance must not bypass the operator entry point. The CLI has two
credential paths (``scripts/lib.py``): a service token in ``SYSFIELD_API_TOKEN``
or an OAuth session in ``SYSFIELD_COOKIE_FILE``. The isolated stack has a mock
UAAA, not a pre-issued service token, so the harness writes the admin session it
already holds to a Netscape cookie file and hands the *file* — never a token —
to the child process. The file lives in the run's temporary artifact directory,
is mode 0600, and is deleted by the caller.

This module stays stdlib-only and pure enough to unit-test without Docker.
"""

from __future__ import annotations

import copy
import http.cookiejar
import os
import re
import subprocess
from urllib.parse import urlsplit
from pathlib import Path

from .report import sanitize

ROOT = Path(__file__).resolve().parents[3]

_IMPORT_LINE = re.compile(r"^\[导入\] .+: (?P<revision>\S+)$")


def parse_import_revision(stdout: str) -> str:
    """Return the revision from one CLI import's stdout.

    ``import_scenarios.py`` prints ``[导入] <name>: <revision>`` per bundle.
    Anything else — a dry run, a warning-only run, an unexpected format — is a
    failure rather than a silently empty revision.
    """
    revisions = [
        match.group("revision")
        for line in stdout.splitlines()
        if (match := _IMPORT_LINE.match(line.strip()))
    ]
    if len(revisions) != 1:
        raise ValueError(f"expected exactly one imported revision, got {revisions!r}")
    return revisions[0]


def write_netscape_cookie_file(jar: http.cookiejar.CookieJar, path: Path) -> Path:
    """Persist a session jar in the format ``scripts/lib.py`` loads.

    Session cookies often have ``expires is None``; ``ignore_discard`` keeps
    them. The caller owns the directory and is responsible for removing it.
    """
    output = http.cookiejar.MozillaCookieJar(str(path))
    for cookie in jar:
        output.set_cookie(copy.copy(cookie))
    output.save(ignore_discard=True, ignore_expires=True)
    os.chmod(path, 0o600)
    return path


def import_scenario_via_cli(
    api_url: str,
    bundle: Path,
    cookie_file: Path,
    *,
    root: Path = ROOT,
    timeout: float = 180.0,
) -> str:
    """Run the operator CLI once and return the published revision.

    ``SYSFIELD_API_TOKEN`` is removed from the child environment deliberately:
    an inherited service token would silently replace the session path this
    acceptance is meant to exercise.
    """
    if not cookie_file.is_file():
        raise ValueError("import acceptance requires a readable cookie file")
    environment = {key: value for key, value in os.environ.items() if key != "SYSFIELD_API_TOKEN"}
    environment["SYSFIELD_COOKIE_FILE"] = str(cookie_file)
    # The isolated stack's Origin must not come from another deployment's shell.
    parsed = urlsplit(api_url)
    environment["SYSFIELD_REQUEST_ORIGIN"] = f"{parsed.scheme}://{parsed.netloc}"
    command = [
        str(root / "sysfield"),
        "scenario",
        "import",
        "--dir",
        str(bundle),
        "--api-url",
        api_url,
    ]
    result = subprocess.run(
        command,
        cwd=root,
        env=environment,
        capture_output=True,
        text=True,
        timeout=timeout,
        check=False,
    )
    if result.returncode != 0:
        raise RuntimeError(
            "scenario import CLI failed: "
            + sanitize((result.stderr or result.stdout or "no output").strip())
        )
    return parse_import_revision(result.stdout)
