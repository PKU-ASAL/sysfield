"""Read-only instance configuration. Never sources shell files or creates state."""
from __future__ import annotations
from dataclasses import dataclass, field
from pathlib import Path
from typing import Mapping
import os
import re
import shlex

ROOT = Path(__file__).resolve().parents[1]
DEFAULT_PROFILES = ('access', 'observe')
PROJECT_PATTERN = re.compile(r'[a-z0-9][a-z0-9_-]*\Z')
SELECTORS = {
    'PROJECT', 'COMPOSE_PROJECT_NAME', 'SYSFIELD_COMPOSE_PROJECT',
    'SYSFIELD_DATA_DIR', 'BACKUP_DIR', 'PROFILES', 'SYSFIELD_API_URL',
    'SYSFIELD_WEB_PORT', 'SYSFIELD_WEB_HOST_ADDR', 'SYSFIELD_API_HOST_PORT', 'SYSFIELD_API_HOST_ADDR',
    'SYSBOX_HOST_HOME_DIR', 'SYSBOX_HOST_CACHE_DIR', 'SYSBOX_URL',
    'WEB_URL', 'SYSFIELD_AUTH_ORIGIN', 'SYSFIELD_NODE_ROLE', 'SYSFIELD_WORKER_REGISTRY',
    'SYSFIELD_WG_TUN_NAME',
}
# A control node runs the whole stack; a worker node runs only execution-host services.
NODE_ROLES = ('control', 'worker')


def read_selectors(path: Path) -> dict[str, str]:
    values = {}
    for number, line in enumerate(path.read_text().splitlines(), 1):
        line = line.strip().removeprefix('export ')
        key, sep, value = line.partition('=')
        key = key.strip()
        if sep and key.startswith('CYBERFIELD_'):
            raise ValueError(f'legacy setting {key}: run sysfield migrate-config before starting this release')
        if not sep or key not in SELECTORS:
            continue
        value = value.strip()
        try:
            if value.startswith(("'", '"')):
                parts = shlex.split(value, comments=True)
                if len(parts) != 1:
                    raise ValueError('invalid quoted setting')
                value = parts[0]
            else:
                value = re.split(r'\s+#', value, maxsplit=1)[0].rstrip()
                if "\\" in value:
                    raise ValueError('quote paths containing backslashes')
        except ValueError:
            raise ValueError(f'invalid deployment setting {key} on line {number}') from None
        if '$' in value or '\x00' in value:
            raise ValueError(f'{key} must be a literal value, not shell interpolation')
        values[key] = value
    return values


@dataclass(frozen=True)
class InstanceContext:
    project: str
    env_file: Path
    data_root: Path
    backup_root: Path
    profiles: tuple[str, ...]
    api_url: str
    settings: Mapping[str, str] = field(default_factory=dict, repr=False)
    role: str = 'control'

    def environment(self, base: Mapping[str, str] | None = None) -> dict[str, str]:
        env = dict(os.environ if base is None else base)
        env.update({
            'COMPOSE_PROJECT_NAME': self.project,
            'COMPOSE_PROFILES': ','.join(self.profiles),
            'SYSFIELD_OBSERVATION_EXPECTED': 'true' if 'observe' in self.profiles else 'false',
            'SYSFIELD_COMPOSE_PROJECT': self.project,
            'SYSFIELD_DATA_DIR': str(self.data_root),
            'BACKUP_DIR': str(self.backup_root),
            'SYSFIELD_API_URL': self.api_url,
        })
        return env


def resolve_instance(*, project: str | None, env_file: Path, caller_cwd: Path,
                     environ: Mapping[str, str], profiles: tuple[str, ...] | None = None) -> InstanceContext:
    env_file = env_file.expanduser()
    env_file = (caller_cwd / env_file).resolve() if not env_file.is_absolute() else env_file.resolve()
    if not env_file.is_file():
        raise ValueError(f'environment file does not exist: {env_file}')
    if any(key.startswith('CYBERFIELD_') for key in environ):
        raise ValueError('legacy process environment: replace CYBERFIELD_* settings before starting this release')
    values = read_selectors(env_file)
    values.update({k: v for k, v in environ.items() if k in SELECTORS})
    named = [v for k in ('PROJECT', 'COMPOSE_PROJECT_NAME', 'SYSFIELD_COMPOSE_PROJECT') if (v := values.get(k))]
    selected = project or (named[0] if named else 'sysfield')
    if not PROJECT_PATTERN.fullmatch(selected) or any(n != selected for n in named):
        raise ValueError('project is invalid or conflicts with configured project identity')

    def absolute(value: str) -> Path:
        path = Path(value).expanduser()
        return (env_file.parent / path).resolve() if not path.is_absolute() else path.resolve()

    data_value = values.get('SYSFIELD_DATA_DIR', '')
    if data_value.rstrip('/') == '../.sysfield':
        raise ValueError('legacy SYSFIELD_DATA_DIR: set an explicit absolute path after reviewing migration')
    data = absolute(data_value) if data_value else (ROOT / '.sysfield' / selected).resolve()
    if data == Path('/') or data == ROOT or data.is_relative_to(ROOT / 'deploy'):
        raise ValueError('data root must be a dedicated directory outside deploy')
    backup = absolute(values['BACKUP_DIR']) if values.get('BACKUP_DIR') else (ROOT / '.sysfield-backups' / selected).resolve()
    if data.is_relative_to(backup) or backup.is_relative_to(data):
        raise ValueError('backup directory must not overlap the instance data root')
    for key, expected in [('SYSBOX_HOST_HOME_DIR', data / 'sysbox'), ('SYSBOX_HOST_CACHE_DIR', data / 'cache/sysbox')]:
        if values.get(key) and absolute(values[key]) != expected:
            raise ValueError(f'{key} conflicts with instance layout; migrate explicitly before changing mounts')
    selected_profiles = profiles if profiles is not None else tuple(values.get('PROFILES', ' '.join(DEFAULT_PROFILES)).split())
    if set(selected_profiles) - set((*DEFAULT_PROFILES, 'archive', 'test')):
        raise ValueError('unknown deployment profile')
    host = values.get('SYSFIELD_API_HOST_ADDR') or '127.0.0.1'
    if host in ('0.0.0.0', '::'):
        host = '127.0.0.1'
    if ':' in host and not host.startswith('['):
        host = '[' + host + ']'
    api = values.get('SYSFIELD_API_URL') or f"http://{host}:{values.get('SYSFIELD_API_HOST_PORT') or '39880'}"
    role = values.get('SYSFIELD_NODE_ROLE') or 'control'
    if role not in NODE_ROLES:
        raise ValueError('SYSFIELD_NODE_ROLE must be control or worker')
    return InstanceContext(selected, env_file, data, backup, tuple(selected_profiles), api, values, role)
