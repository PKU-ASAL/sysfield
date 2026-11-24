#!/usr/bin/env python3
"""Pack what a worker host needs from this repository into one archive.

A worker runs the setup tool, the worker stack and their configuration. It does
not need the control plane's stack definition, source, scenarios or tests, and
must never receive an environment file. The archive is reproducible so its
digest can be recorded alongside the release images.
"""
from __future__ import annotations

import argparse
import gzip
import io
import json
import tarfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
# Files, flat `*.py` directories and whole trees, relative to the repository root.
FILES = ('sysfield',)
PYTHON_DIRECTORIES = ('scripts',)
TREES = ('deploy/worker', 'deploy/config/sysbox', 'deploy/config/tetragon')


RELEASE_NAME = 'release.json'
RELEASE_SCHEMA = 'sysfield.worker-release.v1'


def release_manifest(*, control_url: str, backend_image: str, sysbox_image: str, observation_image: str,
                     release: str = 'unknown') -> dict:
    """What the control plane already knows and an operator would otherwise type on every worker. Never a secret."""
    for key, value in (('control_url', control_url), ('backend_image', backend_image),
                       ('sysbox_image', sysbox_image), ('observation_image', observation_image)):
        if not value or any(ch.isspace() for ch in value):
            raise ValueError(f'{key} must be a non-empty value without whitespace')
    if not control_url.startswith(('http://', 'https://')):
        raise ValueError('control_url must be an http(s) URL of the control plane gateway')
    return {'schema': RELEASE_SCHEMA, 'release': release, 'control_url': control_url.rstrip('/'),
            'images': {'backend': backend_image, 'sysbox': sysbox_image, 'observation_source': observation_image}}


def members() -> list[Path]:
    found = [ROOT / name for name in FILES]
    for name in PYTHON_DIRECTORIES:
        found += sorted((ROOT / name).glob('*.py'))
    for name in TREES:
        found += sorted(path for path in (ROOT / name).rglob('*')
                        if path.is_file() and '__pycache__' not in path.parts and not path.name.startswith('.env'))
    if any(path.is_symlink() or not path.is_file() for path in found):
        raise ValueError('worker bundle members must be regular files')
    return found


def build(release: dict | None = None) -> bytes:
    raw = io.BytesIO()
    with tarfile.open(fileobj=raw, mode='w') as archive:
        for path in members():
            info = tarfile.TarInfo(str(path.relative_to(ROOT)))
            data = path.read_bytes()
            info.size, info.mtime, info.uid, info.gid = len(data), 0, 0, 0
            info.mode = 0o755 if path.stat().st_mode & 0o100 else 0o644
            archive.addfile(info, io.BytesIO(data))
        if release is not None:
            data = (json.dumps(release, indent=2, sort_keys=True) + '\n').encode()
            info = tarfile.TarInfo(RELEASE_NAME)
            info.size, info.mtime, info.uid, info.gid, info.mode = len(data), 0, 0, 0, 0o644
            archive.addfile(info, io.BytesIO(data))
    packed = io.BytesIO()
    with gzip.GzipFile(fileobj=packed, mode='wb', mtime=0) as stream:
        stream.write(raw.getvalue())
    return packed.getvalue()


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output', type=Path, required=True, help='archive to create; must not exist')
    args = parser.parse_args()
    with open(args.output, 'xb') as stream:
        stream.write(build())
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
