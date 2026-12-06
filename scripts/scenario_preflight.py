"""Read-only artifact checks on an explicitly identified local Sysbox host.

The inventory is bound to exact HCL bytes. This does not evaluate HCL or prove
remote-agent readiness; no pull, build, container creation or Apply is issued.
"""
from __future__ import annotations

import hashlib
import json
import os
from pathlib import Path
import re
import stat
import platform
import sys
import subprocess
import shutil
import xml.etree.ElementTree as ET

CATALOG = Path(__file__).with_name('scenario-requirements.json')


SCENARIOS_ROOT = CATALOG.parents[1] / 'campaigns' / 'scenarios'
TIERS = ('test', 'prod', 'archive')


def scenario_key(bundle: Path) -> str:
    """The catalog key of a bundle: its tier-relative path, e.g. prod/L1-struts2."""
    resolved = bundle.resolve()
    for tier in TIERS:
        root = (SCENARIOS_ROOT / tier).resolve()
        try:
            relative = resolved.relative_to(root)
        except ValueError:
            continue
        return f'{tier}/{relative.as_posix()}'
    raise ValueError(f'{bundle.name}: bundle is not under campaigns/scenarios/{{test,prod,archive}}')


def catalog_tiers(catalog: dict) -> dict[str, str]:
    """Map each catalog key to its tier, rejecting keys that are not tier-relative."""
    tiers = {}
    for key in catalog:
        tier, _, name = key.partition('/')
        if tier not in TIERS or not name or '/' in name:
            raise ValueError(f'artifact inventory key must be <tier>/<bundle>: {key}')
        tiers[key] = tier
    return tiers


def load_catalog() -> dict:
    """Supplement public inventory with explicitly local-only scenario entries.

    A private inventory may add absent scenarios but must never override a
    reviewed public pin, including a byte-identical accidental duplicate.
    """
    catalog = json.loads(CATALOG.read_text(encoding='utf-8'))
    if not isinstance(catalog, dict):
        raise ValueError('artifact inventory must be an object')
    local = CATALOG.with_suffix('.local.json')
    if local.exists():
        extra = json.loads(local.read_text(encoding='utf-8'))
        if not isinstance(extra, dict):
            raise ValueError('local artifact inventory must be an object')
        if set(extra) & set(catalog):
            raise ValueError('local artifact inventory must not override public entries')
        catalog.update(extra)
    return catalog


def requirements(bundle: Path) -> dict:
    catalog = load_catalog()
    key = scenario_key(bundle)
    if key.startswith('archive/'):
        raise ValueError(f'{key}: archived bundles have no artifact inventory and are not preflighted')
    plan = catalog.get(key)
    if plan is None:
        raise ValueError(f'{key}: missing reviewed artifact inventory')
    actual = {p.relative_to(bundle).as_posix(): hashlib.sha256(p.read_bytes()).hexdigest()
              for p in sorted((bundle / 'sysbox').rglob('*.hcl'))}
    if actual != plan['hcl_sha256']:
        raise ValueError(f'{key}: HCL changed; review and update artifact inventory before deployment')
    return plan


def docker_json(*args: str):
    try:
        result = subprocess.run(['docker', *args], capture_output=True, text=True, timeout=30, check=True)
        return json.loads(result.stdout)
    except (OSError, subprocess.SubprocessError, ValueError):
        # Docker stderr can contain registry/proxy credentials; do not expose it.
        raise ValueError('Docker inspection failed; check target daemon and cached images') from None


def check_host() -> None:
    if os.environ.get('SYSFIELD_PREFLIGHT_HOST') != 'local':
        raise ValueError('set SYSFIELD_PREFLIGHT_HOST=local only on the target Sysbox runtime host and artifact namespace')
    endpoint = os.environ.get('DOCKER_HOST', '')
    if os.environ.get('DOCKER_CONTEXT') or not endpoint:
        contexts = docker_json('context', 'inspect')
        endpoint = contexts[0]['Endpoints']['docker']['Host']
    if not endpoint.startswith('unix:///'):
        raise ValueError('Docker preflight requires the target local Unix socket; remote contexts are not supported')
    info = docker_json('info', '--format', '{{json .}}')
    if info.get('OSType') != 'linux':
        raise ValueError('Docker runtime must use Linux containers')


def check_image(item: dict) -> dict:
    source = item['source']
    if not re.fullmatch(r'[a-z0-9][a-zA-Z0-9._/:@-]*', source):
        raise ValueError('invalid image reference in artifact inventory')
    images = docker_json('image', 'inspect', source)
    if len(images) != 1:
        raise ValueError('Docker image missing or ambiguous')
    image = images[0]
    if image.get('Architecture') != item['architecture']:
        raise ValueError(f'image architecture mismatch: {source}')
    reference_pinned = '@sha256:' in source
    expected = item.get('sha256', '').lower().removeprefix('sha256:')
    if expected:
        # Match Sysbox's immutable identities across Docker 20.10 and 29.
        candidates = {image.get('Id', '').lower()}
        for ref in image.get('RepoDigests') or []:
            if '@' in ref:
                digest = ref.rsplit('@', 1)[1].lower().removeprefix('sha256:')
                candidates.add('sha256:' + digest)
        if not re.fullmatch(r'[a-f0-9]{64}', expected) or 'sha256:' + expected not in candidates:
            raise ValueError(f'image digest mismatch: {source}')
    pinned = reference_pinned or bool(expected)
    if reference_pinned and source not in image.get('RepoDigests', []):
        raise ValueError(f'image digest mismatch: {source}')
    return {'source': source, 'pinned': pinned, 'image_id': image.get('Id', '')}


def check_file(item: dict) -> None:
    source = item['source']
    expected = item['sha256']
    if not re.fullmatch(r'[a-f0-9]{64}', expected):
        raise ValueError('artifact requires a SHA-256 digest')
    try:
        if source.startswith(('http://', 'https://')):
            # Kill the reader at the deadline even if the peer trickles bytes
            # forever or DNS/open/read is blocked. No artifact is written.
            result = subprocess.run(
                [sys.executable, '-c', HTTP_HASH, source],
                capture_output=True, text=True, timeout=120, check=True,
            )
            actual = result.stdout.strip()
        else:
            path = Path(source)
            if not path.is_absolute() or not path.is_file():
                raise ValueError('VM artifact missing or not a regular absolute file')
            digest = hashlib.sha256()
            with path.open('rb') as stream:
                while chunk := stream.read(1024 * 1024):
                    digest.update(chunk)
            actual = digest.hexdigest()
    except (OSError, ValueError, subprocess.SubprocessError):
        raise ValueError('VM artifact unavailable or verification timed out') from None
    if actual != expected:
        raise ValueError('VM artifact SHA-256 mismatch')


HTTP_HASH = """
import hashlib, sys, urllib.request
h = hashlib.sha256()
with urllib.request.urlopen(sys.argv[1], timeout=15) as stream:
    while chunk := stream.read(1024 * 1024):
        h.update(chunk)
print(h.hexdigest())
"""


def check_libvirt() -> None:
    if not shutil.which('virsh') or not shutil.which('qemu-img'):
        raise ValueError('libvirt preflight requires virsh and qemu-img')
    try:
        result = subprocess.run(['virsh', '--connect', 'qemu:///system', 'capabilities'], capture_output=True, text=True, timeout=30, check=True)
        capabilities = ET.fromstring(result.stdout)
        if not any(domain.get('type') == 'kvm' for domain in capabilities.findall('.//guest/arch/domain')):
            raise ValueError('libvirt does not advertise KVM')
    except (OSError, subprocess.SubprocessError, ET.ParseError):
        raise ValueError('local libvirt inspection failed') from None


def check_vm(architecture: str = 'amd64', backend: str = 'firecracker') -> None:
    host = {'x86_64': 'amd64', 'aarch64': 'arm64'}.get(platform.machine(), platform.machine())
    if architecture != host:
        raise ValueError('VM artifact architecture does not match runtime host')
    kvm = Path('/dev/kvm')
    if not kvm.exists() or not stat.S_ISCHR(kvm.stat().st_mode) or not os.access(kvm, os.R_OK | os.W_OK):
        raise ValueError('VM host requires readable/writable /dev/kvm character device')
    if backend == 'libvirt':
        check_libvirt()
        return
    if backend != 'firecracker':
        raise ValueError('unsupported VM backend')
    binary = Path(os.environ.get('SYSBOX_FIRECRACKER_BINARY', ''))
    if not binary.is_file() or not os.access(binary, os.X_OK):
        raise ValueError('SYSBOX_FIRECRACKER_BINARY must identify the target executable')


def preflight(bundle: Path) -> dict:
    plan = requirements(bundle)
    check_host()
    for architecture, backend in {(item['architecture'], item.get('backend', 'firecracker')) for item in plan['files']}:
        check_vm(architecture, backend)
    failures = []
    images = []
    for item in plan['images']:
        try:
            images.append(check_image(item))
        except ValueError as error:
            failures.append(f'{item["resource"]}: {error}')
    for item in plan['files']:
        try:
            check_file(item)
        except ValueError as error:
            failures.append(f'{item["resource"]}: {error}')
    if failures:
        raise ValueError(f'{bundle.name}: preflight failed\n' + '\n'.join(failures))
    report = {'bundle': bundle.name, 'scope': 'operator-declared-local-runtime-host',
              'images': images, 'verified_files': len(plan['files']),
              'reproducible_images': all(image['pinned'] for image in images)}
    print(json.dumps(report, ensure_ascii=False), flush=True)
    if not report['reproducible_images']:
        print('[preflight] tag-only images verified in cache; not digest-pinned or reproducible', flush=True)
    return report
