"""Read-only artifact and identity preflight for isolated worker VM experiments.

This does not boot guests, configure networking, inspect guest secrets, or prove
Docker/Sysbox/WireGuard/Tetragon readiness. No subprocesses are executed.
"""
from __future__ import annotations

import argparse
import hashlib
import ipaddress
import json
import os
from pathlib import Path
import re
import stat


def fields(value, expected):
    if not isinstance(value, dict) or set(value) != set(expected):
        raise ValueError('missing or unsupported configuration fields')


def identifier(value):
    if not isinstance(value, str) or not re.fullmatch(r'[a-z][a-z0-9-]{0,47}', value):
        raise ValueError('invalid run or worker identifier')
    return value


def artifact(value):
    fields(value, ('path', 'sha256'))
    path, expected = value['path'], value['sha256']
    if not isinstance(path, str) or not Path(path).is_absolute():
        raise ValueError('artifact requires an absolute path')
    if not isinstance(expected, str) or not re.fullmatch('[0-9a-f]{64}', expected):
        raise ValueError('artifact requires a lowercase SHA-256')
    # Resolve every component without accepting links, including parent links.
    candidate = Path(path)
    for component in (*reversed(candidate.parents), candidate):
        if component.is_symlink():
            raise ValueError('symlink artifacts are not allowed')
    fd = os.open(candidate, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, 'rb') as stream:
        before = os.fstat(stream.fileno())
        if not stat.S_ISREG(before.st_mode) or before.st_size == 0:
            raise ValueError('artifact must be a nonempty regular file')
        digest = hashlib.file_digest(stream, 'sha256').hexdigest()
        after = os.fstat(stream.fileno())
    if (before.st_size, before.st_mtime_ns, before.st_ctime_ns) != (after.st_size, after.st_mtime_ns, after.st_ctime_ns):
        raise ValueError('artifact changed while checking')
    if digest != expected:
        raise ValueError('artifact checksum mismatch')
    return {'path': str(candidate), 'sha256': digest, 'bytes': before.st_size}


def inspect(config):
    fields(config, ('schema_version', 'run_id', 'artifacts', 'workers'))
    if type(config['schema_version']) is not int or config['schema_version'] != 1:
        raise ValueError('unsupported schema version')
    run_id = identifier(config['run_id'])
    fields(config['artifacts'], ('firecracker', 'kernel', 'rootfs'))
    workers = config['workers']
    if not isinstance(workers, list) or not 1 <= len(workers) <= 2:
        raise ValueError('expected one or two isolated workers')
    seen = {key: set() for key in ('id', 'address', 'mac')}
    result = []
    for worker in workers:
        fields(worker, ('id', 'address', 'mac', 'vcpu', 'memory_mib'))
        identifier(worker['id'])
        if not isinstance(worker['address'], str):
            raise ValueError('invalid worker address')
        address = ipaddress.IPv4Address(worker['address'])
        if address.is_multicast or address.is_loopback or address.is_unspecified or address.is_link_local:
            raise ValueError('worker address is not unicast')
        mac = worker['mac']
        if not isinstance(mac, str) or not re.fullmatch(r'02(:[0-9a-f]{2}){5}', mac):
            raise ValueError('expected a locally administered unicast MAC')
        for key in seen:
            if worker[key] in seen[key]:
                raise ValueError('duplicate worker identity')
            seen[key].add(worker[key])
        for key, minimum, maximum in [('vcpu', 1, 32), ('memory_mib', 1024, 131072)]:
            if type(worker[key]) is not int or not minimum <= worker[key] <= maximum:
                raise ValueError('invalid worker resource budget')
        result.append(dict(worker))
    artifacts = {key: artifact(value) for key, value in config['artifacts'].items()}
    return {'schema_version': 1, 'run_id': run_id, 'status': 'artifacts_verified',
            'runtime_verified': False, 'artifacts': artifacts, 'workers': result,
            'pending': ['isolated_host_ownership', 'guest_kernel_capabilities',
                        'independent_writable_root_disks', 'dedicated_observation_disks',
                        'fresh_service_identities', 'network_reachability',
                        'single_worker_readiness', 'two_worker_acceptance']}


def unique_object(pairs):
    out = {}
    for key, value in pairs:
        if key in out:
            raise ValueError('duplicate JSON key')
        out[key] = value
    return out


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--config', type=Path, required=True)
    args = parser.parse_args()
    try:
        raw = args.config.read_bytes()
        if len(raw) > 65536:
            raise ValueError('configuration too large')
        config = json.loads(raw, object_pairs_hook=unique_object)
        print(json.dumps(inspect(config), ensure_ascii=False, indent=2))
        return 0
    except (ValueError, OSError):
        # Do not echo malformed input, arbitrary configuration values or secrets.
        print(json.dumps({'status': 'rejected', 'runtime_verified': False,
                          'error': 'configuration or artifact validation failed'}))
        return 2


if __name__ == '__main__':
    raise SystemExit(main())
