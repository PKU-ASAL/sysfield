"""Put the scenario revisions a campaign still needs onto a worker that has just been registered.

The control plane keeps only each revision's id and the runtime revision a worker must answer with; the bundle
files are not stored, and a worker's Sysbox cannot return what it was given. So the files come from the scenario
directories the operator names, and every one is checked twice before the worker may be activated: the bundle's
digest must equal the revision id the platform recorded, and the worker must answer with exactly the runtime
revision the platform recorded. A revision that cannot be matched stops the whole backfill: a worker missing a
scenario would take environments it cannot start.
"""
from __future__ import annotations

import base64
import hashlib
import json
import struct
from pathlib import Path
from typing import Callable
from urllib.request import Request, urlopen

import lib

TOPOLOGY_PREFIX = 'sysbox/'


def digest(files: dict[str, bytes]) -> str:
    """The platform's content address of a bundle: sorted paths, each path and each content length-prefixed."""
    h = hashlib.sha256()
    for path in sorted(files, key=lambda p: p.encode()):
        for part in (path.encode(), files[path]):
            h.update(struct.pack('>Q', len(part)))
            h.update(part)
    return 'sha256:' + h.hexdigest()


def load_bundles(directories: list[Path], warn=print) -> dict[str, dict[str, bytes]]:
    """Every readable bundle under the directories, keyed by its digest."""
    found: dict[str, dict[str, bytes]] = {}
    for root in directories:
        if not root.is_dir():
            raise ValueError(f'scenario directory does not exist: {root}')
        for path in sorted(p for p in root.iterdir() if p.is_dir() and not p.name.startswith('.')):
            try:
                files = {name: base64.b64decode(text) for name, text in lib.read_scenario_bundle(path).items()}
            except (ValueError, OSError) as error:
                warn(f'skipping {path.name}: {error}')
                continue
            found[digest(files)] = files
    return found


def topology_files(files: dict[str, bytes]) -> dict[str, str]:
    out = {}
    for path, content in files.items():
        if path.startswith(TOPOLOGY_PREFIX):
            try:
                out[path[len(TOPOLOGY_PREFIX):]] = content.decode('utf-8')
            except UnicodeDecodeError:
                raise ValueError(f'{path} is not UTF-8 text; the runtime publish API carries text only') from None
    return out


def publish_to_worker(url: str, token: str, files: dict[str, str], opener=urlopen) -> str:
    request = Request(url.rstrip('/') + '/v1/revisions', data=json.dumps({'files': files}).encode(), method='POST',
                      headers={'Authorization': 'Bearer ' + token, 'Content-Type': 'application/json'})
    with opener(request, timeout=120) as response:
        return json.load(response)['revision']


def backfill(needed: list[dict], bundles: dict[str, dict[str, bytes]], url: str, token: str,
             publish: Callable[..., str] = publish_to_worker, out=print) -> int:
    """Publish every needed revision to the worker. Nothing is published unless all of them can be matched."""
    missing = [n['revision_id'] for n in needed if n['revision_id'] not in bundles]
    if missing:
        raise ValueError('no scenario directory matches ' + ', '.join(missing) +
                         '; give the directories the campaigns were imported from (--scenarios), at the same version')
    for item in needed:
        got = publish(url, token, topology_files(bundles[item['revision_id']]))
        if got != item['runtime_revision']:
            raise ValueError(f'the worker answered a different runtime revision for {item["revision_id"]} '
                             '(the worker and the control plane disagree about the same files); not activating')
        out(f'  {item["revision_id"][:19]}… ok')
    return len(needed)
