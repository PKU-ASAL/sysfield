"""Prepare a new Sysbox signed-host deployment without replacing keys or identities.

Run prepare before the API, then enroll after the API is ready. All secret material
stays in the selected instance; Docker receives configuration over stdin.
"""
from __future__ import annotations

import argparse
import io
import json
import os
from pathlib import Path
import subprocess
import shlex
from urllib.parse import quote
import tarfile

import yaml
from compose import run
from instance import ROOT, resolve_instance


def archive(files: dict[str, tuple[bytes, int, int]]) -> bytes:
    output = io.BytesIO()
    with tarfile.open(fileobj=output, mode='w') as tar:
        for name, (data, mode, owner) in files.items():
            item = tarfile.TarInfo(name)
            item.size, item.mode, item.uid, item.gid = len(data), mode, owner, owner
            tar.addfile(item, io.BytesIO(data))
    return output.getvalue()


def configurations(env: dict[str, str], agent_id: str) -> dict[str, bytes]:
    api = yaml.safe_load((ROOT / 'deploy/config/sysbox/sysbox.yaml').read_text())
    api['api']['execution_grant']['host_public_key_files'] = {agent_id: '/etc/sysbox-api/host.pub'}
    host = yaml.safe_load((ROOT / 'deploy/config/sysbox/host.yaml').read_text())
    # The supervisor deliberately clears inherited environment before providers.
    host['state'] = {'backend': env['host_backend']}
    worker = yaml.safe_load((ROOT / 'deploy/config/sysbox/agent.yaml').read_text())
    return {'api/sysbox.yaml': json.dumps(api).encode(),
            'host/sysbox.yaml': json.dumps(host).encode(),
            'worker/agent.yaml': json.dumps(worker).encode()}


def validate_identity(identity: dict, agent_id: str, api_url: str) -> None:
    if identity.get('token') or identity.get('id') != agent_id or identity.get('api_url') != api_url or not identity.get('secret'):
        raise ValueError('identity must match this agent/API and contain only agent communication credentials')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=['prepare', 'enroll'])
    parser.add_argument('--env-file', type=Path, default=ROOT / '.env')
    parser.add_argument('--identity', type=Path, help='explicit previously enrolled identity; never rotated')
    args = parser.parse_args()
    ctx = resolve_instance(project=None, env_file=args.env_file, caller_cwd=Path.cwd(), environ=os.environ)
    cfg = json.loads(run(ctx, 'config', '--format', 'json', capture_output=True).stdout)
    api_service = cfg['services']['sysbox-api']
    image = api_service['image']
    # Compose expands dotenv interpolation and process overrides once. Capture
    # privately: this output contains secrets and must never be logged.
    resolved = run(ctx, 'config', '--environment', capture_output=True).stdout
    settings = dict(line.split('=', 1) for line in resolved.splitlines() if '=' in line)
    agent_id = settings.get('SYSBOX_AGENT_ID') or 'local-docker'
    port = cfg['services']['sysbox-api']['ports'][0]['published']
    api_url = settings.get('SYSBOX_AGENT_API') or f'http://127.0.0.1:{port}'
    pg = cfg['services']['sysbox-postgres']
    pg_env = pg['environment']
    backend = settings.get('SYSBOX_AGENT_STATE_BACKEND') or (
        f"postgres://{quote(pg_env['POSTGRES_USER'], safe='')}:{quote(pg_env['POSTGRES_PASSWORD'], safe='')}"
        f"@127.0.0.1:{pg['ports'][0]['published']}/{quote(pg_env['POSTGRES_DB'], safe='')}?sslmode=disable&topology={{topology}}")
    mounts = {'sysbox-security': '/setup', 'sysbox': '/var/lib/sysbox',
              'sysbox-host': '/var/lib/sysbox-host', 'sysbox-agent': '/var/lib/sysbox-agent',
              'sysbox-socket': '/run/sysbox-host'}
    command = ['docker', 'run', '--rm', '-i', '--pull', 'never', '--network', 'none', '--entrypoint', '/bin/sh']
    for name, target in mounts.items():
        source = ctx.data_root / name
        if source.is_symlink():
            raise ValueError('instance directories must not be symlinks')
        command += ['-v', f'{source}:{target}']
    command += [image, '-eu', '-c']
    if args.action == 'prepare':
        files = configurations({'host_backend': backend}, agent_id)
        payload = archive({name: (data, 0o444 if name.startswith('worker/') else 0o600, 0) for name, data in files.items()})
        script = '''
exec 9>/setup/.bootstrap.lock
flock -x 9
if [ -e /setup/prepared ]; then echo 'Already prepared; preserving keys/configuration'; exit 0; fi
if [ -e /setup/authority ] || [ -e /setup/api/issuer.key ] || [ -e /setup/host/host.key ] || [ -e /setup/worker/issuer.pub ]; then echo 'Partial setup; inspect and recover without replacing keys' >&2; exit 1; fi
install -d -o 0 -g 0 -m 0700 /setup/api /setup/host /var/lib/sysbox-host
install -d -o 0 -g 0 -m 0755 /setup/worker /var/lib/sysbox
install -d -o 32000 -g 32000 -m 0700 /var/lib/sysbox-agent
install -d -o 0 -g 32000 -m 0750 /run/sysbox-host
sysbox init --authority-dir /setup/authority >/dev/null
install -m 0600 /setup/authority/issuer.key /setup/api/issuer.key
install -m 0600 /setup/authority/host.key /setup/host/host.key
install -m 0444 /setup/authority/issuer.pub /setup/worker/issuer.pub
install -m 0444 /setup/authority/host.pub /setup/worker/host.pub
install -m 0444 /setup/authority/host.pub /setup/api/host.pub
tar -xpf - -C /setup
# The authority is private bootstrap backup, never mounted into runtime services.
touch /setup/prepared
chmod 0600 /setup/prepared
'''
        subprocess.run(command + [script], input=payload, check=True)
        print('Prepared signed-host configuration; start sysbox-api, then enroll.')
    else:
        # No signing keys or administrator token are forwarded to the worker.
        if args.identity:
            identity = json.loads(args.identity.read_text())
        else:
            token = api_service['environment'].get('SYSBOX_API_TOKEN', '')
            if '\n' in token or '\r' in token:
                raise ValueError('enrollment API token must be single-line')
            enrollment = command.copy()
            enrollment[enrollment.index('none')] = 'host'
            register = " ".join(shlex.quote(value) for value in [
                'sysbox', 'agent', 'register', '--api', api_url,
                '--id', agent_id, '--name', agent_id, '--substrates',
                settings.get('SYSBOX_AGENT_SUBSTRATES') or 'docker',
                '--identity', '/setup/enrollment/identity.json',
            ])
            script = """
            exec 9>/setup/.bootstrap.lock
            flock -x 9
            test -f /setup/prepared
            if [ -e /setup/host/identity.json ] || [ -e /var/lib/sysbox-agent/identity.json ]; then
                echo 'Identity already installed; refusing registration' >&2; exit 1
            fi
            install -d -m 0700 /setup/enrollment
            if [ ! -e /setup/enrollment/identity.json ]; then
                IFS= read -r enrollment_token
            """ + register + ' --token "$enrollment_token" >/dev/null\nfi\ncat /setup/enrollment/identity.json'
            result = subprocess.run(enrollment + [script], input=(token + '\n').encode(),
                                    check=True, stdout=subprocess.PIPE)
            identity = json.loads(result.stdout)

        validate_identity(identity, agent_id, api_url)
        raw = json.dumps(identity).encode()
        payload = archive({'host/identity.json': (raw, 0o600, 0)})
        script = '''
exec 9>/setup/.bootstrap.lock
flock -x 9
test -f /setup/prepared
if [ -e /setup/host/identity.json ] || [ -e /var/lib/sysbox-agent/identity.json ]; then echo 'Identity exists; refusing replacement' >&2; exit 1; fi
tar -xpf - -C /setup
install -o 32000 -g 32000 -m 0600 /setup/host/identity.json /var/lib/sysbox-agent/identity.json
'''
        subprocess.run(command + [script], input=payload, check=True)
        print('Installed enrolled identity; start sysbox-host and sysbox-agent.')


if __name__ == '__main__':
    try:
        main()
    except (ValueError, OSError, subprocess.CalledProcessError):
        raise SystemExit('Sysbox setup failed; preserve existing state and inspect configuration/ownership.')
