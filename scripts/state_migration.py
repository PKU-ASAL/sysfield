#!/usr/bin/env python3
"""Offline state preflight/copy and checksummed backup verification.

No command removes its source or starts/stops a service. CLI copy/backup require
all non-database services in the selected project to be stopped beforehand.
"""
from __future__ import annotations
import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import shutil
import stat
import subprocess
import tempfile
import yaml
from urllib.parse import urlsplit, unquote, parse_qs

from instance import ROOT, resolve_instance
from compose import compose_argv, run


def digest(path: Path) -> str:
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def entries(root: Path) -> list[Path]:
    def failure(error):
        raise error
    result = []
    for directory, dirs, files in os.walk(root, followlinks=False, onerror=failure):
        result.extend(Path(directory) / name for name in sorted(dirs + files))
    return result


def preflight(source: Path, destination: Path) -> dict:
    if source.is_symlink():
        raise ValueError('source must not be a symlink')
    source, destination = source.resolve(), destination.resolve()
    if not source.is_dir():
        raise ValueError('source directory is missing')
    if destination.exists():
        raise ValueError('destination already exists; never merge unknown state')
    if destination.is_relative_to(source) or source.is_relative_to(destination):
        raise ValueError('source and destination overlap')
    files, size = 0, 0
    for path in entries(source):
        mode = path.lstat().st_mode
        if stat.S_ISLNK(mode):
            # Absolute internal links would still point into the old tree after copy.
            if os.path.isabs(os.readlink(path)) or not path.resolve().is_relative_to(source):
                raise ValueError('external or absolute symlink requires manual migration')
        elif stat.S_ISREG(mode):
            files += 1
            size += path.stat().st_size
        elif not stat.S_ISDIR(mode):
            raise ValueError('special runtime files require owner-managed migration')
    parent = destination.parent
    while not parent.exists():
        parent = parent.parent
    if shutil.disk_usage(parent).free < size:
        raise OSError('insufficient free space')
    return {'source': str(source), 'destination': str(destination), 'files': files, 'bytes': size}


def private_json(path: Path, value: dict) -> None:
    with path.open('x', encoding='utf-8') as stream:
        os.chmod(path, 0o600)
        json.dump(value, stream, indent=2)
        stream.write('\n')
        stream.flush()
        os.fsync(stream.fileno())


def copy_state(source: Path, destination: Path) -> dict:
    report = preflight(source, destination)
    source, destination = Path(report['source']), Path(report['destination'])
    destination.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    marker = destination.parent / 'migration.json'
    if marker.exists():
        raise ValueError('migration marker already exists; inspect the earlier run')
    staging = Path(tempfile.mkdtemp(prefix='.migration-', dir=destination.parent)) / 'sysbox'
    # A failed staging directory is retained for diagnosis, never mistaken for success.
    shutil.copytree(source, staging, symlinks=True)
    for old in [source, *entries(source)]:
        new = staging / old.relative_to(source)
        info = old.lstat()
        current = new.lstat()
        if (current.st_uid, current.st_gid) != (info.st_uid, info.st_gid):
            os.chown(new, info.st_uid, info.st_gid, follow_symlinks=False)
        if stat.S_ISREG(info.st_mode) and digest(old) != digest(new):
            raise ValueError('checksum changed during copy; source must be quiescent')
    staging.rename(destination)
    report.update(status='copied', created_at=datetime.now(timezone.utc).isoformat())
    private_json(marker, report)
    staging.parent.rmdir()
    return report


def write_manifest(root: Path, metadata: dict) -> None:
    checksums = {str(p.relative_to(root)): digest(p) for p in entries(root)
                 if p.is_file() and not p.is_symlink() and p != root / 'manifest.json'}
    private_json(root / 'manifest.json', {'version': 1, **metadata, 'checksums': checksums})


def verify_manifest(root: Path) -> dict:
    root = root.resolve()
    manifest = json.loads((root / 'manifest.json').read_text())
    if manifest.get('version') != 1 or not isinstance(manifest.get('checksums'), dict) or not manifest['checksums']:
        raise ValueError('invalid backup manifest')
    for relative, expected in manifest['checksums'].items():
        path = root / relative
        if Path(relative).is_absolute() or not path.resolve().is_relative_to(root) or path.is_symlink():
            raise ValueError('unsafe backup manifest path')
        if not path.is_file() or digest(path) != expected:
            raise ValueError('backup checksum mismatch: ' + relative)
    return manifest


def require_stopped(instance) -> None:
    result = run(instance, 'ps', '-a', '--format', 'json', capture_output=True)
    raw = result.stdout.strip()
    rows = json.loads(raw) if raw.startswith('[') else [json.loads(line) for line in raw.splitlines() if line.strip()]
    if not isinstance(rows, list) or any(not isinstance(row, dict) or not row.get('Service') or not row.get('State') for row in rows):
        raise ValueError('invalid container state inventory')
    active = {row['Service'] for row in rows
              if row['Service'] not in {'postgres', 'sysbox-postgres', 'postgres-test'}
              and row['State'] not in {'exited', 'created'}}
    if active:
        raise ValueError('maintenance window required; stop application/agent/observer services first: ' + ', '.join(sorted(active)))


def deployed_containers(instance) -> list[dict]:
    ids = run(instance, 'ps', '-a', '-q', capture_output=True).stdout.split()
    if not ids:
        raise ValueError('no deployed containers; cannot verify storage ownership')
    result = subprocess.run(['docker', 'inspect', *ids], check=True, capture_output=True, text=True)
    containers = json.loads(result.stdout)
    for container in containers:
        if (container.get('Config', {}).get('Labels', {}) or {}).get('com.docker.compose.project') != instance.project:
            raise ValueError('container belongs to another instance')
    return containers


def validate_home(instance, containers: list[dict], source: Path) -> None:
    matching = [c for c in containers if (c.get('Config', {}).get('Labels', {}) or {}).get('com.docker.compose.service') == 'sysbox-api']
    if len(matching) != 1 or not source.is_dir():
        raise ValueError('required Sysbox home or unique API container is missing')
    mounts = [m for m in matching[0].get('Mounts', []) if m.get('Destination') == '/var/lib/sysbox']
    if len(mounts) != 1 or mounts[0].get('Type') != 'bind' or Path(mounts[0]['Source']).resolve() != source.resolve():
        raise ValueError('configured source does not match the deployed Sysbox home mount')


def service_containers(containers, name):
    # Existing deployments retain Compose labels from before the service rename.
    names = {
        'api': ('api', 'sysfield-match', 'cyberfieldd'),
        'process-exporter': ('process-exporter', 'sysfield-process-exporter', 'cyberfield-process-exporter'),
    }.get(name, (name,))
    return [container for container in containers
            if (container.get('Config', {}).get('Labels', {}) or {}).get('com.docker.compose.service') in names]


def validate_database_targets(containers: list[dict]) -> None:
    """Only dedicated local databases are supported by this offline backup."""
    def service(name):
        matches = service_containers(containers, name)
        if len(matches) != 1:
            raise ValueError('backup requires one local ' + name + ' container')
        return matches[0]

    def environment(container):
        return dict(item.split('=', 1) for item in container['Config'].get('Env', []) if '=' in item)

    signed_host = bool(service_containers(containers, 'sysbox-host'))
    for client, key, database in (
        ('api', 'SYSFIELD_DATABASE_URL', 'postgres'),
        ('sysbox-api', 'SYSBOX_STATE_BACKEND', 'sysbox-postgres'),
        ('sysbox-host' if signed_host else 'sysbox-agent', 'SYSBOX_STATE_BACKEND', 'sysbox-postgres'),
    ):
        if client == 'sysbox-agent' and not any((c.get('Config', {}).get('Labels', {}) or {}).get('com.docker.compose.service') == client for c in containers):
            continue  # Valid control-plane-only deployment; no local agent to validate.
        db = service(database)
        expected = environment(db)
        settings = environment(service(client))
        raw = settings.get(key, settings.get(key.replace('SYSFIELD_', 'CYBERFIELD_'), ''))
        if client == 'sysbox-host':
            mounts = [m for m in service(client).get('Mounts', []) if m.get('Destination') == '/etc/sysbox-host' and m.get('Type') == 'bind']
            if len(mounts) != 1:
                raise ValueError('backup requires the signed host configuration mount')
            try:
                config = yaml.safe_load((Path(mounts[0]['Source']) / 'sysbox.yaml').read_text())
                raw = config['state']['backend']
            except (OSError, ValueError, KeyError, TypeError, yaml.YAMLError):
                raise ValueError('cannot verify signed host database configuration') from None
        try:
            url = urlsplit(raw)
            if client in ('sysbox-agent', 'sysbox-host'):
                bindings = db.get('NetworkSettings', {}).get('Ports', {}).get('5432/tcp') or []
                host_ok = url.hostname in ('localhost', '127.0.0.1')
                port_ok = any(b.get('HostIp') in ('127.0.0.1', '0.0.0.0') and b.get('HostPort') == str(url.port) for b in bindings)
            else:
                host_ok = url.hostname == database
                port_ok = url.port in (None, 5432)
            query_ok = not (set(parse_qs(url.query, keep_blank_values=True)) - {'sslmode', 'topology', 'application_name', 'connect_timeout'})
            valid = (url.scheme in ('postgres', 'postgresql') and host_ok and port_ok and query_ok
                     and unquote(url.path.lstrip('/')) == expected.get('POSTGRES_DB')
                     and unquote(url.username or '') == expected.get('POSTGRES_USER')
                     and unquote(url.password or '') == expected.get('POSTGRES_PASSWORD'))
        except ValueError:
            valid = False
        if not valid:
            raise ValueError('unsupported external or mismatched database for ' + client + '; no backup created')


def identity_paths(controller):
    env = dict(v.split('=', 1) for v in controller['Config'].get('Env', []) if '=' in v)
    paths = [('service-tokens', 'sampler')]
    configured = env.get('SYSFIELD_OBSERVATION_IDENTITY_PATH', env.get('CYBERFIELD_OBSERVATION_IDENTITY_PATH'))
    if configured:
        if configured not in ('/var/lib/sysfield/observation-identity/token', '/var/lib/cyberfield/observation-identity/token'):
            raise ValueError('unsupported custom observation identity path')
        paths.append(('observation-identity', 'token'))
    return paths


def process_state_source(containers):
    rows = service_containers(containers, 'process-exporter')
    if not rows:
        return None
    if len(rows) != 1:
        raise ValueError('ambiguous process-exporter state container')
    row = rows[0]
    env = dict(v.split('=', 1) for v in row['Config'].get('Env', []) if '=' in v)
    configured = env.get('SYSFIELD_PROCESS_STATE', env.get('CYBERFIELD_PROCESS_STATE'))
    if not configured:
        return None  # Older release used no persistent consumer state.
    if configured != '/var/lib/process-exporter/state.json':
        raise ValueError('unsupported process-exporter state path')
    mounts = [m for m in row.get('Mounts', []) if m.get('Destination') == '/var/lib/process-exporter']
    if len(mounts) != 1 or mounts[0].get('Type') != 'volume' or not mounts[0].get('Name'):
        raise ValueError('process-exporter state volume is missing')
    return row['Id'], '/var/lib/process-exporter'


def backup(instance, destination: Path) -> None:
    """Create an offline recovery bundle, not a live cross-database snapshot."""
    require_stopped(instance)
    containers = deployed_containers(instance)
    validate_database_targets(containers)
    validate_home(instance, containers, instance.data_root / 'sysbox')
    controllers = service_containers(containers, 'api')
    if len(controllers) != 1:
        raise ValueError('required control-plane container/identity is missing')
    exporter_state = process_state_source(containers)
    destination = destination.resolve()
    if destination.exists() or destination.is_relative_to(instance.data_root):
        raise ValueError('backup destination must be new and outside the instance data root')
    destination.mkdir(parents=True, mode=0o700)
    os.chmod(destination, 0o700)
    for service in ('postgres', 'sysbox-postgres'):
        target = destination / (service + '.dump')
        with target.open('xb') as stream:
            os.chmod(target, 0o600)
            # Container environment selects the actual DB/user; no password in argv.
            command = compose_argv(instance, args=('exec', '-T', service, 'sh', '-c', 'exec pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc'))
            subprocess.run(command, env=instance.environment(), stdout=stream, check=True)
    for name in ('sysbox', 'sysbox-security', 'sysbox-agent', 'sysbox-host', 'campaigns', 'observation-consumers', 'exports'):
        source = instance.data_root / name
        if source.exists():
            preflight(source, destination / name)
            # tar retains numeric ownership; restore is deliberately a separate runbook step.
            subprocess.run(['tar', '--numeric-owner', '-cpf', str(destination / (name + '.tar')), '-C', str(source), '.'], check=True)
            os.chmod(destination / (name + '.tar'), 0o600)
    # Preserve the configuration and actual stopped container identities, including
    # environment-only secrets. This whole bundle is private, never emitted to stdout.
    shutil.copyfile(instance.env_file, destination / 'instance.env')
    os.chmod(destination / 'instance.env', 0o600)
    private_json(destination / 'containers.private.json', {'containers': containers})
    controller_env = dict(item.split('=', 1) for item in controllers[0]['Config'].get('Env', []) if '=' in item)
    identity_path = controller_env.get('SYSFIELD_SERVICE_IDENTITY_PATH', controller_env.get('CYBERFIELD_SERVICE_IDENTITY_PATH', ''))
    if identity_path not in ('/var/lib/sysfield/service-tokens/sampler', '/var/lib/cyberfield/service-tokens/sampler'):
        raise ValueError('unsupported service identity path')
    identity_root = identity_path.removesuffix('/service-tokens/sampler')
    for folder, required in identity_paths(controllers[0]):
        target = destination / folder
        subprocess.run(['docker', 'cp', controllers[0]['Id'] + ':' + identity_root + '/' + folder, str(target)], check=True)
        if not (target / required).is_file():
            raise ValueError('required service identity is missing from backup')
        for path in [target, *entries(target)]:
            if path.is_symlink():
                raise ValueError('service identity backup contains a symlink')
            os.chmod(path, 0o700 if path.is_dir() else 0o600)
    if exporter_state:
        target = destination / 'process-exporter-state'
        container_id, source = exporter_state
        subprocess.run(['docker', 'cp', container_id + ':' + source, str(target)], check=True)
        for path in [target, *entries(target)]:
            if path.is_symlink():
                raise ValueError('process-exporter state backup contains a symlink')
            os.chmod(path, 0o700 if path.is_dir() else 0o600)
    require_stopped(instance)
    write_manifest(destination, {'project': instance.project, 'created_at': datetime.now(timezone.utc).isoformat(),
                                'process_exporter_state_present': exporter_state is not None,
                                'observation_identity_present': ('observation-identity', 'token') in identity_paths(controllers[0]),
                                'scope': 'offline platform and Sysbox databases, state, observations, protected identities; excludes caches and live memory'})
    verify_manifest(destination)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=('preflight', 'copy', 'backup', 'verify'))
    parser.add_argument('--project')
    parser.add_argument('--env-file', type=Path, default=ROOT / '.env')
    parser.add_argument('--source', type=Path)
    parser.add_argument('--destination', type=Path)
    args = parser.parse_args()
    try:
        if args.action == 'verify':
            if not args.source: parser.error('verify requires --source')
            verify_manifest(args.source)
            print('Backup checksums verified; a restore drill is still required.')
            return
        ctx = resolve_instance(project=args.project, env_file=args.env_file, caller_cwd=Path.cwd(), environ=os.environ)
        if args.action == 'backup':
            if not args.destination: parser.error('backup requires a new --destination')
            backup(ctx, args.destination)
            print('Offline backup written and checksummed; contains protected identities.')
            return
        if not args.source: parser.error('preflight/copy require --source')
        destination = ctx.data_root / 'sysbox'
        if args.destination and args.destination.resolve() != destination:
            raise ValueError('destination must equal the selected instance data root / sysbox')
        if args.action == 'preflight':
            print(json.dumps(preflight(args.source, destination), indent=2))
        else:
            require_stopped(ctx)
            containers = deployed_containers(ctx)
            validate_database_targets(containers)
            validate_home(ctx, containers, args.source)
            copy_state(args.source, destination)
            print('State copied and verified; source retained. Validate services before retiring the old copy.')
    except (ValueError, OSError, subprocess.CalledProcessError) as error:
        parser.exit(1, f'{error}\n')


if __name__ == '__main__':
    main()
