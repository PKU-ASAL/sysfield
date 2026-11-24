"""Worker side of `sysfield worker init`: the host's own secrets, its `worker.env`, and the join record.

A worker shares nothing with the control plane except what the join record carries: where to reach this
host's Sysbox, access gateway, observation reader and subnet inventory, and the tokens for them. The record
is the only thing an operator moves between hosts; it holds tokens, so it is written with mode 0600 and is
never printed.
"""
from __future__ import annotations

import json
import os
import re
import secrets
from dataclasses import dataclass
from pathlib import Path

SYSBOX_PORT, GATEWAY_CONTROL_PORT, GATEWAY_DATA_PORT, INVENTORY_PORT, OBSERVATION_LINK_PORT = 39876, 39881, 39820, 39892, 39883
BLACKBOX_PORT = 9115
INGEST_PORT_PATH = '/internal/observation-ingest'
NAME = re.compile(r'[A-Za-z0-9][A-Za-z0-9_-]{0,62}\Z')
SCHEMA = 1


@dataclass(frozen=True)
class WorkerSecrets:
    control_token: str   # this host's access gateway control API
    private_key: str     # this host's access gateway data-plane identity
    link_token: str      # observation link, both directions
    sysbox_token: str    # this host's own Sysbox API
    sysbox_db_password: str

    @classmethod
    def generate(cls) -> 'WorkerSecrets':
        return cls(secrets.token_hex(32), secrets.token_hex(32), secrets.token_hex(32),
                   secrets.token_hex(24), secrets.token_hex(16))


def validate_name(name: str) -> str:
    if not NAME.fullmatch(name):
        raise ValueError('worker name must be letters, digits, - and _ (at most 63 characters)')
    return name


def render_env(values: dict[str, str]) -> str:
    for key, value in values.items():
        if '\n' in value or '\r' in value:
            raise ValueError(f'{key} must be a single line')
    return ''.join(f'{key}={value}\n' for key, value in values.items())


def parse_env(text: str) -> dict[str, str]:
    values = {}
    for line in text.splitlines():
        line = line.strip()
        if line and not line.startswith('#') and '=' in line:
            key, _, value = line.partition('=')
            values[key.strip()] = value.strip()
    return values


def worker_env(name: str, secret: WorkerSecrets, *, advertise: str, endpoint: str, ingest_url: str,
               sysbox_image: str, backend_image: str, tetragon_image: str = '', observation_volume_id: str = '',
               data_dir: str = '/var/lib/sysfield-worker', project: str | None = None) -> dict[str, str]:
    """The worker's environment file. `advertise` is the management address the control plane reaches;
    `endpoint` is the address contestants reach (the data plane)."""
    validate_name(name)
    values = {
        'COMPOSE_PROJECT_NAME': project or f'sysfield-{name}', 'SYSFIELD_NODE_ROLE': 'worker',
        'SYSFIELD_DATA_DIR': data_dir, 'SYSBOX_IMAGE': sysbox_image, 'SYSFIELD_IMAGE': backend_image,
        'SYSBOX_AGENT_ID': name, 'SYSBOX_API_TOKEN': secret.sysbox_token,
        'SYSBOX_POSTGRES_PASSWORD': secret.sysbox_db_password, 'SYSBOX_API_HOST_ADDR': advertise,
        'SYSBOX_AGENT_API': f'http://{advertise}:{SYSBOX_PORT}',
        'SYSFIELD_WG_CONTROL_TOKEN': secret.control_token, 'SYSFIELD_WG_PRIVATE_KEY': secret.private_key,
        'SYSFIELD_WG_ENDPOINT': f'{endpoint}:{GATEWAY_DATA_PORT}',
        'SYSFIELD_WG_LISTEN_ADDR': f'{advertise}:{GATEWAY_CONTROL_PORT}',
        'SYSFIELD_INVENTORY_HOST_ADDR': advertise,
        # The service probe (SLA) runs on every worker; it listens only on the management address.
        'SYSFIELD_BLACKBOX_HOST_ADDR': advertise,
    }
    if tetragon_image:
        values.update({
            'SYSFIELD_TETRAGON_IMAGE': tetragon_image, 'SYSFIELD_OBS_VOLUME_ID': observation_volume_id,
            'SYSFIELD_OBSERVATION_LINK_TOKEN': secret.link_token, 'SYSFIELD_OBSERVATION_LINK_HOST_ADDR': advertise,
            'SYSFIELD_OBSERVATION_INGEST_URL': ingest_url.rstrip('/') + INGEST_PORT_PATH,
        })
    else:
        # Without observation the observe services must not be selected: they need the link token and ingest URL.
        values['PROFILES'] = 'access'
    return {key: value for key, value in values.items() if value != ''}


def join_record(name: str, env: dict[str, str]) -> dict:
    """What the control plane needs, derived from the worker's own environment (so a re-run never changes it)."""
    advertise = env['SYSBOX_API_HOST_ADDR']
    record = {
        'schema': SCHEMA, 'name': validate_name(name),
        'sysbox': {'url': f'http://{advertise}:{SYSBOX_PORT}', 'token': env['SYSBOX_API_TOKEN']},
        'gateway': {'id': f'gateway-{name}', 'url': f'http://{advertise}:{GATEWAY_CONTROL_PORT}',
                    'control_token': env['SYSFIELD_WG_CONTROL_TOKEN']},
        'inventory_url': f'http://{advertise}:{INVENTORY_PORT}/network-subnets',
    }
    if env.get('SYSFIELD_OBSERVATION_LINK_TOKEN'):
        record['observation'] = {'url': f'http://{advertise}:{OBSERVATION_LINK_PORT}',
                                 'token': env['SYSFIELD_OBSERVATION_LINK_TOKEN']}
    if env.get('SYSFIELD_BLACKBOX_HOST_ADDR'):
        record['sla'] = {'blackbox_url': f"http://{env['SYSFIELD_BLACKBOX_HOST_ADDR']}:{BLACKBOX_PORT}"}
    return record


def write_private(path: Path, text: str) -> None:
    """Create a 0600 file; never replace one silently."""
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, 'w', encoding='utf-8') as handle:
        handle.write(text)


def init(name: str, *, env_path: Path, join_path: Path, out=print, **settings) -> dict:
    """Write `worker.env` once and the join record from it. A second run keeps the secrets already in the
    environment file and only rewrites the join record, so the control plane's entry stays valid."""
    validate_name(name)
    if env_path.exists():
        env = parse_env(env_path.read_text(encoding='utf-8'))
        if env.get('SYSBOX_AGENT_ID') != name:
            raise ValueError(f'{env_path} belongs to worker {env.get("SYSBOX_AGENT_ID")!r}, not {name!r}')
        out(f'{env_path} already exists; keeping its secrets')
    else:
        env = worker_env(name, WorkerSecrets.generate(), **settings)
        write_private(env_path, render_env(env))
        out(f'wrote {env_path} (mode 0600)')
    record = join_record(name, env)
    join_path.unlink(missing_ok=True)
    write_private(join_path, json.dumps(record, indent=2) + '\n')
    out(f'wrote {join_path} (mode 0600, holds tokens): copy it to the control plane host and run '
        f'`./sysfield worker add --from {join_path.name}`; do not paste it anywhere else')
    return record
